package container

import (
	"context"
	"sort"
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
	top, err := cli.ContainerTop(ctx, plan.ContainerName, client.ContainerTopOptions{})
	if err != nil {
		return running
	}
	running.Casualties, running.Quiescent = detachedCasualties(top.Titles, top.Processes)
	return running
}

// detachedBaseline is what an idle Herdr Core Shell carries besides its
// shells: tini, the entrypoint, herdr-core's serve, hold and connect, the
// proximo hosts watcher and the `docker events` child it reconnects. The
// watcher's `sleep` and the Herdr TUI server (`herdr`) are baseline by their
// parent instead, see baselineProcess.
//
// Unlike reloadBaseline this one steers a decision: the countdown's default
// answer. A person still answers, and the list is printed above the question,
// so a stale entry costs a default, never a container nobody chose to end.
var detachedBaseline = map[string]bool{
	"tini":          true,
	"entrypoint":    true,
	"herdr-core":    true,
	"proximo-hosts": true,
	"docker events": true,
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
	col, pidCol, ppidCol := commandColumn(titles), titleColumn(titles, "PID"), titleColumn(titles, "PPID")
	if col < 0 || pidCol < 0 || ppidCol < 0 {
		return nil, false
	}
	type proc struct {
		ppid   string
		fields []string
	}
	procs := map[string]proc{}
	children := map[string][]string{}
	var order []string
	for _, p := range processes {
		if col >= len(p) || pidCol >= len(p) || ppidCol >= len(p) {
			continue
		}
		pid := strings.TrimSpace(p[pidCol])
		fields := strings.Fields(p[col])
		if pid == "" || len(fields) == 0 {
			continue
		}
		ppid := strings.TrimSpace(p[ppidCol])
		procs[pid] = proc{ppid: ppid, fields: fields}
		children[ppid] = append(children[ppid], pid)
		order = append(order, pid)
	}

	// baselineKey names a script by the script and `sh -c` by the shell, so
	// only a shell running as itself keys to an interpreter.
	isShell := func(pid string) bool { return scriptInterpreters[baselineKey(procs[pid].fields)] }
	memo := map[string]bool{}
	var baseline func(pid string) bool
	baseline = func(pid string) bool {
		if v, ok := memo[pid]; ok {
			return v
		}
		memo[pid] = false // a cycle in a corrupt table is not baseline
		p := procs[pid]
		parent, hasParent := procs[p.ppid]
		key := baselineKey(p.fields)
		var v bool
		switch {
		case isShell(pid):
			v = true
			for _, c := range children[pid] {
				if !baseline(c) {
					v = false
				}
			}
		case key == "sleep":
			v = hasParent && baselineKey(parent.fields) == "proximo-hosts"
		case key == "herdr":
			// The TUI server runs daemonised; a `herdr` a terminal shell runs is
			// a client someone has open.
			v = !hasParent || !isShell(p.ppid)
		default:
			v = detachedBaseline[key]
		}
		memo[pid] = v
		return v
	}

	counts := map[string]int{}
	var out []string
	for _, pid := range order {
		if baseline(pid) || isShell(pid) {
			continue
		}
		line := cutTo(strings.Join(procs[pid].fields, " "), casualtyLineMax)
		if counts[line] == 0 {
			out = append(out, line)
		}
		counts[line]++
	}
	sort.Strings(out)
	return countCasualties(out, counts), len(out) == 0
}

// titleColumn locates a ContainerTop column by its exact title.
func titleColumn(titles []string, want string) int {
	for i, t := range titles {
		if strings.EqualFold(strings.TrimSpace(t), want) {
			return i
		}
	}
	return -1
}
