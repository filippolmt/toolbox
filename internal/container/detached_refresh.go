package container

import (
	"context"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/filippolmt/toolbox/internal/imagefreshness"
	"github.com/filippolmt/toolbox/internal/runplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

// Detached Shell Refresh: the offer a join of a running Herdr Core Shell or
// Orca Shell makes when its image is behind. → CONTEXT.md, Detached Shell Refresh.

// offersRefresh reports whether this session joins a running Detached Shell
// whose plan may offer to replace it.
func offersRefresh(plan *sessionplan.SessionPlan, op runplan.Op) bool {
	return plan.Detached && plan.RefreshOnJoin && op.Action == runplan.ActionConnect
}

// observeRunning is what Image Freshness is told about the running Shell: the
// digest it was created from, and what a replacement would end. A process
// table the daemon will not give is "not quiescent", so an unanswered window
// never replaces a Shell nobody could look into.
func observeRunning(ctx context.Context, cli client.APIClient, plan *sessionplan.SessionPlan, inspect container.InspectResponse, op runplan.Op) imagefreshness.Running {
	kind := kindOf(plan)
	running := imagefreshness.Running{ContainerDigest: createdImageDigest(plan, inspect, op), ReplacementOrca: plan.OrcaVersion}
	if kind == orcaShell {
		// A join keeps the running Orca Shell's Orca and workspace, a create
		// runs the plan's. The Herdr Core Shell plans the running one's
		// workspace, so a replacement has no workspace to name.
		running.ReplacementWorkspace = sessionplan.EnvValue(plan.Env, sessionplan.HostWorkspaceEnv)
		if inspect.Config != nil {
			running.Orca = sessionplan.EnvValue(inspect.Config.Env, sessionplan.OrcaVersionEnv)
			running.Workspace = sessionplan.EnvValue(inspect.Config.Env, sessionplan.HostWorkspaceEnv)
		}
	}
	if inspect.Config != nil && inspect.Config.Image == plan.Image.Ref {
		// Created from the base, not a `:local` overlay: its image ID is
		// comparable with the store's.
		running.ContainerImageID = inspect.Image
	}
	top, err := cli.ContainerTop(ctx, plan.ContainerName, client.ContainerTopOptions{})
	if err != nil {
		return running
	}
	running.Casualties, running.Quiescent = detachedCasualties(kind, top.Titles, top.Processes)
	return running
}

// kindOf is the Detached Shell a refresh plan describes: the Orca Shell's
// plan names its Orca version, the Herdr Core Shell's does not.
func kindOf(plan *sessionplan.SessionPlan) detachedKind {
	if plan.OrcaVersion != "" {
		return orcaShell
	}
	return herdrCoreShell
}

// detachedKind is the Detached Shell a process table is judged as: each kind
// has its own baseline, and one kind's processes are never another's.
type detachedKind int

const (
	herdrCoreShell detachedKind = iota
	orcaShell
)

// shellBaseline is one Detached Shell kind's rules for what an idle Shell
// carries besides its shells.
type shellBaseline struct {
	// names are the baseline processes by the kind's key.
	names map[string]bool
	// key names a process for names: baselineKey refined where the kind's
	// own processes need more than the binary.
	key func(fields []string) string
	// daemon is a binary baseline unless a terminal shell runs it.
	daemon string
}

// detachedBaseline is each kind's baseline. Every kind carries tini, the
// entrypoint, the proximo hosts watcher, whose `sleep` is baseline by its
// parent instead (see judge), and the stamp the watcher's log lines go through.
//
// The Herdr Core Shell adds herdr-core's serve, hold and connect, and the
// Herdr TUI server (`herdr`), which runs daemonised: a `herdr` a terminal
// shell runs is a client someone has open. The Orca Shell adds 80-orca.sh and
// the Orca server's node processes, keyed by orcaShellKey; the terminals its
// daemon opens are shells.
//
// Unlike reloadBaseline this one steers a decision: the countdown's default
// answer. A person still answers, and the list is printed above the question,
// so a stale entry costs a default, never a container nobody chose to end.
var detachedBaseline = map[detachedKind]shellBaseline{
	herdrCoreShell: {
		names:  withDetachedCommon("herdr-core serve", "herdr-core hold", "herdr-core connect"),
		key:    herdrCoreKey,
		daemon: "herdr",
	},
	orcaShell: {
		names: withDetachedCommon("80-orca.sh", "orcad/out/cli/index.js serve", "orcad/orcad-server.js", "orcad/daemon-entry.js"),
		key:   orcaShellKey,
	},
}

// withDetachedCommon is a kind's own baseline plus what every Detached Shell
// carries.
func withDetachedCommon(own ...string) map[string]bool {
	names := map[string]bool{"tini": true, "entrypoint": true, "proximo-hosts": true, "proximo-hosts-stamp": true}
	for _, n := range own {
		names[n] = true
	}
	return names
}

// herdrCoreKey names herdr-core by its subcommand: "herdr-core serve".
func herdrCoreKey(fields []string) string {
	key := baselineKey(fields)
	if key == "herdr-core" && len(fields) > 1 {
		return key + " " + fields[1]
	}
	return key
}

// detachedCasualties reduces a ContainerTop result to the processes a
// replacement would end, and reports whether there are none (quiescent).
// Pure, so the baseline is testable without a daemon.
//
// A shell is baseline when every child is: an empty terminal, the entrypoint
// shell holding the watcher, the `sh -c` connection hc opens around
// herdr-core. Shells are never listed themselves, since what makes one a
// casualty is a child that is listed. A table without the PID, PPID and
// command columns yields no list and not quiescent.
func detachedCasualties(kind detachedKind, titles []string, processes [][]string) ([]string, bool) {
	tree, ok := readProcessTree(kind, titles, processes)
	if !ok {
		return nil, false
	}
	var cmds []string
	for _, pid := range tree.order {
		if !tree.baseline(pid) && !tree.isShell(pid) {
			cmds = append(cmds, strings.Join(tree.procs[pid].fields, " "))
		}
	}
	out := tallyCasualties(cmds)
	return out, len(out) == 0
}

// processTree is a ContainerTop table by PID, with each process's children,
// the kind it is judged as and the memoised verdicts.
type processTree struct {
	kind     detachedKind
	procs    map[string]topProcess
	children map[string][]string
	order    []string
	memo     map[string]bool
}

type topProcess struct {
	ppid   string
	fields []string
}

// readProcessTree indexes a ContainerTop table by PID; false when it lacks
// the PID, PPID or command column.
func readProcessTree(kind detachedKind, titles []string, processes [][]string) (processTree, bool) {
	col, pidCol, ppidCol := commandColumn(titles), titleColumn(titles, "PID"), titleColumn(titles, "PPID")
	if col < 0 || pidCol < 0 || ppidCol < 0 {
		return processTree{}, false
	}
	t := processTree{kind: kind, procs: map[string]topProcess{}, children: map[string][]string{}, memo: map[string]bool{}}
	width := max(col, pidCol, ppidCol)
	for _, p := range processes {
		if width >= len(p) {
			continue
		}
		pid, fields := strings.TrimSpace(p[pidCol]), strings.Fields(p[col])
		if pid == "" || len(fields) == 0 {
			continue
		}
		ppid := strings.TrimSpace(p[ppidCol])
		t.procs[pid] = topProcess{ppid: ppid, fields: fields}
		t.children[ppid] = append(t.children[ppid], pid)
		t.order = append(t.order, pid)
	}
	return t, true
}

// isShell: baselineKey names a script by the script and `sh -c` by the shell,
// so only a shell running as itself keys to an interpreter.
func (t processTree) isShell(pid string) bool {
	return scriptInterpreters[baselineKey(t.procs[pid].fields)]
}

func (t processTree) baseline(pid string) bool {
	if v, ok := t.memo[pid]; ok {
		return v
	}
	t.memo[pid] = false // a cycle in a corrupt table is not baseline
	v := t.judge(pid)
	t.memo[pid] = v
	return v
}

// judge is one process's baseline verdict, see detachedBaseline.
func (t processTree) judge(pid string) bool {
	p, rules := t.procs[pid], detachedBaseline[t.kind]
	parent, hasParent := t.procs[p.ppid]
	switch key := baselineKey(p.fields); {
	case t.isShell(pid):
		return !slices.ContainsFunc(t.children[pid], func(c string) bool { return !t.baseline(c) })
	case key == "sleep":
		return hasParent && baselineKey(parent.fields) == "proximo-hosts"
	case rules.daemon != "" && key == rules.daemon:
		return !hasParent || !t.isShell(p.ppid)
	default:
		return rules.names[rules.key(p.fields)]
	}
}

// orcaShellKey names a node process by the Orca server script it runs,
// relative to the server's orcad directory, plus the subcommand when one
// follows the script: "orcad/out/cli/index.js serve". Empty for a node
// running anything else, so a bare node is never baseline for being node;
// any other process keys as baselineKey does.
func orcaShellKey(fields []string) string {
	if key := baselineKey(fields); key != "node" {
		return key
	}
	i := slices.IndexFunc(fields[1:], func(f string) bool { return !strings.HasPrefix(f, "-") }) + 1
	if i == 0 {
		return ""
	}
	_, script, ok := strings.Cut(fields[i], "/orcad/")
	if !ok {
		return ""
	}
	key := "orcad/" + script
	if i+1 < len(fields) && !strings.HasPrefix(fields[i+1], "-") {
		key += " " + fields[i+1]
	}
	return key
}

// titleColumn locates a ContainerTop column by its title, ignoring case and
// padding as commandColumn does.
func titleColumn(titles []string, want string) int {
	for i, t := range titles {
		if strings.EqualFold(strings.TrimSpace(t), want) {
			return i
		}
	}
	return -1
}
