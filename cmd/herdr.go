package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	cerrdefs "github.com/containerd/errdefs"
	dockercontainer "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/spf13/cobra"

	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/container"
	"github.com/filippolmt/toolbox/internal/herdrcore"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
	"github.com/filippolmt/toolbox/internal/ui"
)

var herdrProfile string // persistent on herdr: every subcommand acts on this profile's Herdr Core Shell
var herdrShare []string
var herdrShellShare []string
var herdrReregister bool

// herdrHost is the host's herdr-core the Herdr Core Shell registers with;
// tests swap it.
var herdrHost herdrcore.Host = herdrcore.HostCLI()

var herdrCmd = &cobra.Command{
	Use:   "herdr [dir]",
	Short: "Start herdr-core in a detached Herdr Core Shell and add it to the Herdr desktop app",
	Long: `Start the Herdr Core Shell: a detached toolbox container that hosts
herdr-core for the Herdr desktop app (herdr.app). The command registers it with
the host's herdr-core (hc) as the machine toolbox (toolbox-<profile>), reached
through 'docker exec' rather than ssh; herdr-core installs its own hc in the
container. Spaces on that machine run their terminals and agents in the
container until 'toolbox herdr stop'. A re-run leaves a known machine alone,
or updates it when the container has no hc (one the run created, or one a
Session Reload recreated); --reregister removes and adds it again. A machine
of that name on another connection is refused unless --reregister. Without hc
on the host, the Shell starts, herdr.app cannot see it yet, and a warning on
stderr gives the hc machine add command to run later.

The workspace is the absolute dir argument, or the herdr_workspace config key,
or else the running Herdr Core Shell's. One Herdr Core Shell per host and
--profile. On a running one the command reports its workspace, which it keeps,
and creates nothing unless its image is behind: then it lists what a
replacement would end and asks (a Detached Shell Refresh; no tty, no offer).
'toolbox herdr shell' opens a terminal in it. The Herdr TUI
('herdr' inside a toolbox shell) is unrelated. See docs/herdr.md.`,
	Args: usageArgs(cobra.MaximumNArgs(1)),
	RunE: runHerdr,
}

var herdrStopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop and remove the Herdr Core Shell; its state under ~/.toolbox/herdr-core stays",
	Args:  usageArgs(cobra.NoArgs),
	RunE:  runHerdrStop,
}

var herdrShellCmd = &cobra.Command{
	Use:   "shell",
	Short: "Open a terminal in the running Herdr Core Shell; exiting leaves herdr-core running",
	Args:  usageArgs(cobra.NoArgs),
	RunE:  runHerdrShell,
}

// runHerdrShell attaches a terminal to the running Herdr Core Shell, planned
// off its workspace and --share set, so a recreate on the way in (refresh,
// Session Reload) keeps it the Herdr Core Shell on the same binds; the re-entry
// form re-runs this command.
func runHerdrShell(cmd *cobra.Command, _ []string) error {
	profile, err := resolveShellProfile(cmd, herdrProfile, herdrShellShare)
	if err != nil {
		return err
	}
	running, err := runningHerdrCoreShellOf(profile)
	if err != nil {
		return err
	}
	if profile != nil { // without one, --share was refused above
		if profile.Share, err = shareToPlan(running, profile.Share, config.HerdrCoreShell); err != nil {
			return err
		}
	}
	return startSession(sessionIntent{
		Plan: sessionplan.PlanInput{
			Cfg:         cfg,
			Workspace:   sessionplan.EnvValue(running.Config.Env, sessionplan.HostWorkspaceEnv),
			Profile:     profile,
			HerdrCore:   true,
			HerdrAttach: true,
		},
		Reentry: append([]string{"herdr", "shell"}, reentryFlags(cmd.Flags(), nil)...),
	})
}

// runHerdr opens the Herdr Core Shell through startSession like `shell` does
// (the session plan makes it the Herdr Core Shell), then adds its machine.
func runHerdr(cmd *cobra.Command, args []string) error {
	profile, err := resolveShellProfile(cmd, herdrProfile, herdrShare)
	if err != nil {
		return err
	}
	var ws string // sessionplan checks it, the same way as herdr_workspace
	if len(args) == 1 {
		ws = args[0]
	}
	// A running Herdr Core Shell keeps its workspace and --share set, joined
	// or replaced by a Detached Shell Refresh; sessionplan plans on the
	// workspace and keeps the request for the mismatch report.
	var running string
	var asked []string // a --share the running Shell does not record
	if shell, err := runningHerdrCoreShellOf(profile); err == nil {
		running = sessionplan.EnvValue(shell.Config.Env, sessionplan.HostWorkspaceEnv)
		if profile != nil { // without one, --share was refused above
			profile.Share, asked = startShare(shell, profile.Share)
		}
	}
	warnIfNewProfile(hostBestEffort(), profile)
	return startSession(sessionIntent{
		Plan: sessionplan.PlanInput{Cfg: cfg, Workspace: ws, Profile: profile, HerdrCore: true, HerdrRunning: running},
		Around: func(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan) (func() error, error) {
			return awaitHerdr(ctx, cli, plan, cmd.OutOrStdout(), cmd.ErrOrStderr(), asked)
		},
	})
}

