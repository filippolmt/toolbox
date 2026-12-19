package container

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// herdrCoreTop is a ContainerTop table shaped like a real Herdr Core Shell
// (`ps -ef`): tini, the entrypoint shell holding the proximo watcher, its
// sleep and the stamp its log lines go through, herdr-core's serve, hold and
// connect with hc's `sh -c` around the last, the Herdr TUI server with a
// shell of its own, and terminal shells under hold. agents adds a terminal
// running an agent with a language server under it, and a `herdr` client a
// terminal opened.
func herdrCoreTop(agents bool) ([]string, [][]string) {
	titles := []string{"UID", "PID", "PPID", "C", "STIME", "TTY", "TIME", "CMD"}
	row := func(pid, ppid, cmd string) []string {
		return []string{"501", pid, ppid, "0", "01:38", "?", "00:00:00", cmd}
	}
	procs := [][]string{
		row("524", "500", "/usr/bin/tini -g -- /usr/local/bin/entrypoint /bin/zsh"),
		row("538", "524", "/bin/zsh"),
		row("942", "524", "/home/toolbox/.local/bin/herdr-core serve"),
		row("1472", "942", "/home/toolbox/.local/bin/herdr-core hold --socket /home/toolbox/.local/state/herdr-core/default/default.holder.sock"),
		row("2093", "538", "/bin/sh /usr/local/bin/proximo-hosts --watch"),
		row("92040", "2093", "sleep 2"),
		row("2094", "538", "/bin/bash /usr/local/bin/proximo-hosts-stamp"),
		row("3230", "1472", "/bin/zsh"),
		row("3234", "1472", "/bin/zsh"),
		row("4249", "500", "sh -c sh -c 'p=$(command -v herdr-core) || p=$HOME/.local/bin/herdr-core; exec \"$p\" connect'"),
		row("4255", "4249", "/home/toolbox/.local/bin/herdr-core connect"),
		row("5000", "524", "/usr/local/bin/herdr server"),
		row("5001", "5000", "/bin/zsh"),
	}
	if agents {
		procs = append(procs,
			row("4394", "1472", "/bin/zsh"),
			row("5176", "4394", "/usr/local/lib/node_modules/@anthropic-ai/claude-code/bin/claude.exe"),
			row("61221", "5176", "gopls"),
			row("6000", "1472", "/bin/zsh"),
			row("6001", "6000", "herdr"),
		)
	}
	return titles, procs
}

func TestDetachedCasualtiesListsWhatAReplacementWouldEnd(t *testing.T) {
	titles, procs := herdrCoreTop(true)
	got, quiescent := detachedCasualties(herdrCoreShell, titles, procs)
	want := []string{"/usr/local/lib/node_modules/@anthropic-ai/claude-code/bin/claude.exe", "gopls", "herdr"}
	if !slices.Equal(got, want) {
		t.Errorf("casualties = %q, want %q", got, want)
	}
	if quiescent {
		t.Error("a Shell running an agent is reported quiescent")
	}
}

func TestDetachedCasualtiesOfAnIdleShellAreNone(t *testing.T) {
	titles, procs := herdrCoreTop(false)
	got, quiescent := detachedCasualties(herdrCoreShell, titles, procs)
	if len(got) != 0 || !quiescent {
		t.Errorf("idle Shell: casualties %q, quiescent %v; want none and quiescent", got, quiescent)
	}
}

func TestDetachedCasualtiesCountsTheSleepOnlyUnderTheWatcher(t *testing.T) {
	titles, procs := herdrCoreTop(false)
	procs = append(procs, []string{"501", "7000", "3230", "0", "01:38", "?", "00:00:00", "sleep 600"})
	got, quiescent := detachedCasualties(herdrCoreShell, titles, procs)
	if !slices.Equal(got, []string{"sleep 600"}) || quiescent {
		t.Errorf("a terminal's sleep: casualties %q, quiescent %v; want it listed and not quiescent", got, quiescent)
	}
}

// herdr-core's baseline is its serve, hold and connect; anything else it runs
// is listed.
func TestDetachedCasualtiesKnowsHerdrCoresOwnProcessesOnly(t *testing.T) {
	titles, procs := herdrCoreTop(false)
	procs = append(procs, []string{"501", "7000", "942", "0", "01:38", "?", "00:00:00", "/home/toolbox/.local/bin/herdr-core run make test"})
	got, quiescent := detachedCasualties(herdrCoreShell, titles, procs)
	if !slices.Equal(got, []string{"/home/toolbox/.local/bin/herdr-core run make test"}) || quiescent {
		t.Errorf("casualties %q, quiescent %v; want the run listed and not quiescent", got, quiescent)
	}
}

