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
// the mounts; smoke-test.sh itself fails unless the first container's sync
// lands its sentinel in the shared volume.
func TestSmokeTestInitContainersMountTheSharedPlaywrightCache(t *testing.T) {
	b, err := os.ReadFile(smokeTestFile)
	if err != nil {
		t.Fatalf("read smoke-test.sh: %v", err)
	}
	runs := 0
	for _, cmd := range smokeCommands(string(b)) {
		if !strings.Contains(cmd.text, "docker run ") {
			continue
		}
		runs++
		if why := smokeRunCacheError(cmd.text); why != "" {
			t.Errorf("smoke-test.sh:%d: %s: %s", cmd.line, why, cmd.text)
		}
	}
	if runs == 0 {
		t.Fatal("no `docker run` found in smoke-test.sh: the pattern no longer matches")
	}
}

// smokeRunCacheError reports why one `docker run` would download Chromium
// again, or "" when it mounts the shared cache or skips init.d.
func smokeRunCacheError(run string) string {
	// The flags sit before the image; a -c body after it may say anything.
	flags, _, _ := strings.Cut(run, `"${IMAGE}"`)
	if !strings.Contains(flags, "--entrypoint") && !strings.Contains(flags, smokePlaywrightCacheMount) {
		return "a container that runs init.d without " + smokePlaywrightCacheMount + " downloads Chromium again"
	}
	return ""
}
