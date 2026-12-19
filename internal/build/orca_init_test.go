package build

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/filippolmt/toolbox/internal/orca"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

// The Orca Shell's init script, run as the image ships it with a stubbed
// `curl` (serving a fixture release from $FAKE_RELEASE) and `uname`, and a
// temporary data directory. `--foreground` is the half the entrypoint
// backgrounds, so a case observes the install and the start synchronously.

const orcaInitScript = "init.d/80-orca.sh"

// orcaSkillBundle is the bundle every fake server ships.
var orcaSkillBundle = []string{"orca-cli", "orchestration"}

// orcaSkillsDir is the directory, relative to the container's home, that
// the init script fills for Claude and the claude wrapper passes with
// --add-dir: both harnesses name it here, so the two scripts stay in step.
const orcaSkillsDir = ".orca-skills"

// orcaClaudeSkillsDir is the skill root inside orcaSkillsDir, relative to
// the container's home: where Claude finds the Orca Skills.
const orcaClaudeSkillsDir = orcaSkillsDir + "/.claude/skills"

// fakeSkillsInstaller is the fake orca-ide's answer to `skills list --json`
// and `skills install`, as Orca's CLI behaves: the list is the bundle's
// topics; without --all install only lists names; with it, it writes each
// bundled skill (its SKILL.md naming version) into the cross-agent root, and
// unless --agent is universal also links it into Claude's skill root.
// FAKE_SKILLS_FAIL makes install fail; FAKE_SKILLS_SKIPPED names a skill the
// bundle lists but install leaves out, as the installer does with a copy it
// skips.
func fakeSkillsInstaller(version string) string {
	return `if [ "$1 $2 $3" = "skills list --json" ]; then
	printf '{"topics":['
	sep=""
	for s in ` + strings.Join(orcaSkillBundle, " ") + ` $FAKE_SKILLS_SKIPPED; do printf '%s{"name":"%s","description":"d"}' "$sep" "$s"; sep=","; done
	printf ']}\n'
	exit 0
fi
if [ "$1 $2" = "skills install" ]; then
	[ -z "$FAKE_SKILLS_FAIL" ] || { echo "skills install failed" >&2; exit 1; }
	all=""; universal=""
	for a; do case "$a" in --all) all=1 ;; universal | --agent=universal) universal=1 ;; esac; done
	if [ -z "$all" ]; then echo "Choose one or more skills to install:"; exit 0; fi
	for s in ` + strings.Join(orcaSkillBundle, " ") + `; do
		mkdir -p "$HOME/.agents/skills/$s"
		echo "$s ` + version + `" > "$HOME/.agents/skills/$s/SKILL.md"
		if [ -z "$universal" ]; then
			mkdir -p "$HOME/.claude/skills"
			ln -sfn "$HOME/.agents/skills/$s" "$HOME/.claude/skills/$s"
		fi
	done
	exit 0
fi
`
}

