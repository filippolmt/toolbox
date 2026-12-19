// Package container owns the toolbox-container lifecycle: ensuring the
// image, creating/starting/stopping the per-workspace container, and
// attaching an interactive shell. Public seams: Shell, Stop, StopAll,
// NewClient. The Shell signature is (ctx, cli, *sessionplan.SessionPlan)
// — every input that used to be parsed inline (publish specs, image
// resolution, mount plan, container name, env, security opts) now rides
// in the typed plan composed by internal/sessionplan.Plan, and the
// runtime branch over the ContainerInspect result is the typed Op
// returned by internal/runplan.Compute and dispatched by dispatchOp.
//
// The orchestration Module lives in lifecycle.go (this file). The
// stop/remove + shell-exit policy is owned by internal/teardown; image
// readiness and freshness by internal/imagefreshness; host-process identity by
// internal/dockeridentity. The TTY/signal Adapter lives in attach.go
// and is kept as a separate file because its concern (raw mode, signal
// forwarding) is independent from Docker SDK orchestration.
package container

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"sort"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/dockeridentity"
	"github.com/filippolmt/toolbox/internal/imagefreshness"
	"github.com/filippolmt/toolbox/internal/imagereclaim"
	"github.com/filippolmt/toolbox/internal/imageref"
	"github.com/filippolmt/toolbox/internal/localimage"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/reload"
	"github.com/filippolmt/toolbox/internal/runplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
	"github.com/filippolmt/toolbox/internal/teardown"
	"github.com/filippolmt/toolbox/internal/ui"
	"github.com/filippolmt/toolbox/internal/version"
)

// execShellFn attaches an interactive shell to a container.
// Exposed as a package-level var so tests can substitute it.
var execShellFn = execShell

// freshnessSession is the one seam from container lifecycle into image
// freshness. Production uses imagefreshness.Session; tests substitute the
// whole session rather than splitting its synchronous and background halves.
type freshnessSession interface {
	PrepareReload(context.Context) error
	PrepareStart(context.Context, imagefreshness.StartKind, imagefreshness.Running) imagefreshness.Directive
	Ensure(context.Context, sessionplan.Image) error
	Replaced()
	Attach(context.Context, string) func()
}

var newFreshness = func(cli client.APIClient, in imagefreshness.Input) freshnessSession {
	return imagefreshness.New(cli, in)
}

// reclaimImages is the Image Reclamation sweep for the lifetime of the
// attached session. A package-level var so lifecycle tests do not start a
// second goroutine deleting images out of their own mock.
var reclaimImages = func(ctx context.Context, cli client.APIClient, in imagereclaim.Input) {
	imagereclaim.Start(ctx, cli, in)
}

// prepareFreshness states the observed container branch and records a "no" as
// the postponement it is. Image Freshness owns whether that fact reaches the
// prompt and translates the settlement back into a lifecycle directive; this
// package owns only the lifecycle effect.
//
// The stamp a decline leaves is the moment, and it is what arms the Idle
// Reload for this session alone — even where that is otherwise off, because
// *not now* is a request to postpone rather than to refuse. See CONTEXT.md's
// Idle Reload and Session Quiescence entries for what reads it. Best-effort:
// an unwritable state mount costs the postponement, not the shell, and a
// stamp older than the container it names is inert by construction, so
// nothing has to clear it.
func prepareFreshness(ctx context.Context, cli client.APIClient, freshness freshnessSession, plan *sessionplan.SessionPlan,
	inspect container.InspectResponse, op runplan.Op) imagefreshness.Directive {
	kind := imagefreshness.StartCreate
	var running imagefreshness.Running
	switch {
	case offersRefresh(plan, op):
		kind = imagefreshness.StartRefresh
		running = observeRunning(ctx, cli, plan, inspect, op)
	case op.Action == runplan.ActionStart:
		kind = imagefreshness.StartStopped
	case op.Action == runplan.ActionConnect:
		kind = imagefreshness.StartRunning
	}
	directive := freshness.PrepareStart(ctx, kind, running)
	if directive == imagefreshness.Postpone && plan.StateDir != "" {
		if err := reload.TouchDeclined(plan.StateDir, plan.ContainerName); err != nil {
			ui.Warning("start-up refresh: cannot record the postponement: " + err.Error())
		}
	}
	return directive
}

// stopAfterOffer reports whether the session ends at the start-up refresh's
// answer.
//
// A ctrl+c at the start-up prompt ends it with an error. The prompt has
// already re-raised the signal raw mode swallowed, but the answer is reported
// rather than left to the signal alone: whether cmd's signal context has
// cancelled yet is a matter of scheduling, and a session must not be built in
// the window where it has not.
//
// A Detached Shell Refresh not taken ends it too: it is the join joinDetached
// deferred, with no overlay build, nothing started, nothing to attach.
func stopAfterOffer(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan,
	inspect container.InspectResponse, op runplan.Op, directive imagefreshness.Directive) (bool, error) {
	switch {
	case directive == imagefreshness.Interrupt:
		return true, errors.New("interrupted")
	case offersRefresh(plan, op) && directive != imagefreshness.Replace:
		warnReattachMismatch(ctx, cli, plan, inspect, op)
		return true, nil
	}
	return false, nil
}

