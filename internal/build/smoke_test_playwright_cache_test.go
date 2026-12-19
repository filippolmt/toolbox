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
// started with an --entrypoint that bypasses entrypoint.sh skips init.d and
// needs no mount. This test holds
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

// smokeInitlessEntrypoints are the --entrypoint values smoke-test.sh uses that
// bypass entrypoint.sh, and with it init.d. Any other one may run init.d.
var smokeInitlessEntrypoints = map[string]bool{"sh": true, "test": true, "sleep": true, "/usr/bin/tini": true}

// smokeRunCacheError reports why one `docker run` would download Chromium
// again, or "" when it mounts the shared cache or skips init.d.
func smokeRunCacheError(run string) string {
	// The flags sit before the image; a -c body after it may say anything.
	flags, _, found := strings.Cut(run, `"${IMAGE}"`)
	if !found {
		return "the image is not written \"${IMAGE}\", so its flags cannot be told from its command"
	}
	if strings.Contains(flags, smokePlaywrightCacheMount) {
		return ""
	}
	if _, rest, ok := strings.Cut(flags, "--entrypoint "); ok {
		if f := strings.Fields(rest); len(f) > 0 && smokeInitlessEntrypoints[f[0]] {
			return ""
		}
	}
	return "a container that runs init.d without " + smokePlaywrightCacheMount + " downloads Chromium again"
}

func TestSmokeRunCacheError(t *testing.T) {
	for run, broken := range map[string]bool{
		`docker run --rm -v "${PW_CACHE_MOUNT}" "${IMAGE}" bash -c '`:                   false,
		`cid=$(docker run -d --entrypoint sleep "${IMAGE}" 3600)`:                       false,
		`docker run --rm --entrypoint test -v "${PW_CACHE_VOLUME}:/c" "${IMAGE}" -f /c`: false,
		`docker run --rm "${IMAGE}" bash -c '`:                                          true,
		// An entrypoint that is the image's own still runs init.d.
		`docker run --rm --entrypoint /usr/local/bin/entrypoint.sh "${IMAGE}" bash -c '`: true,
		// The image written otherwise leaves no flags/body boundary to read.
		`docker run --rm "$IMAGE" bash -c 'x -v "${PW_CACHE_MOUNT}"'`: true,
	} {
		if got := smokeRunCacheError(run) != ""; got != broken {
			t.Errorf("smokeRunCacheError(%q) broken = %v, want %v", run, got, broken)
		}
	}
}
