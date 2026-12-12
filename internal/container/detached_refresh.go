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
	running := imagefreshness.Running{ContainerDigest: createdImageDigest(plan, inspect, op), Change: orcaVersionChange(plan, inspect)}
	if inspect.Config != nil && inspect.Config.Image == plan.Image.Ref {
		// Created from the base, not a `:local` overlay: its image ID is
		// comparable with the store's.
		running.ContainerImageID = inspect.Image
	}
	top, err := cli.ContainerTop(ctx, plan.ContainerName, client.ContainerTopOptions{})
	if err != nil {
		return running
	}
	running.Casualties, running.Quiescent = detachedCasualties(kindOf(plan), top.Titles, top.Processes)
	return running
}

// orcaVersionChange names the Orca version a replacement would run when it is
// not the running Orca Shell's: a join keeps the running one, a create runs
// the one the command resolved. Empty for any other Shell.
func orcaVersionChange(plan *sessionplan.SessionPlan, inspect container.InspectResponse) string {
	want := sessionplan.EnvValue(plan.Env, sessionplan.OrcaVersionEnv)
	if want == "" || inspect.Config == nil {
		return ""
	}
	if running := sessionplan.EnvValue(inspect.Config.Env, sessionplan.OrcaVersionEnv); running != want {
		return "The replacement runs Orca " + want + " in place of " + running + "."
	}
	return ""
}

// kindOf is the Detached Shell a refresh plan describes: the Orca Shell is the
// one carrying the Orca env gate, the Herdr Core Shell every other.
func kindOf(plan *sessionplan.SessionPlan) detachedKind {
	if sessionplan.EnvValue(plan.Env, sessionplan.OrcaVersionEnv) != "" {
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

// detachedBaseline is what an idle Detached Shell carries besides its shells,
// by kind. Both carry tini, the entrypoint and the proximo hosts watcher, whose
// `sleep` is baseline by its parent instead, see detachedCasualties.
//
// The Herdr Core Shell adds herdr-core's serve, hold and connect; the Herdr
// TUI server (`herdr`) is baseline by its parent too. The Orca Shell adds
// 80-orca.sh and the Orca server's node processes, keyed by orcadKey; the
// terminals its daemon opens are shells.
//
// Unlike reloadBaseline this one steers a decision: the countdown's default
// answer. A person still answers, and the list is printed above the question,
// so a stale entry costs a default, never a container nobody chose to end.
var detachedBaseline = map[detachedKind]map[string]bool{
	herdrCoreShell: {
		"tini":               true,
		"entrypoint":         true,
		"herdr-core serve":   true,
		"herdr-core hold":    true,
		"herdr-core connect": true,
		"proximo-hosts":      true,
	},
	orcaShell: {
		"tini":                         true,
		"entrypoint":                   true,
		"proximo-hosts":                true,
		"80-orca.sh":                   true,
		"orcad/out/cli/index.js serve": true,
		"orcad/orcad-server.js":        true,
		"orcad/daemon-entry.js":        true,
	},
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
	p, base := t.procs[pid], detachedBaseline[t.kind]
	parent, hasParent := t.procs[p.ppid]
	switch key := baselineKey(p.fields); {
	case t.isShell(pid):
		return !slices.ContainsFunc(t.children[pid], func(c string) bool { return !t.baseline(c) })
	case key == "sleep":
		return hasParent && baselineKey(parent.fields) == "proximo-hosts"
	case key == "herdr" && t.kind == herdrCoreShell:
		// The TUI server runs daemonised; a `herdr` a terminal shell runs is a
		// client someone has open.
		return !hasParent || !t.isShell(p.ppid)
	case key == "herdr-core" && len(p.fields) > 1:
		return base[key+" "+p.fields[1]]
	case key == "node":
		return base[orcadKey(p.fields)]
	default:
		return base[key]
	}
}

// orcadKey names a node process by the Orca server script it runs, relative
// to the server's orcad directory, plus the subcommand when one follows the
// script: "orcad/out/cli/index.js serve". Empty for a node running anything
// else, so a bare node is never baseline for being node.
func orcadKey(fields []string) string {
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