// replaceForRefresh honours a yes given on the start branch, by destroying the
// stopped container the question was about so the create that follows can take
// its name and its place. Nothing new is needed to finish the job: the create
// it returns already pulls, creates and starts.
//
// Returns the inspect and the op the second read below settles, which is the
// pair resolveOp hands a session that had no question to answer — so the
// caller re-threads one shape either way. Both halves matter and for the same
// reason: the container the question was put about may have been replaced
// while the question stood, and then its ID names nothing the daemon still has
// and its record describes an image this session is not running.
//
// Everything that can still fail runs before anything is destroyed, which is
// the property the whole act rests on: the pull is already behind us
// (`OutcomeAccepted` is a pull that landed), the overlay is built by the
// caller before it gets here, and preflightCreate is the last of the three —
// a host port another container holds can never be bound by the create that
// follows, and learning that after the removal would cost the developer the
// container they were asked about and leave them with the daemon's opaque
// refusal in its place.
//
// The container is read a second time first, because the question held the
// terminal for seconds and the answer describes what was true when it was
// asked. The pre-flight runs only on the branches that create (a removal, or
// a name already free), against the container that read found: a container
// another run put there while the question stood is joined, and refusing it
// as a holder of its own ports would fail a start that creates nothing. What
// the second read finds decides:
//
//   - still stopped: the case the developer answered about — removed.
//   - already gone (a `toolbox stop`, a `docker rm`): the name is free, which
//     is all the removal was for.
//   - running again: a sibling shell started it while the question stood, and
//     force-removing it now would end a session whose owner never volunteered
//     — the collateral a running container is never asked about in the first
//     place. This session attaches to it instead.
//   - unreadable: nothing is destroyed on an answer the daemon would not give,
//     and nothing is learned from it either — the asked pair is returned
//     unchanged, which is what starting it as it is means.
//   - stopped and being reaped (an AutoRemove container another shell left):
//     removed like the first case, so the name is free for the create.
func replaceForRefresh(ctx context.Context, cli client.APIClient, freshness freshnessSession, plan *sessionplan.SessionPlan,
	asked container.InspectResponse, askedOp runplan.Op) (container.InspectResponse, runplan.Op, error) {
	res, inspectErr := cli.ContainerInspect(ctx, plan.ContainerName, client.ContainerInspectOptions{})
	fresh, computeErr := runplan.Compute(res.Container, inspectErr)
	switch {
	case computeErr != nil:
		ui.Warning("start-up refresh: cannot re-read " + plan.ContainerName + " before replacing it (" +
			computeErr.Error() + ") — starting it as it is")
		return asked, askedOp, nil
	case fresh.Action == runplan.ActionConnect && askedOp.Action == runplan.ActionConnect && fresh.ExistingID != askedOp.ExistingID:
		// A Detached Shell Refresh whose Shell another run replaced while the
		// question stood: the yes was about a container that is gone.
		ui.Warning("start-up refresh: " + plan.ContainerName + " was replaced while the question stood — keeping the new one")
		return res.Container, fresh, nil
	case fresh.Action == runplan.ActionConnect && askedOp.Action != runplan.ActionConnect:
		ui.Warning("start-up refresh: another shell started " + plan.ContainerName +
			" while the question stood — keeping it, and this session joins it")
		return res.Container, fresh, nil
	default:
		// Still stopped — kept, or being reaped — or already gone, or the very
		// running Detached Shell a Detached Shell Refresh asked about. What the
		// re-read found goes by its own ID, as in removeReaped.
		if preflightErr := preflightCreate(ctx, cli, plan, res.Container); preflightErr != nil {
			// Zero rather than the asked pair: the caller aborts on an error, and
			// must not be handed something to act on instead.
			return container.InspectResponse{}, runplan.Op{}, preflightErr
		}
		if fresh.Action != runplan.ActionCreate {
			ui.Info("Recreating container " + plan.ContainerName + " on the newer image...")
		}
		if id := cmp.Or(fresh.ExistingID, fresh.Reaped); id != "" {
			if removeErr := removeAndWait(ctx, cli, id, "start-up refresh"); removeErr != nil {
				return container.InspectResponse{}, runplan.Op{}, removeErr
			}
		}
	}
	// Reached by the removal above and by a container someone else had already
	// removed: either way the container the banner's cache was published about
	// is gone, and left in place that cache would announce an update this
	// session has adopted. Same call, same reason, as the reload's own.
	freshness.Replaced()
	// No record with a create: the container the read described is gone, or was
	// never there, and the consumers of the pair read the plan on this branch.
	return container.InspectResponse{}, runplan.Op{Action: runplan.ActionCreate}, nil
}

// removeReaped force-removes, by ID, the container a create names in
// Op.Reaped — one the daemon is still reaping under the name the create needs
// — and waits until it is gone. By ID, so a fresh container a sibling shell
// has already created under that name is never the one removed. A no-op when
// the op names none. act names the caller in the error, as for removeAndWait.
func removeReaped(ctx context.Context, cli client.APIClient, op runplan.Op, act string) error {
	if op.Reaped == "" {
		return nil
	}
	return removeAndWait(ctx, cli, op.Reaped, act)
}

// formatPublishMismatch builds the warning string emitted when a reused
// container does not have every port the user asked for. Returns "" when
// every wanted port is already bound on the existing container, signalling
// the caller to stay quiet. sessionplan.MissingPublishPorts produces the
// typed missing-list; lifecycle composes the human-readable message.
func formatPublishMismatch(plan *sessionplan.SessionPlan, inspect container.InspectResponse, missing []string) string {
	if len(missing) == 0 {
		return ""
	}
	sort.Strings(missing)

	wantedPorts := make([]string, 0, len(plan.PortBindings))
	for port := range plan.PortBindings {
		wantedPorts = append(wantedPorts, port.String())
	}
	sort.Strings(wantedPorts)

	actual := []string{}
	if inspect.HostConfig != nil {
		for port := range inspect.HostConfig.PortBindings {
			actual = append(actual, port.String())
		}
		sort.Strings(actual)
	}
	actualMsg := "none"
	if len(actual) > 0 {
		actualMsg = strings.Join(actual, ", ")
	}

	return fmt.Sprintf(
		"publish mismatch on existing container: wanted [%s], container has [%s], missing [%s] — run 'toolbox stop' then retry to apply",
		strings.Join(wantedPorts, ", "), actualMsg, strings.Join(missing, ", "),
	)
}

