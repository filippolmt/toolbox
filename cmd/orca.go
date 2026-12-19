package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	dockercontainer "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/spf13/cobra"

	"github.com/filippolmt/toolbox/internal/container"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/orca"
	"github.com/filippolmt/toolbox/internal/runplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
	"github.com/filippolmt/toolbox/internal/ui"
)

var orcaVersion string
var orcaProfile string // persistent on orca: every subcommand acts on this profile's Orca Shell
var orcaShare []string
var orcaShellShare []string

// orcaOffer asks the running Orca Shell for a pairing link; tests swap it.
var orcaOffer = func(ctx context.Context, cli client.APIClient, container string) (string, error) {
	return orca.Offer(ctx, cli, container)
}

// orcaDesktop is the Orca desktop app runOrca takes the server version from
// when --version is unset, and registers the runtime with; tests swap it.
var orcaDesktop = orca.HostDesktop()

// orcaReadyTimeout bounds the wait for the pairing link: a first start
// downloads the server before it runs.
const orcaReadyTimeout = 3 * time.Minute

var orcaCmd = &cobra.Command{
	Use:   "orca [dir]",
	Short: "Start Orca's runtime in a detached Orca Shell and pair the desktop app with it",
	Long: `Start the Orca Shell: a detached toolbox container that runs the Orca
server (stablyai/orca) at the Orca desktop app's version (--version
overrides it), published on host 127.0.0.1:` + sessionplan.OrcaPort + `. The command returns once the server is ready and
the desktop app lists it as the environment toolbox (toolbox-<profile>);
'toolbox orca pair' pairs it again. The runtime keeps running until
'toolbox orca stop'.

The workspace is the absolute dir argument, or the orca_workspace config key,
or else the running Orca Shell's.
One Orca Shell per host and --profile. On a running one the command reports
its state and creates nothing unless its image is behind: then it lists what a
replacement would end, names the server version the replacement would run when
it differs from the running one's, and asks (a Detached Shell Refresh; no tty,
no offer). Otherwise a different server version needs 'toolbox orca stop'
first. 'toolbox orca shell' opens a terminal in it. See docs/orca.md.`,
	Args: usageArgs(cobra.MaximumNArgs(1)),
	RunE: runOrca,
}

var orcaStopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop and remove the Orca Shell",
	Args:  usageArgs(cobra.NoArgs),
	RunE:  runOrcaStop,
}

var orcaPairCmd = &cobra.Command{
	Use:   "pair",
	Short: "Pair the Orca desktop app with the running Orca Shell again",
	Long: `Remove the Orca Shell's environment (toolbox, or toolbox-<profile>) from
the Orca desktop app and add it again from a fresh pairing offer: the way back
after the server's identity changed. The Orca Shell must be running.`,
	Args: usageArgs(cobra.NoArgs),
	RunE: runOrcaPair,
}

// runOrca validates the flags before any container work (only an inspect of a
// running Orca Shell: under a profile for its --share set, and for the version
// and workspace the command does not resolve), then opens the Orca Shell
// through startSession like `shell` does; the session plan makes it the Orca
// Shell.
func runOrca(cmd *cobra.Command, args []string) error {
	profile, err := resolveShellProfile(cmd, orcaProfile, orcaShare)
	if err != nil {
		return err
	}
	var ws string // sessionplan checks it, the same way as orca_workspace
	if len(args) == 1 {
		ws = args[0]
	}
	version, err := orca.ResolveVersion(orcaVersion, orcaDesktop)
	if err != nil && orcaVersion != "" {
		return &usageError{err: err}
	}
	noVersion := err != nil
	noWorkspace := ws == "" && cfg.OrcaWorkspace == ""
	// A running Orca Shell keeps its --share set under a profile, and
	// supplies what the command cannot resolve: it is joined and reported at
	// its own version and workspace. Without either need there is no inspect.
	var running dockercontainer.InspectResponse // zero, no Config, when none runs
	if profile != nil || noVersion || noWorkspace {
		running, _ = runningOrcaShellOf(profile)
	}
	var asked []string  // a --share the running Shell does not record
	if profile != nil { // without one, --share was refused above
		profile.Share, asked = startShare(running, profile.Share)
	}
	if c := running.Config; c != nil && noVersion {
		version, err = sessionplan.EnvValue(c.Env, sessionplan.OrcaVersionEnv), nil
	}
	if c := running.Config; c != nil && noWorkspace {
		ws = sessionplan.EnvValue(c.Env, sessionplan.HostWorkspaceEnv)
	}
	if err != nil {
		return &usageError{err: err}
	}
	warnIfNewProfile(hostBestEffort(), profile)

	return startSession(sessionIntent{
		Plan: sessionplan.PlanInput{
			Cfg:         cfg,
			Workspace:   ws,
			Profile:     profile,
			OrcaVersion: version,
		},
		Around: func(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan) (func() error, error) {
			return awaitPairing(ctx, cli, plan, cmd, asked)
		},
	})
}

