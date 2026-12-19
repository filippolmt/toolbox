package build

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	proximoBlockEnd = "unset _proximo_ca\n"
	proximoLogHost  = "tb-log-host"
)

// proximoLogLine is the prefix every line of proximo-hosts.log must carry:
// an ISO-8601 UTC timestamp, then the container hostname.
var proximoLogLine = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z ` + proximoLogHost + ` `)

// extractProximoBlock lifts the entrypoint's proximo projection block so the
// tests run what ships rather than a needle match on it.
func extractProximoBlock(t *testing.T) string {
	t.Helper()
	body := readAsset(t, "entrypoint.sh")
	_, rest, found := strings.Cut(body, proximoBlockStart)
	if !found {
		t.Fatalf("entrypoint.sh: cannot find the proximo block (%q)", proximoBlockStart)
	}
	end := strings.Index(rest, proximoBlockEnd)
	if end < 0 {
		t.Fatalf("entrypoint.sh: proximo block has no %q", proximoBlockEnd)
	}
	return proximoBlockStart + rest[:end] + proximoBlockEnd
}

type proximoLogHarness struct {
	dir, bin, log string
}

// newProximoLogHarness stubs the commands the block runs. The stub
// proximo-hosts writes to stdout and stderr in both modes, as the real one and
// its child commands do; the watcher ends on a known line the test waits for.
func newProximoLogHarness(t *testing.T) *proximoLogHarness {
	t.Helper()
	dir := t.TempDir()
	h := &proximoLogHarness{dir: dir, bin: filepath.Join(dir, "bin"), log: filepath.Join(dir, ".toolbox-state", "proximo-hosts.log")}
	if err := os.Mkdir(h.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	stamp, err := fs.ReadFile(Assets, AssetDir+"/bin/proximo-hosts-stamp")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.bin, "proximo-hosts-stamp"), stamp, 0o755); err != nil {
		t.Fatal(err)
	}
	h.writeStub(t, "docker", "exit 0")
	h.writeStub(t, "proximo-hosts", `if [ "${1:-}" = --watch ]; then
  echo "mktemp: failed to create file via template '/etc/hosts.XXXXXX': Read-only file system" >&2
  echo "watch done"
  exit 0