// preflightPortConflicts fails the create path when a wanted host port is
// already published by another container. Port bindings are fixed at
// ContainerCreate, so the alternative is the daemon's own opaque "Bind for
// 127.0.0.1:8877 failed: port is already allocated" — which names neither the
// port set nor the holder. Reading the occupied set is the Docker-edge half of
// the split; sessionplan.ConflictingPublishPorts stays pure.
//
// Best-effort by design: a listing failure, or a port held by a non-Docker
// host process, waves the create through to the daemon's error rather than
// blocking a shell on a check that cannot see everything.
//
// replacingID, when set, is the running container the create replaces: its
// ports are freed by the removal that precedes the create, so it holds none.
func preflightPortConflicts(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, replacingID string) error {
	list, err := cli.ContainerList(ctx, client.ContainerListOptions{})
	if err != nil {
		return nil
	}

	occupied := map[string]string{}
	workspaces := map[string]string{}
	for _, c := range list.Items {
		if len(c.Names) == 0 || (replacingID != "" && c.ID == replacingID) {
			continue
		}
		name := containerName(c)
		workspaces[name] = workspaceOf(c)
		for _, p := range c.Ports {
			if p.PublicPort == 0 {
				continue
			}
			occupied[fmt.Sprintf("%d/%s", p.PublicPort, p.Type)] = name
		}
	}

	conflicts := sessionplan.ConflictingPublishPorts(plan.PortBindings, occupied)
	if len(conflicts) == 0 {
		return nil
	}
	return errors.New(formatPortConflict(conflicts, workspaces))
}

// formatPortConflict renders the pre-flight failure, grouped by holder so a
// published range collapses to one line per container. An Orca Shell holder is
// named with `toolbox orca stop`, whatever the port: one is started
// deliberately, per Profile. Any other toolbox holder of an --oauth recipe
// port earns the login suggestion: credentials live on shared ~/.toolbox bind
// mounts, so the login can simply be finished inside that session —
// deliberately not offering `toolbox stop` there, which would kill someone
// else's shell.
// workspaces maps holder name to workspaceOf's output ("-" when unknown).
func formatPortConflict(conflicts []sessionplan.PortConflict, workspaces map[string]string) string {
	byHolder := map[string][]string{}
	holders := []string{}
	for _, c := range conflicts {
		if _, seen := byHolder[c.Holder]; !seen {
			holders = append(holders, c.Holder)
		}
		byHolder[c.Holder] = append(byHolder[c.Holder], c.Port)
	}
	sort.Strings(holders)

	var b strings.Builder
	b.WriteString("cannot publish ports already bound on this host (bindings are fixed at container creation):")
	for _, holder := range holders {
		fmt.Fprintf(&b, "\n  %s held by container %q", strings.Join(byHolder[holder], ", "), holder)
		if ws := workspaces[holder]; ws != "-" {
			fmt.Fprintf(&b, " (workspace %s)", ws)
		}
		if profile, orca := sessionplan.OrcaShellProfile(holder); orca {
			orcaShell := config.OrcaShell
			if profile == "" {
				fmt.Fprintf(&b, "\n    that is %s %s: %s removes it", orcaShell.Article, orcaShell.Label, orcaShell.Stop())
			} else {
				fmt.Fprintf(&b, "\n    that is the %s of profile %s: %s --profile %s removes it", orcaShell.Label, profile, orcaShell.Stop(), profile)
			}
		} else if sessionplan.IsToolboxContainerName(holder) && slices.ContainsFunc(byHolder[holder], sessionplan.IsOAuthCallbackPort) {
			b.WriteString("\n    that is another toolbox: run the login inside it — credentials are shared through the ~/.toolbox mounts")
		}
	}
	return b.String()
}

// --- Lifecycle ---

// NewClient returns a Docker client configured from the environment.
func NewClient() (client.APIClient, error) {
	return client.New(client.FromEnv)
}

