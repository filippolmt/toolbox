package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	proximoBlockStart = `if [ -f "$_proximo_ca" ] || [ "${TOOLBOX_PROXIMO_ENABLED:-}" = "1" ]; then`
	proximoBlockEnd   = "unset _proximo_ca\n"
	proximoLogHost    = "tb-log-host"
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
	cmd := exec.Command("bash", "-c", "set -euo pipefail\n_proximo_ca=/nonexistent\n"+extractProximoBlock(t))
	cmd.Env = append(os.Environ(), append([]string{
		"HOME=" + h.dir,
		"HOSTNAME=" + proximoLogHost,
		"TOOLBOX_PROXIMO_ENABLED=1",
		"PATH=" + h.bin + ":" + os.Getenv("PATH"),
	}, extraEnv...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("proximo block: %v\n%s", err, out)
	}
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