// awaitPairing notes where in the server log this start's readiness record
// will land, and returns the wait for it. A running Orca Shell is joined: the
// log as of its latest server start says whether that server still serves,
// and the report says it was already running. A new one, or one a Detached
// Shell Refresh put in place of the joined one, appends past what the log
// holds now, which may end in an earlier container's record. asked is a
// --share the running Orca Shell does not record, for the report.
func awaitPairing(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, cmd *cobra.Command, asked []string) (func() error, error) {
	logPath := plan.OrcaLogPath()
	var offset int64
	start := inspectJoin(ctx, cli, plan.ContainerName)
	if info, statErr := os.Stat(logPath); statErr == nil {
		offset = info.Size()
	}
	return func() error {
		// A re-read that fails proves no replacement: the join stands, as
		// toolbox herdr reads it, but no "already running" line vouches for it.
		// The kept --share set is reported unless the re-read failed: for a
		// Shell it confirms joined or replaced, and for one this start
		// created, since one gone since runOrca's inspect is created with the
		// set planned from it.
		join, replaced, unread := start.settle(ctx, cli, plan.ContainerName)
		if start.joining && !replaced {
			offset = 0
		}
		report := func() {
			if join {
				reportJoin(cmd.OutOrStdout(), plan, start.found.Config.Env)
			}
			if !unread {
				reportKeptShare(cmd.OutOrStdout(), orcaShellKind, plan, asked)
			}
		}
		return servePairing(ctx, cli, plan, cmd, offset, report)
	}, nil
}