// Shell manages the container lifecycle and attaches a zsh session.
// The workspace host path is always mounted at /workspace and used as the
// WorkingDir. When the attached shell exits the container is stopped and
// removed — all persistent state lives on bind-mounted volumes under
// ~/.toolbox/ (creds, shell history, caches), so nothing is lost by trashing
// the container itself. A Detached Shell is the exception: a detached plan
// creates and starts it without an exec and returns, and no terminal exit
// removes it (CONTEXT.md, Detached Shell).
//
// State machine — dispatched by runplan.Compute on the ContainerInspect result:
//   - ActionConnect -> exec into the running container
//   - ActionStart   -> start the stopped container the daemon keeps, then exec
//   - ActionCreate  -> removeReaped when the op names a container the daemon is
//     reaping, then ensure image, create + start + exec
//
// Image ensure: the image ref defaults to the canonical GHCR tag but can be
// relocated opt-in (config Image / RegistryMirror). Refresh attempts a
// best-effort registry sync steered by the pull policy (auto/always/never),
// Image Freshness hard-requires the image be present before dispatch
// locally — `toolbox build` is the explicit path to a local rebuild.
//
// Multi-session: two terminals that open a shell into the same workspace
// attach to the same container; the first to exit leaves it running while the
// other's exec is still attached (CONTEXT.md, Teardown).
//
// Reload: a non-nil first return means the attached shell asked to move onto a
// newer image (docs/session-reload.md). Shell does not perform the re-exec —
// internal/container must not replace the host process, and it has no business
// constructing argv — so it hands the typed request back and cmd tail-calls.
// The cycle lives in the sequence of processes, not inside any one of them.
func Shell(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan) (rl *reload.From, err error) {
	for _, w := range plan.Warnings {
		ui.Warning(w)
	}

	freshness := newFreshness(cli, imagefreshness.Input{
		Image:         plan.Image,
		StateDir:      plan.StateDir,
		CLIVersion:    version.Version,
		NoUpdateCheck: sessionplan.EnvValue(plan.Env, sessionplan.NoUpdateCheckEnv) != "",
	})

	// A reload arrives owning a container it must replace, and it must do so
	// before the inspect below — which would otherwise compute a connect to the
	// very container being retired. A no-op for every other session.
	reloadedDetached, reloadErr := replaceForReload(ctx, cli, freshness, plan)
	if reloadErr != nil {
		return nil, reloadErr
	}

	// What this session does to the container, decided before any image work.
	inspect, op, resolveErr := resolveOp(ctx, cli, plan)
	if resolveErr != nil {
		return nil, resolveErr
	}

	// Before any image work: see joinDetached.
	if joined, joinErr := joinDetached(ctx, cli, plan, inspect, op); joinErr != nil || joined {
		return nil, joinErr
	}

	// State the observed branch to Image Freshness. It owns the synchronous
	// decision and retains any live-probe provenance for the later attachment;
	// container sees only the directive it must honour.
	directive := prepareFreshness(ctx, cli, freshness, plan, inspect, op)
	if done, stopErr := stopAfterOffer(ctx, cli, plan, inspect, op, directive); done {
		return nil, stopErr
	}

	// Local overlay: when ~/.toolbox/Dockerfile exists, build a derived
	// `:local` image on top of the freshened base and run the shell from it.
	// Passthrough (base unchanged) when the file is absent; fail loud on a
	// build error so the shell never silently starts from the wrong image.
	// The returned `:local` carries pull policy "never", so the later
	// Ensure/Refresh for the create path never touch a registry for it. The
	// rebuild marker goes where this session's state lives, which is the plan's
	// answer to give — the same directory the pull cache and the prefetch use.
	//
	// The result is a second, separately named ref rather than an assignment
	// back into plan.Image: this session runs the overlay, but everything that
	// is not this session's container — the prefetch, the reclaim sweep, the
	// digest stamp, and the two host-global halves of peer messaging — is
	// about the base underneath it. Written back, the one name would mean the
	// base above this line and the overlay below it, and every one of those
	// readers would have to remember which side of the line it stands on. See
	// CONTEXT.md, Run Image.
	runImage, overlayErr := localimage.Ensure(ctx, cli, plan.Image, plan.OverlayDockerfile, plan.StateDir)
	if overlayErr != nil {
		return nil, overlayErr
	}

	// The detached property follows the container, not the command: a create
	// that replaces a Detached Shell — by reload or by an accepted refresh of
	// the stopped one read here — writes the label again (CONTEXT.md, Detached
	// Shell). Only the label: the terminal this command asked for still opens.
	keepDetached := plan.Detached || reloadedDetached || runplan.IsDetached(inspect)

	// After the overlay, not before — see replaceIfRefreshAccepted for what that
	// ordering protects and for why a yes at the recreate stake spends the
	// container.
	inspect, op, replaceErr := replaceIfRefreshAccepted(ctx, cli, freshness, plan, inspect, op, directive)
	if replaceErr != nil {
		return nil, replaceErr
	}

	// Now that the branch has settled: what this session asked for and cannot
	// have on the container it is joining. Silent on a create, which is
	// getting exactly what it asked for — including a create this refresh has
	// just turned a start into.
	warnReattachMismatch(ctx, cli, plan, inspect, op)

	// Re-stamp the container's image-digest record from the store as it is
	// *now*: cmd resolved it before planning, which is before Refresh had the
	// chance to pull. Only the create path can be wrong — a connect or start
	// reads the digest off a container that already exists.
	restampImageDigest(ctx, cli, plan, op)

	if op.Action == runplan.ActionCreate {
		if ensureErr := freshness.Ensure(ctx, runImage); ensureErr != nil {
			return nil, ensureErr
		}
	}

	containerID, dispatchErr := dispatchOp(ctx, cli, plan, op, runImage, keepDetached)
	if dispatchErr != nil {
		return nil, dispatchErr
	}

	// A Detached Shell is up with nobody attached: there is no terminal to
	// open, and so nothing whose exit would tear it down.
	if plan.Detached {
		return nil, nil
	}

	// Auto-remove on exit, suppressed on the reload path — see shellTeardown.
	// Deferred from here, so it covers every return below this point and none
	// of the failures above it, which have no container to remove.
	defer func() { err = shellTeardown(cli, plan.ContainerName, rl != nil, err) }()

	// The digest this session actually runs, read off the container on the
	// connect path and off the re-stamped plan on the create path. Both
	// background acts are anchored to it: one asks whether the store has moved
	// past it, the other must never reclaim it.
	sessionDigest := createdImageDigest(plan, inspect, op)

	stopFreshness := freshness.Attach(ctx, sessionDigest)
	defer stopFreshness()

	stopReclaim := beginReclaim(ctx, cli, plan, sessionDigest)
	defer stopReclaim()

	execErr := execShellFn(ctx, cli, containerID, plan.Cmd)

	// The shell writes a marker on its way out and exits; this is the moment
	// the host already decides between teardown and something else, so it is
	// the moment the marker is read. Read-and-delete, and unconditionally:
	// a session that asked for a reload and then died leaves the marker on a
	// mount every later session shares, where it would fire a reload nobody
	// asked for at the next ordinary exit.
	requested := takeReloadRequest(plan)
	if execErr != nil {
		return nil, execErr
	}
	return requested, nil
}

