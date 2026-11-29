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

// Detached Shell Refresh: the offer a join of a running Herdr Core Shell makes
// when its image is behind. → CONTEXT.md, Detached Shell Refresh.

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
	running := imagefreshness.Running{ContainerDigest: createdImageDigest(plan, inspect, op)}
	if inspect.Config != nil && inspect.Config.Image == plan.Image.Ref {
		// Created from the base, not a `:local` overlay: its image ID is
		// comparable with the store's.
		running.ContainerImageID = inspect.Image
	}
	top, err := cli.ContainerTop(ctx, plan.ContainerName, client.ContainerTopOptions{})
	if err != nil {
		return running
	}
	running.Casualties, running.Quiescent = detachedCasualties(top.Titles, top.Processes)
	return running
}

// detachedBaseline is what an idle Herdr Core Shell carries besides its
// shells: tini, the entrypoint, herdr-core's serve, hold and connect, and the
// proximo hosts watcher. The watcher's `sleep` and the Herdr TUI server
// (`herdr`) are baseline by their parent instead, see detachedCasualties.
//
// Unlike reloadBaseline this one steers a decision: the countdown's default
// answer. A person still answers, and the list is printed above the question,
// so a stale entry costs a default, never a container nobody chose to end.
var detachedBaseline = map[string]bool{
	"tini":               true,
	"entrypoint":         true,
	"herdr-core serve":   true,
	"herdr-core hold":    true,
	"herdr-core connect": true,
	"proximo-hosts":      true,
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
func detachedCasualties(titles []string, processes [][]string) ([]string, bool) {
	tree, ok := readProcessTree(titles, processes)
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

// processTree is a ContainerTop table by PID, with each process's children
// and the memoised baseline verdicts.
type processTree struct {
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
func readProcessTree(titles []string, processes [][]string) (processTree, bool) {
	col, pidCol, ppidCol := commandColumn(titles), titleColumn(titles, "PID"), titleColumn(titles, "PPID")
	if col < 0 || pidCol < 0 || ppidCol < 0 {
		return processTree{}, false
	}
	t := processTree{procs: map[string]topProcess{}, children: map[string][]string{}, memo: map[string]bool{}}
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
	p := t.procs[pid]
	parent, hasParent := t.procs[p.ppid]
	switch key := baselineKey(p.fields); {
	case t.isShell(pid):
		return !slices.ContainsFunc(t.children[pid], func(c string) bool { return !t.baseline(c) })
	case key == "sleep":
		return hasParent && baselineKey(parent.fields) == "proximo-hosts"
	case key == "herdr":
		// The TUI server runs daemonised; a `herdr` a terminal shell runs is a
		// client someone has open.
		return !hasParent || !t.isShell(p.ppid)
	case key == "herdr-core" && len(p.fields) > 1:
		return detachedBaseline[key+" "+p.fields[1]]
	default:
		return detachedBaseline[key]
	}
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