func TestDetachedCasualtiesWithoutTheColumnsIsNotQuiescent(t *testing.T) {
	_, procs := herdrCoreTop(false)
	if _, quiescent := detachedCasualties(herdrCoreShell, []string{"PID", "CMD"}, procs); quiescent {
		t.Error("a table without PPID is reported quiescent")
	}
}

// orcaTop reads a recorded Orca Shell `docker top` table from testdata:
// the idle server, an empty terminal the desktop app opened, and that
// terminal running an agent (#1619). The command is the rest of the line
// after PID, PPID and USER, kept as recorded.
func orcaTop(t *testing.T, name string) ([]string, [][]string) {
	t.Helper()
	data, err := os.ReadFile("testdata/orca-top-" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	var procs [][]string
	for _, line := range lines[1:] {
		row := make([]string, 0, 4)
		for range 3 {
			var field string
			field, line, _ = strings.Cut(strings.TrimLeft(line, " "), " ")
			row = append(row, field)
		}
		procs = append(procs, append(row, strings.TrimLeft(line, " ")))
	}
	return strings.Fields(lines[0]), procs
}

func TestDetachedCasualtiesOfAnIdleOrcaShellAreNone(t *testing.T) {
	for _, name := range []string{"idle", "empty-terminal"} {
		t.Run(name, func(t *testing.T) {
			titles, procs := orcaTop(t, name)
			got, quiescent := detachedCasualties(orcaShell, titles, procs)
			if len(got) != 0 || !quiescent {
				t.Errorf("casualties %q, quiescent %v; want none and quiescent", got, quiescent)
			}
		})
	}
}

// An agent in an Orca terminal is what a replacement would end: it and its
// MCP children are listed, the terminal and the server are not.
func TestDetachedCasualtiesOfABusyOrcaShellListTheAgent(t *testing.T) {
	titles, procs := orcaTop(t, "busy")
	got, quiescent := detachedCasualties(orcaShell, titles, procs)
	want := []string{
		"/usr/local/bin/node -e const fs = require('fs'); const parentPid = Number(process.argv[1]); const timeoutMs = Number(pr…",
		"/usr/local/lib/node_modules/@anthropic-ai/claude-code/bin/claude.exe",
		"/usr/local/lib/node_modules/@colbymchenry/codegraph/node_modules/@colbymchenry/codegraph-linux-arm64/node --liftoff-onl…",
		"node /usr/local/lib/node_modules/@colbymchenry/codegraph/npm-shim.js serve --mcp",
	}
	if !slices.Equal(got, want) || quiescent {
		t.Errorf("casualties %q, quiescent %v; want %q and not quiescent", got, quiescent, want)
	}
}

// One kind's baseline never vouches for the other's processes: an idle Herdr
// Core Shell judged as Orca lists herdr-core and the Herdr TUI server, and an
// idle Orca Shell judged as herdr-core lists the Orca server.
func TestDetachedCasualtiesJudgeEachKindByItsOwnBaseline(t *testing.T) {
	titles, procs := herdrCoreTop(false)
	got, quiescent := detachedCasualties(orcaShell, titles, procs)
	want := []string{
		"/home/toolbox/.local/bin/herdr-core connect",
		"/home/toolbox/.local/bin/herdr-core hold --socket /home/toolbox/.local/state/herdr-core/default/default.holder.sock",
		"/home/toolbox/.local/bin/herdr-core serve",
		"/usr/local/bin/herdr server",
	}
	if !slices.Equal(got, want) || quiescent {
		t.Errorf("herdr-core as Orca: casualties %q, quiescent %v; want %q", got, quiescent, want)
	}

	titles, procs = orcaTop(t, "idle")
	got, quiescent = detachedCasualties(herdrCoreShell, titles, procs)
	want = []string{
		"/home/toolbox/.orca-data/server/v1.4.306/runtimes/node-8f9c2a55879e9705cb285b6cdd649d95df642c6720f052cb30f300d2677… (×3)",
		"bash /usr/local/lib/toolbox/init.d/80-orca.sh --foreground",
	}
	if !slices.Equal(got, want) || quiescent {
		t.Errorf("Orca as herdr-core: casualties %q, quiescent %v; want %q", got, quiescent, want)
	}
}

// Node is the Orca server's interpreter, not a baseline of its own: a node
// running anything but the server's scripts is listed, even under 80-orca.sh.
func TestDetachedCasualtiesKnowsTheOrcaServersScriptsOnly(t *testing.T) {
	titles, procs := orcaTop(t, "idle")
	procs = append(procs, []string{"7000", "18998", "501", "node /home/toolbox/app/server.js serve"})
	got, quiescent := detachedCasualties(orcaShell, titles, procs)
	if !slices.Equal(got, []string{"node /home/toolbox/app/server.js serve"}) || quiescent {
		t.Errorf("casualties %q, quiescent %v; want the bare node listed and not quiescent", got, quiescent)
	}
}