// joinDetached settles a detached plan that finds a container already under
// its name, and reports whether there is nothing left to do. That container
// is a Detached Shell only if it already is one: the label is fixed at
// create. An unlabelled one is refused here, before any image work, so no
// refresh prompt can recreate an ordinary Shell, terminals and all, as a
// detached one. A running one has nothing to refresh, build or start and no
// terminal to open — only what this start asked for and it cannot give.
func joinDetached(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, inspect container.InspectResponse, op runplan.Op) (bool, error) {
	if !plan.Detached || op.Action == runplan.ActionCreate {
		return false, nil
	}
	if !runplan.IsDetached(inspect) {
		return false, fmt.Errorf("container %s exists and is not detached: run toolbox stop %s first", plan.ContainerName, plan.ContainerName)
	}
	if op.Action != runplan.ActionConnect || offersRefresh(plan, op) {
		// A plan that may offer a Detached Shell Refresh goes on to the image
		// work, which joins it when the offer is not taken.
		return false, nil
	}
	warnReattachMismatch(ctx, cli, plan, inspect, op)
	return true, nil
}

// resolveOp settles what this session is going to do to the container: read
// what is actually there, compute the action from it, and run the half of the
// host-config check that can fail. It destroys only a container the daemon is
// already reaping (see removeReaped); a reload's own container is retired by
// the caller, before this reads anything.
//
// The host-config check is create-only and runs here so that a known-fatal
// port conflict costs no pull. The half of that check which only warns runs
// once the branch has settled — see warnReattachMismatch.
func resolveOp(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan) (container.InspectResponse, runplan.Op, error) {
	inspectResult, inspectErr := cli.ContainerInspect(ctx, plan.ContainerName, client.ContainerInspectOptions{})
	inspect := inspectResult.Container
	op, opErr := runplan.Compute(inspect, inspectErr)
	if opErr != nil {
		return container.InspectResponse{}, runplan.Op{}, fmt.Errorf("failed to inspect container: %w", opErr)
	}

	if op.Action == runplan.ActionCreate {
		if err := removeReaped(ctx, cli, op, "shell start"); err != nil {
			return container.InspectResponse{}, runplan.Op{}, err
		}
		// A create reads the plan, never a record: any here describes a
		// container that is gone or never was.
		inspect, op = container.InspectResponse{}, runplan.Op{Action: runplan.ActionCreate}
		if preflightErr := preflightCreate(ctx, cli, plan, container.InspectResponse{}); preflightErr != nil {
			return container.InspectResponse{}, runplan.Op{}, preflightErr
		}
	}
	return inspect, op, nil
}

// replaceIfRefreshAccepted destroys the stopped container when the developer
// said yes to a refresh that staked it, and reports the inspect and the op that
// follow.
//
// A yes at the recreate stake was a yes to this: the stopped container goes,
// and the branch becomes the create that knows how to build its replacement.
// The stake is what is read, not the op — it is what the question was put at,
// and it is where that branch was already decided. Only an answer counts:
// Accepted is the developer's own and a pull that landed, never a policy's and
// never an elapsed window's, because no container may be spent by anything
// else.
//
// Called after the overlay, not before: a `:local` build that will not build is
// the other way this start can still fail, and failing it once the container is
// gone would leave the developer with neither a session nor the container they
// were asked about.
func replaceIfRefreshAccepted(ctx context.Context, cli client.APIClient, freshness freshnessSession, plan *sessionplan.SessionPlan,
	inspect container.InspectResponse, op runplan.Op, directive imagefreshness.Directive) (container.InspectResponse, runplan.Op, error) {
	if directive != imagefreshness.Replace {
		return inspect, op, nil
	}
	return replaceForRefresh(ctx, cli, freshness, plan, inspect, op)
}

// shellTeardown is the exit decision Shell defers: auto-remove the container
// unless another shell is still attached to it, with the shell's own exit error
// winning over any cleanup error. Policy and fresh-context handling are owned
// by teardown.
//
// handingOff suppresses the removal, which is what the reload path passes: the
// reload's teardown belongs to the next host process, after its verify, and
// destroying the container here would void that gate and leave a failed
// re-exec with nothing to go back to. Taken as the condition rather than as
// the reload request itself, so the exit policy needs to know nothing about
// what a reload is.
func shellTeardown(cli client.APIClient, name string, handingOff bool, err error) error {
	if handingOff {
		return err
	}
	if cleanupErr := teardown.OnShellExit(cli, name); cleanupErr != nil && err == nil {
		return cleanupErr
	}
	return err
}

