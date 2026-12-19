package build

import (
	"os"
	"strings"
	"testing"
)

// smokePlaywrightCacheMount is the docker argument that mounts the run's one
// Playwright browser volume on the cache 40-playwright-cli.sh syncs into.
const smokePlaywrightCacheMount = `-v "${PW_CACHE_MOUNT}"`

// TestSmokeTestInitContainersMountTheSharedPlaywrightCache: every container whose
// entrypoint runs init.d goes through 40-playwright-cli.sh, which downloads
// Chromium into an empty cache. Mounting one volume in all of them makes the
// first container pay the download and the rest find its sentinel. A container
// started with --entrypoint skips init.d and needs no mount. This test holds
// the mounts; that the cache is shared is shown by smoke-test.sh itself, which
// fails unless its first container syncs Chromium, and by one sync line per run.
func TestSmokeTestInitContainersMountTheSharedPlaywrightCache(t *testing.T) {
	b, err := os.ReadFile(smokeTestFile)
	if err != nil {
		t.Fatalf("read smoke-test.sh: %v", err)
	}
	runs := 0
	for _, cmd := range smokeCommandLines(string(b)) {
		if !strings.Contains(cmd.text, "docker run ") {
			continue
		}
		runs++
		// The flags sit before the image; a -c body after it may say anything.
		flags, _, _ := strings.Cut(cmd.text, `"${IMAGE}"`)
		if !strings.Contains(flags, "--entrypoint") && !strings.Contains(flags, smokePlaywrightCacheMount) {
			t.Errorf("smoke-test.sh:%d: a container that runs init.d without %s downloads Chromium again: %s", cmd.line, smokePlaywrightCacheMount, cmd.text)
		}
	}
	if runs == 0 {
		t.Fatal("no `docker run` found in smoke-test.sh: the pattern no longer matches")
	}
}

type smokeCommand struct {
	line int
	text string
}

// smokeCommandLines joins backslash-continued lines into one command each,
// keeping the number of its first line; comment lines are dropped.
func smokeCommandLines(src string) []smokeCommand {
	var out []smokeCommand
	var cur *smokeCommand
	for i, line := range strings.Split(src, "\n") {
		if cur == nil {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			out = append(out, smokeCommand{line: i + 1})
			cur = &out[len(out)-1]
		}
		trimmed := strings.TrimSuffix(line, `\`)
		cur.text += trimmed
		if trimmed == line {
			cur = nil
		}
	}
	return out
}