fi
echo "pinned 1 host(s) -> 192.0.2.1"
echo "docker inspect failed" >&2
exit "${PX_SYNC_EXIT:-0}"`)
	return h
}

func (h *proximoLogHarness) writeStub(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.bin, name), []byte("#!/bin/sh\n"+content+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// run executes the block under the entrypoint's shell options and waits for
// the background watcher's last line to reach the log.
func (h *proximoLogHarness) run(t *testing.T, extraEnv ...string) []string {
	t.Helper()
	return h.runScript(t, extractProximoBlock(t), extraEnv...)
}

// command builds the entrypoint stand-in: the block under the entrypoint's
// shell options, with the harness's home, hostname and stubs.
func (h *proximoLogHarness) command(block string, extraEnv ...string) *exec.Cmd {
	cmd := exec.Command("bash", "-c", "set -euo pipefail\n_proximo_ca=/nonexistent\n"+block)
	cmd.Env = append(os.Environ(), append([]string{
		"HOME=" + h.dir,
		"HOSTNAME=" + proximoLogHost,
		"TOOLBOX_PROXIMO_ENABLED=1",
		"PATH=" + h.bin + ":" + os.Getenv("PATH"),
	}, extraEnv...)...)
	return cmd
}

// runScript is run for a block the test has adapted.
func (h *proximoLogHarness) runScript(t *testing.T, block string, extraEnv ...string) []string {
	t.Helper()
	cmd := h.command(block, extraEnv...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("proximo block: %v\n%s", err, out)
	}
	return h.awaitWatchDone(t)
}

// awaitWatchDone waits for the stub watcher's last line to reach the log and
// returns the log.
func (h *proximoLogHarness) awaitWatchDone(t *testing.T) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		lines := readLines(t, h.log)
		if len(lines) > 0 && strings.HasSuffix(lines[len(lines)-1], "watch done") {
			return lines
		}
		if time.Now().After(deadline) {
			t.Fatalf("watcher output never reached the log:\n%s", strings.Join(lines, "\n"))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestProximoHostsLogStampsEveryLine: the initial sync, the watcher, their
// child commands' stderr and the entrypoint's own failure line all carry the
// timestamp and hostname, with the original text after them.
func TestProximoHostsLogStampsEveryLine(t *testing.T) {
	h := newProximoLogHarness(t)
	// What the commands around the stamp write to their own stderr cannot be
	// stamped, so it must not reach the log.
	h.writeStub(t, "timeout", `echo "timeout: unstamped noise" >&2; shift; exec "$@"`)
	lines := h.run(t, "PX_SYNC_EXIT=1")
	want := []string{
		"pinned 1 host(s) -> 192.0.2.1",
		"docker inspect failed",
		"proximo-hosts: initial sync failed or timed out",
		"Read-only file system",
		"watch done",
	}
	text := strings.Join(lines, "\n")
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("log is missing %q:\n%s", w, text)
		}
	}
	for _, l := range lines {
		if !proximoLogLine.MatchString(l) {
			t.Errorf("log line lacks the timestamp and hostname prefix: %q", l)
		}
	}
}

// TestProximoHostsLogReportsAFailedOrTimedOutSync: the stamp's pipe must not
// hide the initial sync's exit status, so the failure line still follows a
// non-zero exit or a timeout (124 from timeout) and only those.
func TestProximoHostsLogReportsAFailedOrTimedOutSync(t *testing.T) {
	const failure = "proximo-hosts: initial sync failed or timed out"
	// runPastOptions stands in for a timeout that does not fire: it drops the
	// duration and runs the command.
	const runPastOptions = `shift; exec "$@"`
	for _, tc := range []struct {
		name    string
		timeout string
		env     []string
		want    bool
	}{
		{name: "success", timeout: runPastOptions, want: false},
		{name: "non-zero exit", timeout: runPastOptions, env: []string{"PX_SYNC_EXIT=3"}, want: true},
		{name: "timed out", timeout: `exit 124`, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newProximoLogHarness(t)
			h.writeStub(t, "timeout", tc.timeout)
			got := strings.Contains(strings.Join(h.run(t, tc.env...), "\n"), failure)
			if got != tc.want {
				t.Fatalf("failure line present = %v, want %v", got, tc.want)
			}
		})
	}
}

// proximoLogKeepAssign reads the trim bound off the block, so the test
// follows the shipped value.
var proximoLogKeepAssign = regexp.MustCompile(`(?m)^\s*_px_keep=(\d+)$`)

// proximoLogNewLines bounds this container's own output in the harness: the
// stub writes five lines; the slack keeps the check off their exact count.
const proximoLogNewLines = 10

// TestProximoHostsLogTrimsInPlaceAtStart: a log longer than the bound is cut
// to its last lines before this container appends, and a writer that already
// holds the file open in append mode, as another container's watcher does,
// keeps landing in the trimmed file.
func TestProximoHostsLogTrimsInPlaceAtStart(t *testing.T) {
	m := proximoLogKeepAssign.FindStringSubmatch(extractProximoBlock(t))
	if m == nil {
		t.Fatalf("entrypoint: no %q in the proximo block", proximoLogKeepAssign)
	}
	proximoLogKeep, _ := strconv.Atoi(m[1])
	h := newProximoLogHarness(t)
	if err := os.MkdirAll(filepath.Dir(h.log), 0o755); err != nil {
		t.Fatal(err)
	}
	var old strings.Builder
	const surplus = 500
	for i := 1; i <= proximoLogKeep+surplus; i++ {
		old.WriteString("old line " + strconv.Itoa(i) + "\n")
	}
	if err := os.WriteFile(h.log, []byte(old.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	peer, err := os.OpenFile(h.log, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })

	lines := h.run(t)

	var kept []string
	for _, l := range lines {
		if strings.HasPrefix(l, "old line ") {
			kept = append(kept, l)
		}
	}
	first, last := "old line "+strconv.Itoa(surplus+1), "old line "+strconv.Itoa(proximoLogKeep+surplus)
	if len(kept) != proximoLogKeep || kept[0] != first || kept[len(kept)-1] != last {
		t.Fatalf("kept %d old lines, want %q..%q (the last %d)", len(kept), first, last, proximoLogKeep)
	}
	if len(lines) > proximoLogKeep+proximoLogNewLines {
		t.Fatalf("log holds %d lines after the trim, want at most %d plus this container's output", len(lines), proximoLogKeep)
	}
	if _, err := peer.WriteString("peer after trim\n"); err != nil {
		t.Fatal(err)
	}
	after := readLines(t, h.log)
	if got := after[len(after)-1]; got != "peer after trim" {
		t.Fatalf("a writer opened before the trim no longer lands in the log; last line %q", got)
	}
	if len(after) != len(lines)+1 {
		t.Fatalf("peer write left %d lines, want %d: it must append, not write at its old offset", len(after), len(lines)+1)
	}
}

// proximoFindStamp is a stub fragment that sets $stamp to the pid of the
// process reading the stub's stdout pipe, polling because the stamp may not
// be forked yet when the watcher starts.
const proximoFindStamp = `  out=$(readlink /proc/$$/fd/1)
  stamp=
  i=0
  while [ -z "$stamp" ] && [ $i -lt 200 ]; do
    for p in /proc/[0-9]*; do
      [ "$(readlink "$p/fd/0" 2>/dev/null)" = "$out" ] && stamp=${p#/proc/}
    done
    [ -n "$stamp" ] || { sleep 0.05; i=$((i+1)); }
  done`

// proximoAwait is a shell line that waits, up to 10s, for file to exist.
func proximoAwait(file string) string {
	return `i=0; until [ -e "` + file + `" ] || [ $i -ge 200 ]; do sleep 0.05; i=$((i+1)); done` + "\n"
}

// TestProximoHostsLogWatcherRunsWithoutAWrappingShell: the watcher and its
// stamp are children of the entrypoint itself, not of a `bash -c` around the
// pipeline, so the process table names them as the reload and Detached Shell
// Refresh baselines expect (see Proximo Route Projection in CONTEXT.md).
func TestProximoHostsLogWatcherRunsWithoutAWrappingShell(t *testing.T) {
	h := newProximoLogHarness(t)
	shape := filepath.Join(h.dir, "shape")
	// The watcher finds the stamp and records both parents.
	h.writeStub(t, "proximo-hosts", `if [ "${1:-}" = --watch ]; then
`+proximoFindStamp+`
  set -- $(cat /proc/$stamp/stat)
  echo "$PPID $4" >"$PX_SHAPE.tmp" && mv "$PX_SHAPE.tmp" "$PX_SHAPE"
  echo "watch done"
fi
exit 0`)
	// The entrypoint stand-in stays alive until the watcher has recorded its
	// parent, so that parent is not yet reparented; the deadline only bounds
	// a broken run.
	cmd := h.command(extractProximoBlock(t)+proximoAwait("$PX_SHAPE"), "PX_SHAPE="+shape)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("proximo block: %v\n%s", err, out)
	}
	got, err := os.ReadFile(shape)
	if err != nil {
		t.Fatalf("watcher never recorded its shape: %v", err)
	}
	entry := strconv.Itoa(cmd.Process.Pid)
	if want := entry + " " + entry; strings.TrimSpace(string(got)) != want {
		t.Fatalf("watcher and stamp parents = %q, want both the entrypoint (%s): a shell wraps the pipeline", strings.TrimSpace(string(got)), entry)
	}
}

// proximoSyncTimeout is the bounded initial sync's timeout invocation.
var proximoSyncTimeout = regexp.MustCompile(`timeout \S+ bash -c `)

// TestProximoHostsLogSyncStaysBoundedWhenAChildIgnoresTerm runs the real
// timeout, shortened, against a sync that ignores TERM and leaves a
// grandchild holding the stamp's pipe: the block still returns within the
// bound and logs the failure line.
func TestProximoHostsLogSyncStaysBoundedWhenAChildIgnoresTerm(t *testing.T) {
	h := newProximoLogHarness(t)
	h.writeStub(t, "proximo-hosts", `if [ "${1:-}" = --watch ]; then echo "watch done"; exit 0; fi
trap '' TERM
sleep 5 &
sleep 5`)
	block := extractProximoBlock(t)
	if !proximoSyncTimeout.MatchString(block) {
		t.Fatalf("entrypoint: no %q in the proximo block", proximoSyncTimeout)
	}
	block = proximoSyncTimeout.ReplaceAllString(block, "timeout 0.3s bash -c ")

	start := time.Now()
	lines := h.runScript(t, block)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("the bounded sync took %v with a child ignoring TERM", elapsed)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "proximo-hosts: initial sync failed or timed out") {
		t.Fatalf("no failure line after the sync was killed:\n%s", strings.Join(lines, "\n"))
	}
}

// TestProximoHostsLogWatcherOutlivesASignalledStamp: the watcher writes into
// the stamp's pipe, so a stamp that died would take the watcher with it on its
// next write (SIGPIPE) and stop the /etc/hosts projection. A TERM aimed at the
// stamp alone leaves both running, and the watcher's later lines still land.
func TestProximoHostsLogWatcherOutlivesASignalledStamp(t *testing.T) {
	h := newProximoLogHarness(t)
	pidFile, goFile, alive := filepath.Join(h.dir, "stamp-pid"), filepath.Join(h.dir, "go"), filepath.Join(h.dir, "alive")
	h.writeStub(t, "proximo-hosts", `if [ "${1:-}" = --watch ]; then
`+proximoFindStamp+`
  echo "$stamp" >"$PX_STAMP_PID.tmp" && mv "$PX_STAMP_PID.tmp" "$PX_STAMP_PID"
  `+proximoAwait("$PX_GO")+`
  echo "after the signal"
  : >"$PX_ALIVE"
  echo "watch done"
fi
exit 0`)
	cmd := h.command(extractProximoBlock(t), "PX_STAMP_PID="+pidFile, "PX_GO="+goFile, "PX_ALIVE="+alive)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("proximo block: %v\n%s", err, out)
	}
	b, ok := waitForFile(pidFile, 5*time.Second)
	if !ok {
		t.Fatal("the watcher never recorded the stamp's pid")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("bad stamp pid %q", b)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Fatalf("signal the stamp: %v", err)
	}
	proximoAwaitSignalSettled(t, pid, syscall.SIGTERM)
	if err := os.WriteFile(goFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, ok := waitForFile(alive, 5*time.Second); !ok {
		t.Fatalf("the watcher did not survive a TERM to the stamp; log:\n%s", strings.Join(readLines(t, h.log), "\n"))
	}
	h.awaitWatchDone(t)
}

// proximoAwaitSignalSettled waits until a signalled process has either
// exited (gone or a zombie) or ignores sig, so the test never races a
// default-action signal still in flight.
func proximoAwaitSignalSettled(t *testing.T, pid int, sig syscall.Signal) {
	t.Helper()
	dir := "/proc/" + strconv.Itoa(pid)
	deadline := time.Now().Add(5 * time.Second)
	for {
		stat, err := os.ReadFile(dir + "/stat")
		if err != nil {
			return
		}
		if _, rest, ok := strings.Cut(string(stat), ") "); ok && strings.HasPrefix(rest, "Z") {
			return
		}
		if proximoIgnoresSignal(dir, sig) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d neither exited nor ignores %v", pid, sig)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// proximoIgnoresSignal reports whether the process at dir (/proc/<pid>) has
// sig in its SigIgn mask.
func proximoIgnoresSignal(dir string, sig syscall.Signal) bool {
	status, err := os.ReadFile(dir + "/status")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(status), "\n") {
		if mask, ok := strings.CutPrefix(line, "SigIgn:\t"); ok {
			bits, err := strconv.ParseUint(strings.TrimSpace(mask), 16, 64)
			return err == nil && bits&(1<<(uint(sig)-1)) != 0
		}
	}
	return false
}