// beginReclaim starts the Image Reclamation sweep for as long as the shell is
// attached, and returns the func that stops it. Called from Shell *after*
// dispatchOp and never before: the ordering is the design, because only once
// this workspace's container exists and references the new image is every
// surviving reference to the old one somebody else's real reference. Run
// earlier and the removal is guaranteed to be refused — the session doing the
// reclaiming would itself be the last holder.
//
// The ref tracked is plan.Image, which is the *base* and never the `:local`
// overlay tag: the overlay is built rather than pulled, so it carries no repo
// digest at all, while the base underneath it is what gains a generation per
// merge. Gated by the plan's resolved `image_reclaim`; the returned stop is
// always live, so the caller defers one thing unconditionally.
func beginReclaim(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, sessionDigest string) func() {
	reclaimCtx, stop := context.WithCancel(ctx)
	if plan.ReclaimImages {
		reclaimImages(reclaimCtx, cli, imagereclaim.Input{Ref: plan.Image.Ref, KeepDigest: sessionDigest})
	}
	return stop
}

// restampImageDigest rewrites the plan's TOOLBOX_IMAGE_DIGEST to the repo
// digest the base image carries in the local store right now — which is what
// the container about to be created actually runs. Without it, a shell opened
// on the same morning as a release is stamped with the digest that Refresh
// has just superseded, and the update prefetch reports it behind an image it
// is already running. Best-effort and create-only: an unreadable store leaves
// the plan's own answer in place, and a connect/start reads the container.
func restampImageDigest(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, op runplan.Op) {
	if op.Action != runplan.ActionCreate {
		return
	}
	// Only a store that did not answer leaves the plan's own value standing;
	// a store that answers with no digest is a local build, and stamping its
	// empty answer is what keeps the prefetch from claiming this session is
	// behind an image it cannot read a digest for.
	digest, answered := imageref.LocalRepoDigest(ctx, cli, plan.Image.Ref)
	if !answered {
		return
	}
	plan.Env = sessionplan.WithImageDigest(plan.Env, digest)
}

// createdImageDigest returns the repo digest the attached container was
// created from — the baseline half of "is this session behind the local
// store?". Read off the container rather than recomputed, so it is right on
// the connect path too, where this process never resolved a digest of its
// own. On the create path the container does not exist yet and the plan env
// about to be written is the same answer by construction.
func createdImageDigest(plan *sessionplan.SessionPlan, inspect container.InspectResponse, op runplan.Op) string {
	if op.Action == runplan.ActionCreate {
		return sessionplan.EnvValue(plan.Env, sessionplan.ImageDigestEnv)
	}
	if inspect.Config == nil {
		// An inspect that carries no Config says nothing about the container.
		// Substituting the plan's digest would answer with what *this* process
		// resolved — the very value that makes the comparison come out equal,
		// hiding a real update instead of admitting the baseline is unknown.
		return ""
	}
	return sessionplan.EnvValue(inspect.Config.Env, sessionplan.ImageDigestEnv)
}

// preflightCreate is the half of the host-config check that can fail: a host
// port another container already publishes can never be bound by the create
// that follows, and the daemon's own refusal names neither the port set nor
// the holder. When the plan asks for it (ProbeHostPorts), it then bind-tests
// each published host address for a non-Docker holder; that probe runs in the
// CLI's own network namespace, which is the host's, since the CLI runs on the
// host, not in a container. Only a create can conflict — connecting to or
// starting an existing container publishes nothing new — so this is the create
// path's gate, called before any image work by Shell and again by
// replaceForRefresh, which turns a start into a create.
//
// Deliberately before the start-up refresh in Shell: a known-fatal conflict
// must not cost the user a registry pull or an overlay build first. Skipped
// when this session publishes nothing, which is the only reason the check ever
// reaches the daemon.
//
// replacing is the running container a Detached Shell Refresh is about to
// remove (zero otherwise): the ports it publishes are freed by that removal,
// so neither check counts them. A stopped one holds no port and frees none.
func preflightCreate(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, replacing container.InspectResponse) error {
	if len(plan.PortBindings) == 0 {
		return nil
	}
	var replacingID string
	var freed network.PortMap
	if replacing.State != nil && replacing.State.Running {
		replacingID = replacing.ID
		if replacing.HostConfig != nil {
			freed = replacing.HostConfig.PortBindings
		}
	}
	if err := preflightPortConflicts(ctx, cli, plan, replacingID); err != nil {
		return err
	}
	if plan.ProbeHostPorts {
		return probeHostPorts(plan, freed)
	}
	return nil
}

// hostPortFree bind-tests a host address and releases it; tests swap it.
var hostPortFree = func(addr string) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return l.Close()
}

// probeHostPorts fails when a published host address cannot be bound on this
// host. It runs after preflightPortConflicts, so a holder it reaches is not a
// container that check would have named. A binding listed in freed, the
// running container the create replaces, is skipped: that container holds it
// until the removal that precedes the create.
func probeHostPorts(plan *sessionplan.SessionPlan, freed network.PortMap) error {
	for port, bindings := range plan.PortBindings {
		for _, b := range bindings {
			if b.HostPort == "" || slices.Contains(freed[port], b) {
				continue
			}
			addr := net.JoinHostPort(b.HostIP.String(), b.HostPort)
			if err := hostPortFree(addr); err != nil {
				return fmt.Errorf("cannot publish %s: a process on this host already holds it (%w); stop it and retry", addr, err)
			}
		}
	}
	return nil
}