// servePairing waits for the readiness record past offset, runs report (what
// the start says about a running Orca Shell) once the server is up, relays
// the start's warnings and pairs the desktop app with the server.
func servePairing(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, cmd *cobra.Command, offset int64, report func()) error {
	logPath := plan.OrcaLogPath()
	_, err := orca.WaitPairing(logPath, offset, orcaReadyTimeout)
	if errors.Is(err, orca.ErrNotStarted) {
		// Nothing will ever serve in it: remove it rather than leave it running empty.
		return errors.Join(err, container.StopByName(ctx, cli, plan.ContainerName))
	}
	if err != nil {
		return fmt.Errorf("%w (the Orca Shell %s keeps running; toolbox orca stop removes it)", err, plan.ContainerName)
	}
	report()
	if warnings, err := orca.Warnings(logPath, offset); err == nil {
		for _, w := range warnings {
			ui.Warning(w)
		}
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Orca is serving on 127.0.0.1:%s.\n", sessionplan.OrcaPort)
	// Unreadable is unknown: Pair then keeps a listed environment.
	serving, _ := orca.Serving(logPath, offset)
	return pairOrcaShell(ctx, cli, plan.ContainerName, serving, false, cmd)
}

// startJoin is what a singleton Shell's start found under the plan's name
// before it: found, that inspect (zero when it failed), and joining when it
// is the Shell running detached, so the start joins it or a Detached Shell
// Refresh replaces it.
type startJoin struct {
	found   dockercontainer.InspectResponse
	joining bool
}

// inspectJoin reads the singleton Shell named name before its start.
func inspectJoin(ctx context.Context, cli client.APIClient, name string) startJoin {
	res, err := cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	c := res.Container
	return startJoin{found: c, joining: err == nil && c.State != nil && c.State.Running && runplan.IsDetached(c)}
}

// settle reads the Shell a start was joining again after its session:
// replaced when a Detached Shell Refresh put another container in its place,
// unread when the re-read failed, which proves neither, and join when the
// re-read confirms the join (the joined Shell's Config is set:
// runplan.IsDetached read its labels). All false for a start that was not
// joining.
func (s startJoin) settle(ctx context.Context, cli client.APIClient, name string) (join, replaced, unread bool) {
	if !s.joining {
		return false, false, false
	}
	after, err := cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	replaced, unread = err == nil && after.Container.ID != s.found.ID, err != nil
	return !replaced && !unread, replaced, unread
}

var orcaShellCmd = &cobra.Command{
	Use:   "shell",
	Short: "Open a terminal in the running Orca Shell; exiting leaves Orca running",
	Args:  usageArgs(cobra.NoArgs),
	RunE:  runOrcaShell,
}

// runOrcaShell attaches a terminal to the running Orca Shell. The plan takes
// the server version, workspace and --share set off that container, so a
// recreate on the way in (refresh, Session Reload) brings the server back on
// the same binds; the re-entry form re-runs this command, not `toolbox shell`.
func runOrcaShell(cmd *cobra.Command, _ []string) error {
	profile, err := resolveShellProfile(cmd, orcaProfile, orcaShellShare)
	if err != nil {
		return err
	}
	running, err := runningOrcaShellOf(profile)
	if err != nil {
		return err
	}
	if profile != nil { // without one, --share was refused above
		if profile.Share, err = shareToPlan(running, profile.Share, orcaShellKind); err != nil {
			return err
		}
	}
	env := running.Config.Env
	return startSession(sessionIntent{
		Plan: sessionplan.PlanInput{
			Cfg:         cfg,
			Workspace:   sessionplan.EnvValue(env, sessionplan.HostWorkspaceEnv),
			Profile:     profile,
			OrcaVersion: sessionplan.EnvValue(env, sessionplan.OrcaVersionEnv),
			OrcaAttach:  true,
		},
		Reentry: append([]string{"orca", "shell"}, reentryFlags(cmd.Flags(), nil)...),
	})
}

// runningOrcaShellOf returns the running Orca Shell of profile, or a zero
// inspect and an error naming the command that starts one.
func runningOrcaShellOf(profile *mountplan.Profile) (dockercontainer.InspectResponse, error) {
	name, err := sessionplan.OrcaContainerName(profile)
	if err != nil {
		return dockercontainer.InspectResponse{}, err
	}
	return runningSingleton(name, sessionplan.OrcaVersionEnv, "no Orca Shell "+name+" is running: start it with toolbox orca")
}

// runningSingleton returns the running Detached Shell called name, its Config
// set, which must carry gate in its env when gate is set; else an error saying
// missing.
func runningSingleton(name, gate, missing string) (dockercontainer.InspectResponse, error) {
	var running dockercontainer.InspectResponse
	err := withDocker(func(ctx context.Context, cli client.APIClient) error {
		res, err := cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
		if err != nil && !cerrdefs.IsNotFound(err) {
			return err
		}
		c := res.Container
		if err != nil || c.State == nil || !c.State.Running || !runplan.IsDetached(c) || c.Config == nil ||
			(gate != "" && sessionplan.EnvValue(c.Config.Env, gate) == "") {
			return errors.New(missing)
		}
		running = c
		return nil
	})
	return running, err
}

// singletonKind is how a message names a singleton Shell: what it is called
// and the command that stops it.
type singletonKind struct{ noun, stop string }

var (
	orcaShellKind      = singletonKind{noun: "Orca Shell", stop: "toolbox orca stop"}
	herdrCoreShellKind = singletonKind{noun: "Herdr Core Shell", stop: "toolbox herdr stop"}
)

// shareToPlan is the --share set to plan the running singleton Shell of kind
// with: the one it records, since its binds are fixed at create, and a flag
// that differs is refused, naming kind's stop. A Shell created before the
// record keeps the flag's.
func shareToPlan(running dockercontainer.InspectResponse, flag []string, kind singletonKind) ([]string, error) {
	share, asked := startShare(running, flag)
	if asked != nil {
		return nil, fmt.Errorf("the %s was started %s: run it without --share, or %s first to start it with another", kind.noun, startedWith(share), kind.stop)
	}
	return share, nil
}

// startShare is the --share set to plan the running singleton Shell with
// (zero inspect: none runs): the one it records, as a start that joins or
// refreshes it keeps its binds, else the flag's; and asked, the flag's set
// when it differs from the recorded one, nil otherwise.
func startShare(running dockercontainer.InspectResponse, flag []string) (share, asked []string) {
	recorded, ok := runplan.Share(running)
	switch {
	case !ok:
		return flag, nil
	case len(flag) > 0 && !mountplan.SameShare(flag, recorded):
		return recorded, flag
	}
	return recorded, nil
}

// reportKeptShare says the singleton Shell of kind runs the --share set the
// plan carries, the one it records, when the command asked for another
// (asked; nil when it did not).
func reportKeptShare(w io.Writer, kind singletonKind, plan *sessionplan.SessionPlan, asked []string) {
	if asked == nil {
		return
	}
	_, _ = fmt.Fprintf(w, "The %s %s runs %s; for --share %s, %s first.\n",
		kind.noun, plan.ContainerName, startedWith(plan.Share), strings.Join(asked, ","), kind.stop)
}

// startedWith names a recorded --share set the way a refusal or a report
// says it: "with --share gh,claude", or "without --share" for an empty one.
func startedWith(recorded []string) string {
	if len(recorded) == 0 {
		return "without --share"
	}
	return "with --share " + strings.Join(recorded, ",")
}

// withDocker runs fn with the Docker client every orca subcommand uses and a
// context cancelled on SIGINT/SIGTERM.
func withDocker(fn func(context.Context, client.APIClient) error) error {
	cli, err := newDockerClient()
	if err != nil {
		return dockerClientErr(err)
	}
	defer cli.Close()
	ctx, stop := signalCtx()
	defer stop()
	return fn(ctx, cli)
}

// reportJoin says the Orca Shell was already running, at which version, and
// that a different requested version or workspace needs a stop first.
func reportJoin(w io.Writer, plan *sessionplan.SessionPlan, runningEnv []string) {
	running := sessionplan.EnvValue(runningEnv, sessionplan.OrcaVersionEnv)
	_, _ = fmt.Fprintf(w, "The Orca Shell %s is already running Orca %s", plan.ContainerName, running)
	if want := sessionplan.EnvValue(plan.Env, sessionplan.OrcaVersionEnv); want != running {
		_, _ = fmt.Fprintf(w, "; to run %s, toolbox orca stop first", want)
	}
	served := sessionplan.EnvValue(runningEnv, sessionplan.HostWorkspaceEnv)
	if want := sessionplan.EnvValue(plan.Env, sessionplan.HostWorkspaceEnv); !sessionplan.SameWorkspace(want, served) {
		_, _ = fmt.Fprintf(w, "; it keeps serving %s; to serve %s, toolbox orca stop first", served, want)
	}
	_, _ = fmt.Fprintln(w, ".")
}

// pairOrcaShell registers the Orca Shell named shell with the desktop app;
// serving is its server, against which a listed environment is checked.
func pairOrcaShell(ctx context.Context, cli client.APIClient, shell string, serving orca.Server, force bool, cmd *cobra.Command) error {
	offer := func() (string, error) { return orcaOffer(ctx, cli, shell) }
	return orca.Pair(orcaDesktop, orca.EnvironmentName(shell), serving, force, offer, cmd.OutOrStdout())
}

func runOrcaPair(cmd *cobra.Command, _ []string) error {
	name, err := orcaShellName(cmd)
	if err != nil {
		return err
	}
	return withDocker(func(ctx context.Context, cli client.APIClient) error {
		return pairOrcaShell(ctx, cli, name, orca.Server{}, true, cmd)
	})
}

func runOrcaStop(cmd *cobra.Command, _ []string) error {
	name, err := orcaShellName(cmd)
	if err != nil {
		return err
	}
	return withDocker(func(ctx context.Context, cli client.APIClient) error {
		// No Orca Shell is the goal already reached: quiet, unlike `toolbox stop`.
		if _, err := cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{}); cerrdefs.IsNotFound(err) {
			return nil
		}
		return container.StopByName(ctx, cli, name)
	})
}

// orcaShellName is the container name of the --profile's Orca Shell.
func orcaShellName(cmd *cobra.Command) (string, error) {
	profile, err := resolveShellProfile(cmd, orcaProfile, nil)
	if err != nil {
		return "", err
	}
	return sessionplan.OrcaContainerName(profile)
}

func init() {
	orcaCmd.PersistentFlags().StringVar(&orcaProfile, "profile", "",
		"the toolbox profile whose Orca Shell to act on (its own credentials and Orca data)")
	orcaCmd.Flags().StringVar(&orcaVersion, "version", "",
		"Orca server release to run (e.g. 1.4.262); default: the installed Orca desktop app's version")
	orcaCmd.Flags().StringSliceVar(&orcaShare, "share", nil,
		"under --profile, keep the named tools on the host's ~/.toolbox/ root (see toolbox shell --share); a running Orca Shell keeps the set it was started with")
	orcaShellCmd.Flags().StringSliceVar(&orcaShellShare, "share", nil,
		"under --profile, the --share the Orca Shell was started with; one it records needs no flag, and a different set is refused")
	orcaCmd.AddCommand(orcaStopCmd, orcaPairCmd, orcaShellCmd)
	rootCmd.AddCommand(orcaCmd)
}