// fakeOrcaRelease writes a release directory holding the server archive for
// arch, laid out like the real one (orca-server-<v>-linux-<arch>/bin/orca-ide),
// and its checksum file. The fake orca-ide answers the skills install, records
// the argv of anything else and the data path it was given, and prints one
// line, as the server's readiness record would.
func fakeOrcaRelease(t *testing.T, arch string, corrupt bool) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	top := "orca-server-1.4.262-linux-" + arch + "/"
	server := "#!/bin/sh\n" + fakeSkillsInstaller("v1.4.262") + `echo "orca-ide $* ORCA_USER_DATA_PATH=$ORCA_USER_DATA_PATH" >> "$ORCA_USER_DATA_PATH/served"
echo '{"type":"orca_server_ready"}'
`
	for _, h := range []*tar.Header{
		{Name: top, Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: top + "bin/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: top + "bin/orca-ide", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(server))},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(server)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	archive := "orca-server-linux-" + arch + ".tar.gz"
	sum := sha256.Sum256(buf.Bytes())
	digest := hex.EncodeToString(sum[:])
	if corrupt {
		digest = strings.Repeat("0", len(digest))
	}
	sums := "1111111111111111111111111111111111111111111111111111111111111111  orca-server-linux-other.tar.gz\n" +
		digest + "  " + archive + "\n"
	for name, body := range map[string][]byte{archive: buf.Bytes(), "orca-server-sha256sums.txt": []byte(sums)} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type orcaRun struct {
	out, calls string
	code       int
}

// runOrcaInit runs the embedded script with the stubs first on PATH.
func runOrcaInit(t *testing.T, data, release, machine string, env []string, args ...string) orcaRun {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	writeExecutable(t, filepath.Join(bin, "uname"), "#!/bin/sh\necho \"$FAKE_MACHINE\"\n")
	writeExecutable(t, filepath.Join(bin, "curl"), `#!/bin/sh
out=""; url=""
while [ $# -gt 0 ]; do
	case "$1" in -o) out="$2"; shift ;; http*) url="$1" ;; esac
	shift
done
echo "curl $url" >> "$CALLS"
cp "$FAKE_RELEASE/$(basename "$url")" "$out"
`)
	script := filepath.Join(t.TempDir(), "80-orca.sh")
	writeExecutable(t, script, string(wireAgentTopologyForTest(t, filepath.Dir(script), []byte(readAsset(t, orcaInitScript)))))

	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Env = append(os.Environ(),
		"HOME="+t.TempDir(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"CALLS="+calls,
		"FAKE_RELEASE="+release,
		"FAKE_MACHINE="+machine,
		"ORCA_USER_DATA_PATH="+data,
		// Beside the data by default; a case that cares sets its own.
		"TOOLBOX_ORCA_LOG="+filepath.Join(data, "serve.log"),
	)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("run %s: %v", orcaInitScript, err)
	}
	recorded, _ := os.ReadFile(calls)
	return orcaRun{out: string(out), calls: string(recorded), code: code}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// Without the gate the script does nothing: an ordinary shell never runs Orca code.
func TestOrcaInitWithoutTheGateDoesNothing(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64", nil)
	if run.code != 0 || run.calls != "" {
		t.Errorf("exit %d, calls %q; want 0 and none\n%s", run.code, run.calls, run.out)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Errorf("data dir created without the gate (stat err %v)", err)
	}
}

// With the gate, the release for the container's architecture is verified,
// installed into its versioned directory, linked as current and started with
// the agreed flags; the server's output lands in serve.log.
func TestOrcaInitInstallsVerifiesAndStarts(t *testing.T) {
	for machine, arch := range map[string]string{"aarch64": "arm64", "x86_64": "x64"} {
		t.Run(machine, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "orca")
			run := runOrcaInit(t, data, fakeOrcaRelease(t, arch, false), machine,
				[]string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
			if run.code != 0 {
				t.Fatalf("exit %d\n%s\n%s", run.code, run.out, readFile(t, filepath.Join(data, "serve.log")))
			}
			base := "https://github.com/stablyai/orca/releases/download/v1.4.262/"
			for _, want := range []string{base + "orca-server-linux-" + arch + ".tar.gz", base + "orca-server-sha256sums.txt"} {
				if !strings.Contains(run.calls, want) {
					t.Errorf("no download of %s; calls:\n%s", want, run.calls)
				}
			}
			if link, err := os.Readlink(filepath.Join(data, "server", "current")); err != nil || link != "v1.4.262" {
				t.Errorf("current -> %q (%v), want v1.4.262", link, err)
			}
			served := readFile(t, filepath.Join(data, "served"))
			// Each token whole, not a prefix: servex, --port 67680,
			// --pairing-address 127.0.0.10 or --jsonx must not pass.
			args := strings.Fields(served)
			if len(args) < 2 || args[0] != "orca-ide" || args[1] != "serve" {
				t.Errorf("server argv %q does not start with orca-ide serve", served)
			}
			if !slices.Contains(args, "--json") {
				t.Errorf("server argv %q lacks %q", served, "--json")
			}
			for flag, want := range map[string]string{"--port": sessionplan.OrcaPort, "--bind": "0.0.0.0", "--pairing-address": "127.0.0.1"} {
				if i := slices.Index(args, flag); i < 0 || i+1 == len(args) {
					t.Errorf("server argv %q has no %s value", served, flag)
				} else if args[i+1] != want {
					t.Errorf("server argv %q: %s %s, want %s", served, flag, args[i+1], want)
				}
			}
			if !strings.Contains(readFile(t, filepath.Join(data, "serve.log")), `"orca_server_ready"`) {
				t.Error("serve.log does not hold the server's output")
			}
			if entries, _ := os.ReadDir(filepath.Join(data, "server")); len(entries) != 2 {
				t.Errorf("server dir holds %d entries, want the version and current only: %v", len(entries), entries)
			}
		})
	}
}

// The log goes where TOOLBOX_ORCA_LOG says (the state mount, which the host
// reads), apart from the data directory (the Orca Shell's own volume).
func TestOrcaInitLogsToTheStateMountApartFromTheData(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca-data")
	log := filepath.Join(t.TempDir(), "state", "orca", "serve.log")
	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262", "TOOLBOX_ORCA_LOG=" + log}, "--foreground")
	if run.code != 0 {
		t.Fatalf("exit %d\n%s", run.code, run.out)
	}
	if !strings.Contains(readFile(t, log), `"orca_server_ready"`) {
		t.Errorf("%s does not hold the server's output", log)
	}
	if _, err := os.Stat(filepath.Join(data, "serve.log")); !os.IsNotExist(err) {
		t.Errorf("serve.log written in the data directory (stat err %v)", err)
	}
	if served := readFile(t, filepath.Join(data, "served")); !strings.Contains(served, "ORCA_USER_DATA_PATH="+data) {
		t.Errorf("server ran with %q, want ORCA_USER_DATA_PATH=%s", served, data)
	}
}

// A checksum mismatch installs nothing, leaves current on the previous
// version, starts nothing and says why in the log.
func TestOrcaInitRefusesAChecksumMismatch(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	if err := os.MkdirAll(filepath.Join(data, "server", "v1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("v1.0.0", filepath.Join(data, "server", "current")); err != nil {
		t.Fatal(err)
	}

	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", true), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")

	if run.code == 0 {
		t.Error("exit 0 on a checksum mismatch")
	}
	if _, err := os.Stat(filepath.Join(data, "server", "v1.4.262")); !os.IsNotExist(err) {
		t.Errorf("mismatched version installed (stat err %v)", err)
	}
	if link, _ := os.Readlink(filepath.Join(data, "server", "current")); link != "v1.0.0" {
		t.Errorf("current -> %q, want v1.0.0 untouched", link)
	}
	if _, err := os.Stat(filepath.Join(data, "served")); !os.IsNotExist(err) {
		t.Error("a server started after a checksum mismatch")
	}
	if !strings.Contains(fatalLine(t, data), "checksum") {
		t.Error("serve.log has no fatal line saying the checksum failed")
	}
}

// An installed version is not downloaded again.
func TestOrcaInitReusesAnInstalledVersion(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	release := fakeOrcaRelease(t, "arm64", false)
	env := []string{"TOOLBOX_ORCA_VERSION=v1.4.262"}
	if run := runOrcaInit(t, data, release, "aarch64", env, "--foreground"); run.code != 0 {
		t.Fatalf("first run exit %d\n%s", run.code, run.out)
	}

	run := runOrcaInit(t, data, release, "aarch64", env, "--foreground")
	if run.code != 0 || run.calls != "" {
		t.Errorf("second run exit %d, calls %q; want 0 and no download", run.code, run.calls)
	}
	if n := strings.Count(readFile(t, filepath.Join(data, "served")), "orca-ide serve"); n != 2 {
		t.Errorf("server started %d times, want 2", n)
	}
}

// seedOrcaVersion puts a runnable server for version in data's cache, as an
// earlier install would have left it; it answers the skills install with
// that version's bundle.
func seedOrcaVersion(t *testing.T, data, version string) {
	t.Helper()
	bin := filepath.Join(data, "server", version, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(bin, "orca-ide"),
		"#!/bin/sh\n"+fakeSkillsInstaller(version)+"echo \"orca-ide "+version+" $*\" >> \"$ORCA_USER_DATA_PATH/served\"\necho '{\"type\":\"orca_server_ready\"}'\n")
}

// Installing a version prunes the older cached versions and moves
// current onto it: the cache holds one server, not every one ever run.
func TestOrcaInitPrunesOlderVersionsOnInstall(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	seedOrcaVersion(t, data, "v1.0.0")
	seedOrcaVersion(t, data, "v1.2.0")
	if err := os.Symlink("v1.2.0", filepath.Join(data, "server", "current")); err != nil {
		t.Fatal(err)
	}

	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	for _, old := range []string{"v1.0.0", "v1.2.0"} {
		if _, err := os.Stat(filepath.Join(data, "server", old)); !os.IsNotExist(err) {
			t.Errorf("%s still cached (stat err %v)", old, err)
		}
	}
	if link, err := os.Readlink(filepath.Join(data, "server", "current")); err != nil || link != "v1.4.262" {
		t.Errorf("current -> %q (%v), want v1.4.262", link, err)
	}
}

// A downgrade keeps the newer cached server: only versions older than the
// fresh install (by version order — v1.10.0 sorts after v1.4.262) are pruned.
func TestOrcaInitKeepsNewerVersionsOnADowngrade(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	seedOrcaVersion(t, data, "v1.2.0")
	seedOrcaVersion(t, data, "v1.10.0")

	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	if _, err := os.Stat(filepath.Join(data, "server", "v1.2.0")); !os.IsNotExist(err) {
		t.Errorf("older v1.2.0 still cached (stat err %v)", err)
	}
	if _, err := os.Stat(filepath.Join(data, "server", "v1.10.0", "bin", "orca-ide")); err != nil {
		t.Errorf("newer v1.10.0 pruned: %v", err)
	}
}

// Offline with a cache: the requested version does not download, so the
// newest cached version (by version order, not by name) starts, and the log
// carries a warning naming both, which the host relays.
func TestOrcaInitFallsBackToTheNewestCachedVersionOffline(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	seedOrcaVersion(t, data, "v1.9.0")
	seedOrcaVersion(t, data, "v1.10.0")
	if err := os.Symlink("v1.9.0", filepath.Join(data, "server", "current")); err != nil {
		t.Fatal(err)
	}
	offline := t.TempDir() // a release with no files: every download fails

	run := runOrcaInit(t, data, offline, "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	if served := readFile(t, filepath.Join(data, "served")); !strings.Contains(served, "orca-ide v1.10.0 serve") {
		t.Errorf("served %q, want the newest cached v1.10.0", served)
	}
	if link, _ := os.Readlink(filepath.Join(data, "server", "current")); link != "v1.10.0" {
		t.Errorf("current -> %q, want v1.10.0", link)
	}
	var warning string
	for _, line := range strings.Split(readFile(t, filepath.Join(data, "serve.log")), "\n") {
		if strings.HasPrefix(line, "toolbox: orca: warning: ") {
			warning = line
		}
	}
	if !strings.Contains(warning, "v1.4.262") || !strings.Contains(warning, "v1.10.0") {
		t.Errorf("warning %q does not name the requested and the started version", warning)
	}
}

// fatalLine returns the log's last `toolbox: orca: fatal:` line, the marker
// the host reads to stop an Orca Shell that will never serve.
func fatalLine(t *testing.T, data string) string {
	t.Helper()
	var last string
	for _, line := range strings.Split(readFile(t, filepath.Join(data, "serve.log")), "\n") {
		if strings.HasPrefix(line, "toolbox: orca: fatal: ") {
			last = line
		}
	}
	return last
}

// Offline with nothing cached: no server starts, the script fails, and the
// log ends the attempt with a fatal line naming the version.
func TestOrcaInitFailsOfflineWithAnEmptyCache(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	run := runOrcaInit(t, data, t.TempDir(), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	if run.code == 0 {
		t.Error("exit 0 with no server to start")
	}
	if _, err := os.Stat(filepath.Join(data, "served")); !os.IsNotExist(err) {
		t.Error("a server started with an empty cache")
	}
	if line := fatalLine(t, data); !strings.Contains(line, "v1.4.262") {
		t.Errorf("fatal line %q does not name the version", line)
	}
}

// unreadableOrcaRelease is a release whose archive matches its checksum line
// but is no gzip: tar fails after the download, an exit no fail() names.
func unreadableOrcaRelease(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	archive := "orca-server-linux-arm64.tar.gz"
	body := []byte("not a gzip archive")
	sum := sha256.Sum256(body)
	for name, b := range map[string][]byte{archive: body, "orca-server-sha256sums.txt": []byte(hex.EncodeToString(sum[:]) + "  " + archive + "\n")} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// An install that stops before any server starts, on an error no explicit
// check names (tar on an unreadable archive), still ends with a fatal line, so
// the host stops the Orca Shell instead of leaving it running empty.
func TestOrcaInitFailsWhenTheInstallStopsUnexpectedly(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	run := runOrcaInit(t, data, unreadableOrcaRelease(t), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	if run.code == 0 {
		t.Error("exit 0 on an unreadable archive")
	}
	if _, err := os.Stat(filepath.Join(data, "served")); !os.IsNotExist(err) {
		t.Error("a server started from an unreadable archive")
	}
	if line := fatalLine(t, data); line == "" {
		t.Errorf("serve.log has no fatal line\n%s", readFile(t, filepath.Join(data, "serve.log")))
	}
}

// A server that exits before its readiness record never served on that
// start: it ends with a fatal line too, so the host stops the Orca Shell. A
// readiness record is a JSON line as the host parses it, spacing aside; a
// line merely quoting one is not.
func TestOrcaInitFailsWhenTheServerStopsBeforeReady(t *testing.T) {
	for _, tc := range []struct {
		label, server string
		fatal         bool
	}{
		{"exits at start-up", "echo 'orcad: failed to start: EADDRINUSE'\nexit 1\n", true},
		{"quotes a record", `echo 'orcad: cannot send {"type":"orca_server_ready"}'` + "\nexit 1\n", true},
		{"ready, spaced JSON", `echo '{ "type" : "orca_server_ready" }'` + "\n", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "orca")
			seedOrcaVersion(t, data, "v1.4.262")
			writeExecutable(t, filepath.Join(data, "server", "v1.4.262", "bin", "orca-ide"),
				"#!/bin/sh\n"+fakeSkillsInstaller("v1.4.262")+tc.server)
			runOrcaInit(t, data, t.TempDir(), "aarch64", []string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
			if line := fatalLine(t, data); (line != "") != tc.fatal {
				t.Errorf("fatal line %q, want one: %v\n%s", line, tc.fatal, readFile(t, filepath.Join(data, "serve.log")))
			}
		})
	}
}

// An install killed past its EXIT trap leaves its .install-* directory behind;
// the next install attempt removes it.
func TestOrcaInitRemovesAStaleInstallDirectory(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	stale := filepath.Join(data, "server", ".install-v1.4.261.abc123")
	if err := os.MkdirAll(filepath.Join(stale, "tree"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale %s still there (stat err %v)", stale, err)
	}
}

// Whatever ends the run — a refused install or a server that exits — the log
// ends with the stop line the host reads as "not serving" (orca.WaitPairing),
// so a join never reports a dead server's link.
func TestOrcaInitLogsTheServerStopping(t *testing.T) {
	env := []string{"TOOLBOX_ORCA_VERSION=v1.4.262"}
	for _, tc := range []struct {
		label   string
		corrupt bool
		want    string
	}{
		{"server exited", false, orca.ExitedMarker + " with status 0"},
		{"install refused", true, orca.ExitedMarker + " with status 1"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "orca")
			runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", tc.corrupt), "aarch64", env, "--foreground")
			log := strings.TrimRight(readFile(t, filepath.Join(data, "serve.log")), "\n")
			if last := log[strings.LastIndex(log, "\n")+1:]; last != tc.want {
				t.Errorf("serve.log ends with %q, want %q\n%s", last, tc.want, log)
			}
			// A server that ran and exited leaves the Orca Shell up: no fatal line.
			if line := fatalLine(t, data); !tc.corrupt && line != "" {
				t.Errorf("a server that exited logged the fatal line %q", line)
			}
		})
	}
}

// runOrcaLink runs the script for home and the workspace ws: as the Orca
// Shell's --foreground child when gated, else as an ordinary shell's init. It
// returns the run and the data directory, which holds serve.log.
func runOrcaLink(t *testing.T, home, ws string, gated bool) (orcaRun, string) {
	t.Helper()
	data := filepath.Join(t.TempDir(), "orca")
	env := []string{"HOME=" + home, sessionplan.HostWorkspaceEnv + "=" + ws}
	var args []string
	if gated {
		env, args = append(env, "TOOLBOX_ORCA_VERSION=v1.4.262"), []string{"--foreground"}
	}
	return runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64", env, args...), data
}

// The Orca desktop app's folder browser opens at the server's home, so the
// Orca Shell links the workspace it serves there, under a name the browser
// lists first (docs/orca.md, "Finding the workspace").
func TestOrcaInitLinksTheWorkspaceIntoTheHome(t *testing.T) {
	home, ws := t.TempDir(), t.TempDir()
	run, _ := runOrcaLink(t, home, ws, true)
	if run.code != 0 {
		t.Fatalf("exit %d\n%s", run.code, run.out)
	}
	if link, err := os.Readlink(filepath.Join(home, "_workspace")); err != nil || link != ws {
		t.Errorf("~/_workspace -> %q (%v), want %s", link, err, ws)
	}
}

// A link left by an earlier container is pointed at the workspace served now;
// anything else at that path is the developer's, left as it is and named,
// and the Orca Shell still starts.
func TestOrcaInitLinksOverAnOldLinkOnly(t *testing.T) {
	t.Run("old link", func(t *testing.T) {
		home, ws := t.TempDir(), t.TempDir()
		if err := os.Symlink(t.TempDir(), filepath.Join(home, "_workspace")); err != nil {
			t.Fatal(err)
		}
		run, _ := runOrcaLink(t, home, ws, true)
		if link, err := os.Readlink(filepath.Join(home, "_workspace")); run.code != 0 || err != nil || link != ws {
			t.Errorf("exit %d, ~/_workspace -> %q (%v); want 0 and %s\n%s", run.code, link, err, ws, run.out)
		}
	})
	for _, kind := range []string{"directory", "file"} {
		t.Run("real "+kind, func(t *testing.T) {
			home, ws := t.TempDir(), t.TempDir()
			mine := filepath.Join(home, "_workspace")
			var err error
			if kind == "directory" {
				err = os.Mkdir(mine, 0o755)
			} else {
				err = os.WriteFile(mine, []byte("mine"), 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
			run, data := runOrcaLink(t, home, ws, true)
			if run.code != 0 {
				t.Fatalf("exit %d\n%s", run.code, run.out)
			}
			if fi, err := os.Lstat(mine); err != nil || fi.Mode()&os.ModeSymlink != 0 || (kind == "directory") != fi.IsDir() {
				t.Errorf("~/_workspace changed: %v (%v)", fi, err)
			}
			if entries, _ := os.ReadDir(mine); kind == "directory" && len(entries) != 0 {
				t.Errorf("~/_workspace now holds %v, want it untouched", entries)
			}
			// The host relays the latest start's warning lines to the
			// toolbox orca terminal (orca.Warnings): the Orca Shell is detached.
			warnings, err := orca.Warnings(filepath.Join(data, "serve.log"), 0)
			if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], mine) {
				t.Errorf("warnings = %q (%v), want one naming %s", warnings, err, mine)
			}
		})
	}
}

// An ordinary shell gets no link: the gate comes first.
func TestOrcaInitWithoutTheGateLinksNothing(t *testing.T) {
	home := t.TempDir()
	runOrcaLink(t, home, t.TempDir(), false)
	if _, err := os.Lstat(filepath.Join(home, "_workspace")); !os.IsNotExist(err) {
		t.Errorf("~/_workspace created without the gate (lstat err %v)", err)
	}
}

// requireOrcaInitExitZero stops a case whose init run failed, showing serve.log.
func requireOrcaInitExitZero(t *testing.T, run orcaRun, data string) {
	t.Helper()
	if run.code != 0 {
		t.Fatalf("exit %d\n%s", run.code, readFile(t, filepath.Join(data, "serve.log")))
	}
}

// requireServedWithWarnings checks the server was served and the latest
// start's log holds one warning: line per entry of about, in order, each
// mentioning its entry: the lines the host relays to the toolbox orca terminal
// (orca.Warnings). No about means no warning.
func requireServedWithWarnings(t *testing.T, data string, about ...string) {
	t.Helper()
	if served := readFile(t, filepath.Join(data, "served")); !strings.Contains(served, "orca-ide serve") {
		t.Errorf("served %q, want the server started", served)
	}
	warnings, err := orca.Warnings(filepath.Join(data, "serve.log"), 0)
	ok := err == nil && len(warnings) == len(about)
	for i := 0; ok && i < len(about); i++ {
		ok = strings.Contains(warnings[i], about[i])
	}
	if !ok {
		t.Errorf("warnings = %q (%v), want one about each of %q", warnings, err, about)
	}
}

// requireSharedClaudeDirUntouched checks the init run wrote nothing under the
// shared ~/.claude.
func requireSharedClaudeDirUntouched(t *testing.T, home string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Errorf("~/.claude written (lstat err %v)", err)
	}
}

// skillsIn lists the skill directories under root, or nil when it is missing.
func skillsIn(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// The Orca Shell installs the bundle its server ships into the container-local
// cross-agent root, where Codex and pi read it, with the installer's
// universal target: the shared Claude skill root is never written.
func TestOrcaInitInstallsTheSkillBundleForCodexAndPi(t *testing.T) {
	home := t.TempDir()
	data := filepath.Join(t.TempDir(), "orca")
	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"HOME=" + home, "TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	if got := skillsIn(t, filepath.Join(home, ".agents", "skills")); !reflect.DeepEqual(got, orcaSkillBundle) {
		t.Errorf("~/.agents/skills holds %v, want the bundle %v", got, orcaSkillBundle)
	}
	requireSharedClaudeDirUntouched(t, home)
}

// Offline, the skills installed are those of the cached version that starts,
// not of the version asked for.
func TestOrcaInitInstallsTheCachedVersionsSkillsOffline(t *testing.T) {
	home := t.TempDir()
	data := filepath.Join(t.TempDir(), "orca")
	seedOrcaVersion(t, data, "v1.10.0")

	run := runOrcaInit(t, data, t.TempDir(), "aarch64",
		[]string{"HOME=" + home, "TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	for _, s := range orcaSkillBundle {
		if got := readFile(t, filepath.Join(home, ".agents", "skills", s, "SKILL.md")); !strings.Contains(got, "v1.10.0") {
			t.Errorf("%s is %q, want the cached v1.10.0's", s, got)
		}
	}
}

// A failed skills install is a warning: line the host relays to the toolbox
// orca terminal (orca.Warnings), and the server is served anyway.
func TestOrcaInitServesDespiteAFailedSkillInstall(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262", "FAKE_SKILLS_FAIL=1"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	requireServedWithWarnings(t, data, "skills")
}

// An ordinary shell installs no Orca Skill: the gate comes first.
func TestOrcaInitWithoutTheGateInstallsNoSkills(t *testing.T) {
	home := t.TempDir()
	runOrcaInit(t, filepath.Join(t.TempDir(), "orca"), fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"HOME=" + home})
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("home holds %v without the gate, want nothing", entries)
	}
}

// Claude reads the Orca Skills from a container-local directory of their own,
// rewritten whole at each start: a skill an earlier start left there that the
// bundle no longer names is gone.
func TestOrcaInitCopiesTheSkillBundleForClaude(t *testing.T) {
	home := t.TempDir()
	stale := filepath.Join(home, orcaClaudeSkillsDir, "orca-retired")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "orca")
	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"HOME=" + home, "TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	root := filepath.Join(home, orcaClaudeSkillsDir)
	if got := skillsIn(t, root); !reflect.DeepEqual(got, orcaSkillBundle) {
		t.Errorf("%s holds %v, want the bundle %v", root, got, orcaSkillBundle)
	}
	for _, s := range orcaSkillBundle {
		if got := readFile(t, filepath.Join(root, s, "SKILL.md")); !strings.Contains(got, "v1.4.262") {
			t.Errorf("%s is %q, want v1.4.262's", s, got)
		}
	}
	requireSharedClaudeDirUntouched(t, home)
}