// warnReattachMismatch is the half that cannot fail: what this session asked
// for and cannot have, because `ContainerCreate` fixed it for the lifetime of
// the container being joined — published ports and the peer-messaging PID
// namespace. Both prescribe the same targeted recreate, and at most one is
// emitted: a container whose namespace is already wrong says nothing new by
// also reporting the mount.
//
// Read after the start-up refresh has settled the branch, not before, and the
// create guard is why: on the start branch an accepted recreate *is* the
// `toolbox stop` and retry these warnings prescribe, applied — so warning
// first would prescribe a fix seconds before performing it, about a container
// that no longer exists.
func warnReattachMismatch(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, inspect container.InspectResponse, op runplan.Op) {
	if op.Action == runplan.ActionCreate {
		return
	}
	if missing := sessionplan.MissingPublishPorts(plan.PortBindings, inspect); len(missing) > 0 {
		ui.Warning(formatPublishMismatch(plan, inspect, missing))
	}
	if w := peerMismatchWarning(ctx, cli, plan, inspect); w != "" {
		ui.Warning(w)
	} else if w := peerSocketMountWarning(plan, inspect); w != "" {
		ui.Warning(w)
	}
}

// dispatchOp executes the runplan.Op against the Docker daemon and returns
// the resulting container ID. Each Action maps to a distinct Docker-edge
// sequence; the pure decision lives in runplan.Compute and is observed via
// the typed Op rather than being re-derived from inspect data here.
//
// runImage is what this session's container runs — the `:local` overlay when
// one was built, plan.Image otherwise — and it is carried as an argument
// precisely because it is the only ref that means that. Everything else here
// reads plan.Image, which is the base and is what the host-global halves of
// peer messaging are created from.
func dispatchOp(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, op runplan.Op, runImage sessionplan.Image, detached bool) (string, error) {
	switch op.Action {
	case runplan.ActionConnect:
		ui.Info("Connecting to running container " + plan.ContainerName + "...")
		return op.ExistingID, nil

	case runplan.ActionStart:
		ui.Info("Starting stopped container " + plan.ContainerName + "...")
		// The container's binds are fixed, but the volume behind them is not:
		// the documented cleanup is `docker volume rm toolbox-cc-socks`, and
		// starting against a missing one lets the daemon recreate it
		// root-owned, which Claude Code answers by falling back to a private
		// directory in silence. Best-effort — a failure here costs peer
		// messaging, not the shell.
		if plan.PidMode != "" {
			if volErr := ensurePeerSocketVolume(ctx, cli, plan.Image); volErr != nil {
				ui.Warning(peerWarnPrefix + volErr.Error() + " — this session may reach no peer")
			}
		}
		if _, startErr := cli.ContainerStart(ctx, op.ExistingID, client.ContainerStartOptions{}); startErr != nil {
			return "", fmt.Errorf("failed to start container: %w", startErr)
		}
		return op.ExistingID, nil

	case runplan.ActionCreate:
		return createAndStart(ctx, cli, plan, runImage, detached)

	default:
		return "", fmt.Errorf("unknown runplan action: %s", op.Action)
	}
}

// createAndStart owns the not-found Docker path: create the container from the
// SessionPlan, start it, return its ID. Image Freshness has already guaranteed
// the run image is present.
//
// runImage is the ref this container runs (see dispatchOp); plan.Image is the
// base, and stays the base for ensurePeerRuntime below. detached writes the
// Detached Shell label: plan.Detached, or the container this create replaces
// already carried it.
func createAndStart(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, runImage sessionplan.Image, detached bool) (string, error) {
	// Resolved before the bind set is flattened because an unusable anchor or
	// socket volume degrades the session to its own PID namespace, without the
	// shared socket mount, rather than failing it.
	pidMode, planBinds := ensurePeerRuntime(ctx, cli, plan)

	// Unlike peer messaging, no degrade: an Orca Shell without a writable data
	// directory starts no server.
	if v := dataVolume(plan); v.name != "" {
		if err := ensureOwnedVolume(ctx, cli, plan.Image, v); err != nil {
			return "", err
		}
	}
	if m := plan.Migration; m.Volume != "" {
		migrateVolume(ctx, cli, plan.Image, m)
	}

	// One pass, two slices: the daemon wants flattened specs (HostConfig.Binds
	// below), dockeridentity wants the in-container targets it keys group-add
	// on. Reading b.Target here rather than re-parsing the spec keeps that
	// decision on the typed field.
	binds := make([]string, len(planBinds))
	bindTargets := make([]string, len(planBinds))
	for i, b := range planBinds {
		binds[i] = b.String()
		bindTargets[i] = b.Target
	}
	identity := dockeridentity.Resolve(bindTargets)

	// npm keeps npx's lock-protected exec trees under its cache root. Keep the
	// download cache on the host bind, but put those trees on a stable local
	// filesystem; an explicit child bind remains the developer's choice.
	owner := "uid=" + strings.Replace(identity.UserSpec, ":", ",gid=", 1)
	tmpfs := map[string]string{}
	if slices.Contains(bindTargets, "/home/toolbox/.npm") && !slices.Contains(bindTargets, "/home/toolbox/.npm/_npx") {
		tmpfs["/home/toolbox/.npm/_npx"] = "rw,exec," + owner + ",mode=0700"
	}
	if plan.RuntimeDir != "" {
		tmpfs[plan.RuntimeDir] = "rw," + owner + ",mode=0700"
	}

	var labels map[string]string
	if detached {
		labels = runplan.DetachedLabels()
		maps.Copy(labels, runplan.ShareLabels(plan.Share))
	}

	ui.Info("Creating container " + plan.ContainerName + "...")
	resp, createErr := cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: plan.ContainerName,
		Config: &container.Config{
			Image:        runImage.Ref,
			Hostname:     plan.Hostname,
			Tty:          true,
			OpenStdin:    true,
			Cmd:          plan.Cmd,
			WorkingDir:   plan.WorkingDir,
			User:         identity.UserSpec,
			ExposedPorts: plan.ExposedPorts,
			Env:          plan.Env,
			Labels:       labels,
		},
		HostConfig: &container.HostConfig{
			Binds:        binds,
			Tmpfs:        tmpfs,
			GroupAdd:     identity.GroupAdd,
			PortBindings: plan.PortBindings,
			SecurityOpt:  plan.SecurityOpt,
			ExtraHosts:   plan.ExtraHosts,
			// AutoRemove offloads the (slow on macOS Docker Desktop) bind-mount
			// teardown to the daemon: on shell exit we only kill the container,
			// and the daemon's auto-remove worker deletes it asynchronously so
			// the user's prompt is not blocked on the unmount. See teardown.
			AutoRemove: true,
			// Empty for an ordinary session; `container:<anchor>` when the
			// session opted into cross-container peer messaging.
			PidMode: container.PidMode(pidMode),
		},
	})
	if createErr != nil {
		return "", fmt.Errorf("failed to create container: %w", createErr)
	}

	if _, startErr := cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); startErr != nil {
		return "", fmt.Errorf("failed to start container: %w", startErr)
	}
	ui.Success("Container started")
	return resp.ID, nil
}