// awaitHerdr reads whether the start joins a running Herdr Core Shell, and
// returns what runs after it: the report on w of the Shell it joined or
// created (asked is a --share the running Shell does not record), then its
// machine, with a warning on errW when it could not be registered.
func awaitHerdr(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, w, errW io.Writer, asked []string) (func() error, error) {
	start := inspectJoin(ctx, cli, plan.ContainerName)
	return func() error {
		// A Shell a Detached Shell Refresh replaced is one this run
		// created: no join report, and its machine is updated. A
		// re-read that fails proves neither, so it says nothing and
		// leaves the binary probe to decide the machine.
		join, replaced, unread := start.settle(ctx, cli, plan.ContainerName)
		switch {
		case join:
			reportHerdrJoin(w, plan, start.found.Config.Env)
		case !unread: // created: replaced, new, or new in place of one gone since runHerdr's inspect
			reportHerdrCreated(w, plan)
		}
		if !unread { // what both reports vouch for, the --share set kept too
			reportKeptShare(w, config.HerdrCoreShell, plan, asked)
		}
		if join {
			reportHerdrPredatesHcHost(w, start.found.Config.Env)
		}
		return addHerdrMachine(ctx, cli, plan.ContainerName, !start.joining || replaced, w, errW)
	}, nil
}

// reportHerdrJoin says the Herdr Core Shell was already running and on which
// workspace, and that a different requested workspace needs a stop first.
func reportHerdrJoin(w io.Writer, plan *sessionplan.SessionPlan, runningEnv []string) {
	served := sessionplan.EnvValue(runningEnv, sessionplan.HostWorkspaceEnv)
	_, _ = fmt.Fprintf(w, "The Herdr Core Shell %s is already running on %s", plan.ContainerName, served)
	if want := plan.RequestedWorkspace; want != "" && !sessionplan.SameWorkspace(want, served) {
		_, _ = fmt.Fprintf(w, "; it keeps %s; to mount %s, %s first", served, want, config.HerdrCoreShell.Stop())
	}
	_, _ = fmt.Fprintln(w, ".")
}

// reportHerdrPredatesHcHost says a joined Herdr Core Shell created without the
// Host Terminal Relay's return address needs a recreate for hc-host.
func reportHerdrPredatesHcHost(w io.Writer, runningEnv []string) {
	if sessionplan.EnvValue(runningEnv, sessionplan.HerdrMachineEnv) == "" {
		_, _ = fmt.Fprintf(w, "It predates hc-host (it has no %s): %s, then toolbox herdr, to reach the host's agents from it.\n", sessionplan.HerdrMachineEnv, config.HerdrCoreShell.Stop())
	}
}

// reportHerdrCreated says a Herdr Core Shell this run created, by a Detached
// Shell Refresh or in place of one gone since runHerdr's inspect, runs the
// workspace of the Shell it found when the command asked for another one. A
// new Shell with none found before it says nothing: its plan requests no
// other workspace.
func reportHerdrCreated(w io.Writer, plan *sessionplan.SessionPlan) {
	served := sessionplan.EnvValue(plan.Env, sessionplan.HostWorkspaceEnv)
	if want := plan.RequestedWorkspace; want != "" && !sessionplan.SameWorkspace(want, served) {
		_, _ = fmt.Fprintf(w, "The Herdr Core Shell %s runs on %s; to mount %s, %s first.\n", plan.ContainerName, served, want, config.HerdrCoreShell.Stop())
	}
}

// runningHerdrCoreShellOf returns the running Herdr Core Shell of profile, or
// an error naming the command that starts one.
func runningHerdrCoreShellOf(profile *mountplan.Profile) (dockercontainer.InspectResponse, error) {
	name, err := sessionplan.HerdrCoreContainerName(profile)
	if err != nil {
		return dockercontainer.InspectResponse{}, err
	}
	return runningSingleton(name, "", "no Herdr Core Shell "+name+" is running: start it with toolbox herdr")
}

