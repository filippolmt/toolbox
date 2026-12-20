package ui

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// captureStderr swaps os.Stderr for a pipe, runs fn, restores os.Stderr, and
// returns what fn wrote. Used to verify diagnostic output lands on stderr —
// stdout must remain reserved for program output so pipelines stay clean.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stderr = w
	// A fresh process's detection, against the pipe and this test's env.
	oldProfile := stderrProfile
	stderrProfile = sync.OnceValue(detectStderrProfile)
	defer func() { stderrProfile = oldProfile }()

	var got strings.Builder
	var wg sync.WaitGroup
	wg.Go(func() {
		_, _ = io.Copy(&got, r)
	})

	fn()

	_ = w.Close()
	wg.Wait()
	os.Stderr = old
	return got.String()
}

func TestSuccessWritesToStderr(t *testing.T) {
	out := captureStderr(t, func() { Success("ready") })
	if !strings.Contains(out, "OK: ready") {
		t.Errorf("stderr = %q, want to contain %q", out, "OK: ready")
	}
}

func TestWarningWritesToStderr(t *testing.T) {
	out := captureStderr(t, func() { Warning("careful") })
	if !strings.Contains(out, "WARN: careful") {
		t.Errorf("stderr = %q, want to contain %q", out, "WARN: careful")
	}
}

// WarningTo is Warning on a writer the caller holds, such as a cobra command's
// ErrOrStderr, which a test captures where os.Stderr cannot be swapped.
func TestWarningToWritesTheWarningToItsWriter(t *testing.T) {
	var buf strings.Builder
	out := captureStderr(t, func() { WarningTo(&buf, "careful") })
	if !strings.Contains(buf.String(), "  WARN: careful") {
		t.Errorf("writer = %q, want to contain %q", buf.String(), "  WARN: careful")
	}
	if out != "" {
		t.Errorf("stderr = %q, want nothing: the warning belongs to the writer", out)
	}
}

func TestInfoWritesToStderr(t *testing.T) {
	out := captureStderr(t, func() { Info("pulling image") })
	if !strings.Contains(out, "pulling image") {
		t.Errorf("stderr = %q, want to contain %q", out, "pulling image")
	}
}

// The printf variants exist so callers stop wrapping every interpolated
// message in fmt.Sprintf: the wrapper adds an import and a nesting level, and
// building the message by concatenation instead duplicates the shared prefix
// literal across call sites.
func TestFormattingVariantsWriteToStderr(t *testing.T) {
	for _, tc := range []struct {
		name string
		fn   func()
		want string
	}{
		{"Successf", func() { Successf("Container %s stopped", "web") }, "OK: Container web stopped"},
		{"Warningf", func() { Warningf("Container %s not found", "web") }, "WARN: Container web not found"},
		{"Infof", func() { Infof("routing %d host(s)", 3) }, "routing 3 host(s)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := captureStderr(t, tc.fn)
			if !strings.Contains(out, tc.want) {
				t.Errorf("stderr = %q, want to contain %q", out, tc.want)
			}
		})
	}
}

// TestOutputDoesNotWriteToStdout locks the stdout/stderr discipline in place:
// if ui ever regresses to fmt.Println (stdout), pipelines like
// `toolbox shell | grep foo` get corrupted by diagnostic lines.
func TestOutputDoesNotWriteToStdout(t *testing.T) {
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = oldStdout })

	var got strings.Builder
	var wg sync.WaitGroup
	wg.Go(func() {
		_, _ = io.Copy(&got, r)
	})

	_ = captureStderr(t, func() {
		Success("a")
		Warning("b")
		Info("c")
	})

	_ = w.Close()
	wg.Wait()

	if got.Len() != 0 {
		t.Errorf("ui functions must not write to stdout, got %q", got.String())
	}
}

// A background act prints while an interactive shell may already hold the tty
// in raw mode, where term.MakeRaw has cleared ONLCR and a bare LF drops a line
// without returning the carriage — staircasing everything printed after it.
// InfoAsyncf owns that so no caller has to smuggle a control character into a
// domain format string.
func TestInfoAsyncfReturnsTheCarriage(t *testing.T) {
	out := captureStderr(t, func() { InfoAsyncf("reclaimed %d images", 2) })

	if !strings.Contains(out, "reclaimed 2 images") {
		t.Errorf("stderr = %q, want to contain the message", out)
	}
	body, ok := strings.CutSuffix(out, "\n")
	if !ok {
		t.Fatalf("stderr = %q, want a newline-terminated line", out)
	}
	if !strings.HasSuffix(body, "\r") {
		t.Errorf("stderr = %q, want the newline preceded by a carriage return", out)
	}
}

// Stderr redirected to a file or a pipe gets the text without ANSI styling,
// even under a colour TERM: a log or a grep must not carry escape sequences.
// CLICOLOR_FORCE keeps the styling there, so the plain text is the writer's
// choice and not a style that renders nothing.
func TestOutputIsPlainOffATerminal(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("TTY_FORCE", "")
	for _, tc := range []struct {
		name string
		fn   func()
	}{
		{"Success", func() { Success("ready") }},
		{"Warning", func() { Warning("careful") }},
		{"Info", func() { Info("pulling image") }},
		{"InfoAsyncf", func() { InfoAsyncf("routing %d host(s)", 3) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLICOLOR_FORCE", "")
			if out := captureStderr(t, tc.fn); strings.Contains(out, "\x1b[") {
				t.Errorf("stderr to a pipe = %q, want no ANSI sequence", out)
			}
			t.Setenv("CLICOLOR_FORCE", "1")
			if out := captureStderr(t, tc.fn); !strings.Contains(out, "\x1b[") {
				t.Errorf("stderr under CLICOLOR_FORCE = %q, want the styling kept", out)
			}
		})
	}
}

// WarningTo decides on the writer it is handed, a captured buffer included.
func TestWarningToIsPlainOnABuffer(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("TTY_FORCE", "")
	t.Setenv("CLICOLOR_FORCE", "")
	var buf strings.Builder
	WarningTo(&buf, "careful")
	if got, want := buf.String(), "  WARN: careful\n"; got != want {
		t.Errorf("writer = %q, want %q", got, want)
	}
}

// Detecting stderr's colour profile can run `tmux info` (under tmux, on a
// terminal): it is done once per process, not for every status line.
func TestStderrProfileIsDetectedOnce(t *testing.T) {
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho x >> " + calls + "\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX", "/tmp/tmux-test,1,0")
	t.Setenv("TTY_FORCE", "1")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "")

	captureStderr(t, func() {
		Info("one")
		Warning("two")
		Success("three")
	})
	got, _ := os.ReadFile(calls)
	// Exactly once: zero would mean the stub was never reached, and the test
	// would no longer prove anything about the cache.
	if n := strings.Count(string(got), "x"); n != 1 {
		t.Errorf("tmux ran %d times for three status lines, want once", n)
	}
}