// A copy for Claude that fails (here a skill the bundle lists but the
// installer skipped) is a warning: line, and the server is served anyway.
func TestOrcaInitServesDespiteAFailedClaudeSkillCopy(t *testing.T) {
	data := filepath.Join(t.TempDir(), "orca")
	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"TOOLBOX_ORCA_VERSION=v1.4.262", "FAKE_SKILLS_SKIPPED=orca-linear"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	requireServedWithWarnings(t, data, orcaSkillsDir)
}

// A failed install leaves Claude no skills from an earlier start: they could
// describe another server version.
func TestOrcaInitFailedSkillInstallLeavesClaudeNoStaleSkills(t *testing.T) {
	home := t.TempDir()
	stale := filepath.Join(home, orcaClaudeSkillsDir, "orca-cli")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "orca")
	runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"HOME=" + home, "TOOLBOX_ORCA_VERSION=v1.4.262", "FAKE_SKILLS_FAIL=1"}, "--foreground")
	if _, err := os.Lstat(filepath.Join(home, orcaSkillsDir)); !os.IsNotExist(err) {
		t.Errorf("%s survived a failed install (lstat err %v)", orcaSkillsDir, err)
	}
}

// An earlier `orca skills install` run by hand in the Orca Shell, of an older
// release, left real copies in the cross-agent root and links into the Claude
// skill root. The Orca Shell's install still lands the served version's
// bundle, for Claude too, and serves with no warning. The fake replaces a
// copy, as Orca's installer updates a copy of a release it shipped; a copy
// edited by hand, which Orca leaves alone, is not modelled.
func TestOrcaInitInstallsTheSkillBundleOverAManualInstall(t *testing.T) {
	home := t.TempDir()
	manual := t.TempDir()
	seedOrcaVersion(t, manual, "v1.0.0")
	cmd := exec.Command(filepath.Join(manual, "server", "v1.0.0", "bin", "orca-ide"), "skills", "install", "--all")
	cmd.Env = append(os.Environ(), "HOME="+home)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("manual install: %v\n%s", err, out)
	}
	if _, err := os.Readlink(filepath.Join(home, ".claude", "skills", orcaSkillBundle[0])); err != nil {
		t.Fatalf("the manual install left no link in the Claude skill root: %v", err)
	}

	data := filepath.Join(t.TempDir(), "orca")
	run := runOrcaInit(t, data, fakeOrcaRelease(t, "arm64", false), "aarch64",
		[]string{"HOME=" + home, "TOOLBOX_ORCA_VERSION=v1.4.262"}, "--foreground")
	requireOrcaInitExitZero(t, run, data)
	requireServedWithWarnings(t, data)
	for _, root := range []string{filepath.Join(home, ".agents", "skills"), filepath.Join(home, orcaClaudeSkillsDir)} {
		for _, s := range orcaSkillBundle {
			if got := readFile(t, filepath.Join(root, s, "SKILL.md")); !strings.Contains(got, "v1.4.262") {
				t.Errorf("%s/%s is %q, want v1.4.262's", root, s, got)
			}
		}
	}
}
