package container

import (
	"slices"
	"testing"
)

// herdrCoreTop is a ContainerTop table shaped like a real Herdr Core Shell
// (`ps -ef`): tini, the entrypoint shell holding the proximo watcher and its
// sleep, herdr-core's serve, hold and connect with hc's `sh -c` around the
// last, the Herdr TUI server with a shell of its own, and terminal shells
// under hold. agents adds a terminal running an agent with a language server
// under it, and a `herdr` client a terminal opened.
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
	got, quiescent := detachedCasualties(titles, procs)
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
	got, quiescent := detachedCasualties(titles, procs)
	if len(got) != 0 || !quiescent {
		t.Errorf("idle Shell: casualties %q, quiescent %v; want none and quiescent", got, quiescent)
	}
}

func TestDetachedCasualtiesCountsTheSleepOnlyUnderTheWatcher(t *testing.T) {
	titles, procs := herdrCoreTop(false)
	procs = append(procs, []string{"501", "7000", "3230", "0", "01:38", "?", "00:00:00", "sleep 600"})
	got, quiescent := detachedCasualties(titles, procs)
	if !slices.Equal(got, []string{"sleep 600"}) || quiescent {
		t.Errorf("a terminal's sleep: casualties %q, quiescent %v; want it listed and not quiescent", got, quiescent)
	}
}

// herdr-core's baseline is its serve, hold and connect; anything else it runs
// is listed.
func TestDetachedCasualtiesKnowsHerdrCoresOwnProcessesOnly(t *testing.T) {
	titles, procs := herdrCoreTop(false)
	procs = append(procs, []string{"501", "7000", "942", "0", "01:38", "?", "00:00:00", "/home/toolbox/.local/bin/herdr-core run make test"})
	got, quiescent := detachedCasualties(titles, procs)
	if !slices.Equal(got, []string{"/home/toolbox/.local/bin/herdr-core run make test"}) || quiescent {
		t.Errorf("casualties %q, quiescent %v; want the run listed and not quiescent", got, quiescent)
	}
}

func TestDetachedCasualtiesWithoutTheColumnsIsNotQuiescent(t *testing.T) {
	_, procs := herdrCoreTop(false)
	if _, quiescent := detachedCasualties([]string{"PID", "CMD"}, procs); quiescent {
		t.Error("a table without PPID is reported quiescent")
	}
}
