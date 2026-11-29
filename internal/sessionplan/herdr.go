package sessionplan

import (
	"cmp"
	"strings"

	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/mountplan"
)

// Herdr Core Shell: the Detached Shell that hosts herdr-core for the Herdr
// desktop app, one per host and Profile. → CONTEXT.md, Herdr Core Shell.

// HerdrCoreStateTarget is herdr-core's Unix state home ($XDG_STATE_HOME
// unset): where the Shell mounts its state volume. Off the Host Share on
// purpose: herdr-core keeps its sockets there when no runtime directory
// exists, and a Host Share bind cannot hold one.
const HerdrCoreStateTarget = "/home/toolbox/.local/state/herdr-core"

// HerdrMachineEnv carries, into the Herdr Core Shell, the machine the host's
// hc reaches it as: the return address hc-host signs a Host Terminal Relay
// send with (CONTEXT.md, Host Terminal Relay).
const HerdrMachineEnv = "TOOLBOX_HERDR_MACHINE"

// HerdrMachineName is the machine a Herdr Core Shell registers as: toolbox,
// or toolbox-<profile>.
func HerdrMachineName(container string) string {
	return "toolbox" + strings.TrimPrefix(container, ContainerNamePrefix+config.HerdrCoreShell.Base)
}

// HerdrCoreContainerName is `toolbox-herdr`, or `toolbox-herdr-<profile>`.
func HerdrCoreContainerName(profile *mountplan.Profile) (string, error) {
	n, err := herdrCoreNames(profile)
	return n.container, err
}

func herdrCoreNames(profile *mountplan.Profile) (singletonNameSet, error) {
	return singletonNames(config.HerdrCoreShell, profile)
}

// herdrDetached is `toolbox herdr`: the Herdr Core Shell started detached,
// which is also the one plan that offers a Detached Shell Refresh on join.
func herdrDetached(in PlanInput) bool { return in.HerdrCore && !in.HerdrAttach }

// herdrCoreWorkspaces returns the workspace the Shell is planned on and the
// one the command requested: the dir argument when given, else
// herdr_workspace. A running Shell's own (HerdrRunning) wins the plan, so a
// join or a Detached Shell Refresh never retargets it; the request is still
// checked, and returned for the mismatch report.
func herdrCoreWorkspaces(in PlanInput) (planned, requested string, err error) {
	requestedOrNoneRunning := in.Workspace != "" || in.Cfg.HerdrWorkspace != "" || in.HerdrRunning == ""
	if requestedOrNoneRunning {
		if requested, err = singletonWorkspace(in, config.HerdrCoreShell, in.Cfg.HerdrWorkspace); err != nil {
			return "", "", err
		}
	}
	if in.HerdrRunning == "" {
		return requested, requested, nil
	}
	in.Workspace = in.HerdrRunning
	planned, err = singletonWorkspace(in, config.HerdrCoreShell, "")
	return planned, cmp.Or(requested, planned), err
}