// Stop stops and removes the toolbox container associated with the workspace.
func Stop(ctx context.Context, cli client.APIClient, workspace string) error {
	return teardown.StopOne(ctx, cli, sessionplan.ContainerNameFor(workspace, ""), teardown.DefaultStopGrace)
}

// StopByName stops and removes the toolbox container for a named shell.
//
// An argument that is already a full toolbox container name (as printed by
// `toolbox list`, or by the peer-mismatch warning) is used verbatim: it is the
// only handle on a container whose name carries a discriminator the CLI cannot
// re-derive from a shell name — a peer opt-in, a profile — and the alternative
// there is `toolbox stop --all`, which takes every sibling shell down with it.
// A named shell whose own name starts with "toolbox-" is the one ambiguous
// case, and it resolves to the container name as typed.
func StopByName(ctx context.Context, cli client.APIClient, name string) error {
	target := sessionplan.NamedContainerName(name)
	if strings.HasPrefix(name, sessionplan.ContainerNamePrefix) {
		target = name
	}
	return teardown.StopOne(ctx, cli, target, teardown.DefaultStopGrace)
}

// StopAll stops and removes every toolbox-managed container on the host.
// Matches the "toolbox-" prefix as well as the legacy singleton name "toolbox".
// Failures on a single container don't short-circuit the rest — partial
// cleanup beats fail-fast when `--all` is meant to be a bulk sweep.
func StopAll(ctx context.Context, cli client.APIClient) error {
	items, err := toolboxContainers(ctx, cli)
	if err != nil {
		return err
	}

	found := 0
	var errs []error
	for _, c := range items {
		if err := teardown.StopOne(ctx, cli, containerName(c), teardown.DefaultStopGrace); err != nil {
			errs = append(errs, err)
			continue
		}
		found++
	}
	if found == 0 && len(errs) == 0 {
		ui.Warning("No toolbox containers found")
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// toolboxContainers lists every toolbox-managed container on the host (all
// states). It centralizes the daemon-side name pre-filter, the nameless-entry
// guard, and the authoritative IsToolboxContainerName test so StopAll and List
// agree on the container set at the query level — not just the name predicate.
func toolboxContainers(ctx context.Context, cli client.APIClient) ([]container.Summary, error) {
	args := make(client.Filters).Add("name", "toolbox")
	list, err := cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: args})
	if err != nil {
		return nil, fmt.Errorf("failed to list containers: %w", err)
	}

	var out []container.Summary
	for _, c := range list.Items {
		if len(c.Names) == 0 {
			continue
		}
		if !sessionplan.IsToolboxContainerName(containerName(c)) {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// containerName returns the container's primary name without Docker's leading
// "/". Callers must guarantee Names is non-empty: toolboxContainers filters
// nameless entries out for List/StopAll, preflightPortConflicts guards its own
// raw ContainerList the same way.
func containerName(c container.Summary) string {
	return strings.TrimPrefix(c.Names[0], "/")
}

// Item is one row of the host's toolbox-container inventory. Workspace is the
// host path bind-mounted at /workspace, or "-" when no such bind exists
// (e.g. a legacy container). Status is the Docker human status string
// ("Up 2 hours", "Exited (0) 3 minutes ago"). Detached marks a Detached
// Shell, which no terminal exit removes.
type Item struct {
	Name      string
	Workspace string
	Status    string
	Detached  bool
}

// List returns every toolbox-managed container on the host (all states),
// sorted by name. It reuses the same name predicate as StopAll so the two
// agree on what counts as a toolbox container.
func List(ctx context.Context, cli client.APIClient) ([]Item, error) {
	summaries, err := toolboxContainers(ctx, cli)
	if err != nil {
		return nil, err
	}

	items := make([]Item, 0, len(summaries))
	for _, c := range summaries {
		// The anchor carries the toolbox- prefix so StopAll sweeps it up, but
		// it is not a shell anyone opened — listing it as one would invite a
		// `toolbox stop` on infrastructure.
		if containerName(c) == sessionplan.PeerAnchorContainerName {
			continue
		}
		items = append(items, Item{
			Name:      containerName(c),
			Workspace: workspaceOf(c),
			Status:    c.Status,
			Detached:  runplan.DetachedInLabels(c.Labels),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

// workspaceOf extracts the host path bound at /workspace from a container
// summary, or "-" when no such bind is present.
func workspaceOf(c container.Summary) string {
	for _, m := range c.Mounts {
		if m.Destination == mountplan.WorkspaceTarget {
			return m.Source
		}
	}
	return "-"
}