// addHerdrMachine registers the Herdr Core Shell called shell with the host's
// herdr-core, or warns on errW how to once the host has hc. A Shell this run
// created and could not register (herdr-core failed, or the name is taken on
// another connection) is removed: left running, it would be a detached
// container nothing uses.
func addHerdrMachine(ctx context.Context, cli client.APIClient, shell string, created bool, w, errW io.Writer) error {
	machine := sessionplan.HerdrMachineName(shell)
	via, err := herdrcore.Via(shell)
	if err == nil {
		// A running Shell was maybe recreated without toolbox herdr (Session
		// Reload, start-up refresh): its layer may have lost herdr-core.
		lacksHerdrCore := func() (bool, error) {
			if created {
				return true, nil
			}
			ok, err := herdrcore.Installed(ctx, cli, shell)
			return !ok, err
		}
		err = registerHerdrMachine(machine, via, lacksHerdrCore)
	}
	if errors.Is(err, herdrcore.ErrNoHC) {
		// A warning, apart from the start report: exit 0 with no machine reads
		// as a Shell herdr.app sees. via is a plain container name and fixed
		// words: single quotes suffice.
		ui.WarningTo(errW, fmt.Sprintf("herdr.app cannot see the Herdr Core Shell %s yet: this host has no hc (herdr-core) on its PATH. Once herdr-core is installed, run toolbox herdr again, or register it with:", shell))
		_, _ = fmt.Fprintf(errW, "  hc machine add --name %s --install --via '%s'\n", machine, via)
		return nil
	}
	if err != nil {
		var taken *machineTakenError
		if !errors.As(err, &taken) {
			err = fmt.Errorf("herdr-core could not register the machine %s: %w", machine, err)
		}
		if created {
			return errors.Join(err, container.StopByName(ctx, cli, shell))
		}
		return err
	}
	_, _ = fmt.Fprintf(w, "herdr-core reaches the Herdr Core Shell %s as the machine %s: open herdr.app.\n", shell, machine)
	return nil
}

// machineTakenError is toolbox refusing a machine of the Shell's name that
// herdr-core reaches another way, not a failure of herdr-core's own.
type machineTakenError struct{ machine, target string }

func (e *machineTakenError) Error() string {
	return fmt.Sprintf("the host's herdr-core already has a machine %s reached through %q, not this Shell; "+
		"to replace it, run toolbox herdr --reregister", e.machine, e.target)
}

// registerHerdrMachine adds machine reached through via unless the host's
// herdr-core already knows it on that connection. A known machine is updated
// when lacksHerdrCore reports a container without herdr-core (one this run
// created, or a recreate that lost the old container's layer); update
// reinstalls it. --reregister removes it and adds it again. A machine of that
// name on another connection may be the developer's own: it is refused unless
// --reregister.
func registerHerdrMachine(machine, via string, lacksHerdrCore func() (bool, error)) error {
	machines, err := herdrHost.Machines()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(machines, func(m herdrcore.Machine) bool { return m.Name == machine }); i >= 0 {
		// hc lists a --via machine's target as the --via command verbatim.
		same := machines[i].Via && machines[i].Target == via
		switch {
		case !same && !herdrReregister:
			return &machineTakenError{machine: machine, target: machines[i].Target}
		case herdrReregister:
			if err := herdrHost.Remove(machine); err != nil {
				return err
			}
		default:
			if missing, err := lacksHerdrCore(); err != nil || !missing {
				return err
			}
			return herdrHost.Update(machine)
		}
	}
	return herdrHost.Add(machine, via)
}

func runHerdrStop(cmd *cobra.Command, _ []string) error {
	profile, err := resolveShellProfile(cmd, herdrProfile, nil)
	if err != nil {
		return err
	}
	name, err := sessionplan.HerdrCoreContainerName(profile)
	if err != nil {
		return err
	}
	return withDocker(func(ctx context.Context, cli client.APIClient) error {
		// No Herdr Core Shell is the goal already reached: quiet, unlike `toolbox stop`.
		if _, err := cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{}); cerrdefs.IsNotFound(err) {
			return nil
		}
		return container.StopByName(ctx, cli, name)
	})
}

func init() {
	herdrCmd.PersistentFlags().StringVar(&herdrProfile, "profile", "",
		"the toolbox profile whose Herdr Core Shell to act on (its own credentials and herdr-core state)")
	herdrCmd.Flags().StringSliceVar(&herdrShare, "share", nil,
		"under --profile, keep the named tools on the host's ~/.toolbox/ root (see toolbox shell --share); a running Herdr Core Shell keeps the set it was started with")
	herdrCmd.Flags().BoolVar(&herdrReregister, "reregister", false,
		"remove the machine from the host's herdr-core and add it again, reinstalling hc in the Shell")
	herdrShellCmd.Flags().StringSliceVar(&herdrShellShare, "share", nil,
		"under --profile, the --share the Herdr Core Shell was started with; one it records needs no flag, and a different set is refused")
	herdrCmd.AddCommand(herdrStopCmd, herdrShellCmd)
	rootCmd.AddCommand(herdrCmd)
}
