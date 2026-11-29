package build

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// credentialOwnersPath is the container path where the gh and glab Init
// Sequence scripts record, through toolbox_own_credential_hosts in the agent
// topology library, the hosts they own, and the bridge credential shim reads them:
// a shim↔init contract no compiler checks, so every test below swaps it for a
// temp file through withCredentialOwners, which fails when an asset lost it.
const credentialOwnersPath = "/etc/toolbox/credential-owners"

func withCredentialOwners(t *testing.T, asset, body, path string) string {
	t.Helper()
	if !strings.Contains(body, credentialOwnersPath) {
		t.Fatalf("%s: does not name %s — the Credential Owner state path drifted", asset, credentialOwnersPath)
	}
	return strings.ReplaceAll(body, credentialOwnersPath, path)
}

// credentialShimFixture installs the bridge credential shim, against a
// stand-in transport that logs every op it would POST, under its own name and
// under the osxkeychain alias the image gives host-only helper names.
type credentialShimFixture struct {
	dir, bin, owners, posts string
}

func newCredentialShimFixture(t *testing.T) credentialShimFixture {
	t.Helper()
	requireTools(t, "git")
	dir := t.TempDir()
	f := credentialShimFixture{
		dir:    dir,
		bin:    filepath.Join(dir, "bin"),
		owners: filepath.Join(dir, "credential-owners"),
		posts:  filepath.Join(dir, "posts"),
	}
	if err := os.Mkdir(f.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "bridge-lib.sh")
	const fakeLib = `bridge_ready() { return 0; }
bridge_post() { printf '%s\n' "$2" >> "$POSTS"; printf '{"output":"username=host\\npassword=from-keychain\\n"}' > "$3"; echo 200; }
`
	writeFile(t, lib, fakeLib)
	src := withCredentialOwners(t, "bin/git-credential-toolbox", readAsset(t, "bin/git-credential-toolbox"), f.owners)
	shim := filepath.Join(f.bin, "git-credential-toolbox")
	writeTestExecutable(t, shim, strings.Replace(src, ". "+bridgeLib, ". "+lib, 1))
	if err := os.Symlink(shim, filepath.Join(f.bin, "git-credential-osxkeychain")); err != nil {
		t.Fatal(err)
	}
	return f
}

// git runs `git credential <verb>` for host with the given system and global
// config, and returns git's stdout.
func (f credentialShimFixture) git(t *testing.T, system, global, verb, host string) string {
	t.Helper()
	sys := filepath.Join(t.TempDir(), "gitconfig")
	glob := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, sys, system)
	writeFile(t, glob, global)
	input := "protocol=https\nhost=" + host + "\n"
	if verb != "fill" {
		input += "username=u\npassword=p\n"
	}
	cmd := exec.Command("git", "credential", verb)
	cmd.Dir = f.dir // outside any repository: a worktree's .git may point off the mount
	cmd.Stdin = strings.NewReader(input + "\n")
	cmd.Env = append(os.Environ(),
		"PATH="+f.bin+":"+os.Getenv("PATH"),
		"POSTS="+f.posts,
		"GIT_CONFIG_SYSTEM="+sys, "GIT_CONFIG_GLOBAL="+glob,
		"GIT_TERMINAL_PROMPT=0", "GIT_CREDENTIAL_BRIDGE=", "GCM_INTERACTIVE=")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil && verb != "fill" {
		t.Fatalf("git credential %s %s: %v\n%s", verb, host, err, stderr.String())
	}
	return string(out)
}

func (f credentialShimFixture) takePosts(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(f.posts)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(f.posts)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// TestCredentialShimStandsBackForACredentialOwnerHost: for a host a forge CLI
// owns, the bridge sees none of git's three operations — whether git reaches
// the shim by its own name or through the host ~/.gitconfig's osxkeychain
// alias — and the CLI's helper answers. Every other host reaches the bridge on
// get, store and erase as before.
func TestCredentialShimStandsBackForACredentialOwnerHost(t *testing.T) {
	f := newCredentialShimFixture(t)
	writeFile(t, f.owners, "github.com\ngitlab.example.internal\n")
	cli := filepath.Join(f.dir, "fake-cli")
	writeTestExecutable(t, cli, "#!/bin/sh\n[ \"$1\" = get ] && printf 'username=x-access-token\\npassword=from-cli\\n'\nexit 0\n")
	system := "[credential]\n\thelper = \"!" + filepath.Join(f.bin, "git-credential-toolbox") + "\"\n" +
		"[credential \"https://github.com\"]\n\thelper = \"!" + cli + "\"\n" +
		"[credential \"https://gitlab.example.internal\"]\n\thelper = \"!" + cli + "\"\n"
	global := "[credential]\n\thelper = osxkeychain\n"

	for _, host := range []string{"github.com", "gitlab.example.internal"} {
		if out := f.git(t, system, global, "fill", host); !strings.Contains(out, "password=from-cli") {
			t.Errorf("%s: fill returned %q, want the owning CLI's token", host, out)
		}
		f.git(t, system, global, "approve", host)
		f.git(t, system, global, "reject", host)
		if posts := f.takePosts(t); posts != nil {
			t.Errorf("%s is owned, but the bridge received %q", host, posts)
		}
	}

	out := f.git(t, system, global, "fill", "forge.example.internal")
	if !strings.Contains(out, "password=from-keychain") {
		t.Errorf("unowned host: fill returned %q, want the bridge's credential", out)
	}
	f.git(t, system, global, "approve", "forge.example.internal")
	f.git(t, system, global, "reject", "forge.example.internal")
	var ops []string
	for _, p := range f.takePosts(t) {
		var req struct{ Op string }
		if err := json.Unmarshal([]byte(p), &req); err != nil {
			t.Fatalf("payload %q: %v", p, err)
		}
		ops = append(ops, req.Op)
	}
	// git hands store and erase to both helpers of the list: the shim's own
	// name and its osxkeychain alias.
	want := "get,store,store,erase,erase"
	if got := strings.Join(ops, ","); got != want {
		t.Errorf("unowned host: bridge ops %q, want %q", got, want)
	}
}

// credentialOwnerInit runs one forge CLI's Init Sequence script with a fake
// CLI and sudo on PATH, real git and flock, and a temp system gitconfig and
// owned-host state. It returns the system gitconfig and the state file.
type credentialOwnerInit struct {
	dir, bin, gitconfig, owners, script string
}

func newCredentialOwnerInit(t *testing.T, script, cli, fakeCLI string) credentialOwnerInit {
	t.Helper()
	requireTools(t, "git", "flock", "jq")
	dir := t.TempDir()
	f := credentialOwnerInit{
		dir:       dir,
		bin:       filepath.Join(dir, "bin"),
		gitconfig: filepath.Join(dir, "gitconfig"),
		owners:    filepath.Join(dir, "credential-owners"),
		script:    filepath.Join(dir, filepath.Base(script)),
	}
	if err := os.Mkdir(f.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestExecutable(t, filepath.Join(f.bin, cli), fakeCLI)
	writeTestExecutable(t, filepath.Join(f.bin, "sudo"), "#!/bin/sh\nexec \"$@\"\n")
	for _, tool := range []string{"git", "flock", "jq"} {
		p, _ := exec.LookPath(tool)
		if err := os.Symlink(p, filepath.Join(f.bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	writeTestExecutable(t, f.script, string(wireAgentTopologyForTest(t, dir, []byte(readAsset(t, script)))))
	// The owned-host record is written by the library the script sources.
	lib := filepath.Join(dir, "agent-topology-lib.sh")
	writeFile(t, lib, withCredentialOwners(t, "bin/agent-topology-lib.sh", readAsset(t, "bin/agent-topology-lib.sh"), f.owners))
	wireBakedSkillsForTest(t, dir, filepath.Join(dir, "baked"))
	return f
}

func (f credentialOwnerInit) run(t *testing.T, env ...string) string {
	t.Helper()
	home := filepath.Join(f.dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/bash", f.script)
	cmd.Dir = f.dir
	cmd.Env = append([]string{"HOME=" + home, "PATH=" + f.bin + ":/usr/bin:/bin", "GIT_CONFIG_SYSTEM=" + f.gitconfig}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run %s: %v\n%s", f.script, err, out)
	}
	return string(out)
}

// helpers lists the per-host credential helpers in the system gitconfig.
func (f credentialOwnerInit) helpers(t *testing.T) []string {
	t.Helper()
	cmd := exec.Command("git", "config", "--system", "--get-regexp", `^credential\..*\.helper$`)
	cmd.Dir = f.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_SYSTEM="+f.gitconfig)
	out, _ := cmd.Output() // exit 1: no match
	if s := strings.TrimSpace(string(out)); s != "" {
		return strings.Split(s, "\n")
	}
	return nil
}

// allHelpers lists every credential helper in the system gitconfig, the
// global one included.
func (f credentialOwnerInit) allHelpers(t *testing.T) []string {
	t.Helper()
	cmd := exec.Command("git", "config", "--system", "--get-regexp", `^credential\.(.*\.)?helper$`)
	cmd.Dir = f.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_SYSTEM="+f.gitconfig)
	out, _ := cmd.Output() // exit 1: no match
	if s := strings.TrimSpace(string(out)); s != "" {
		return strings.Split(s, "\n")
	}
	return nil
}

func (f credentialOwnerInit) owned(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(f.owners)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	if s := strings.TrimSpace(string(b)); s != "" {
		return strings.Split(s, "\n")
	}
	return nil
}

// fakeGh answers `gh auth status --json hosts --jq <expr>` from $GH_HOSTS_JSON
// through real jq, as gh's own --jq does, and plain `gh auth status` from
// $GH_OK.
const fakeGh = `#!/bin/sh
if [ "$1 $2 $3 $4 $5" = "auth status --json hosts --jq" ]; then
    printf '%s' "$GH_HOSTS_JSON" | jq -r "$6"
    exit
fi
[ "$*" = "auth status" ] && [ -n "$GH_OK" ] && exit 0
exit 1
`

// TestGhInitOwnsItsAuthenticatedHosts: every host gh reports as authenticated
// gets gh's helper, by absolute path, and is recorded as owned; a host whose
// active account fails stays on the bridge. A second start changes nothing.
func TestGhInitOwnsItsAuthenticatedHosts(t *testing.T) {
	f := newCredentialOwnerInit(t, "init.d/02-gh.sh", "gh", fakeGh)
	hosts := `GH_HOSTS_JSON={"hosts":{
		"github.com":[{"state":"success","active":true,"host":"github.com"}],
		"ghe.example.internal":[{"state":"success","active":false},{"state":"error","active":true}]}}`
	want := []string{"credential.https://github.com.helper !" + filepath.Join(f.bin, "gh") + " auth git-credential"}
	for range 2 {
		f.run(t, hosts, "GH_OK=")
		if got := f.helpers(t); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("helpers %q, want %q", got, want)
		}
		if got := f.owned(t); strings.Join(got, ",") != "github.com" {
			t.Errorf("owned %q, want [github.com]", got)
		}
	}
}

// TestGhInitOwnsNothingUnauthenticated: no gh login, no helper, no owned host.
func TestGhInitOwnsNothingUnauthenticated(t *testing.T) {
	f := newCredentialOwnerInit(t, "init.d/02-gh.sh", "gh", fakeGh)
	if out := f.run(t, `GH_HOSTS_JSON={"hosts":{}}`, "GH_OK="); !strings.Contains(out, "gh: not configured") {
		t.Errorf("report %q, want gh: not configured", out)
	}
	if got := f.helpers(t); got != nil {
		t.Errorf("helpers %q, want none", got)
	}
	if got := f.owned(t); got != nil {
		t.Errorf("owned %q, want none", got)
	}
}

// TestForgeInitDropsTheHelperOfAHostLoggedOutOf: a restart (ActionStart
// re-runs the entrypoint, which clears the owned-host record) after a logout
// leaves no CLI helper for that host, so it does not keep a helper while
// unowned and fan out to the bridge. Helpers that are not the CLI's are kept.
func TestForgeInitDropsTheHelperOfAHostLoggedOutOf(t *testing.T) {
	foreign := "credential.helper !/usr/local/bin/git-credential-toolbox\n" +
		"credential.https://forge.example.internal.helper !/opt/other-helper"
	for _, tc := range []struct {
		script, cli, fake, host string
		loggedIn, loggedOut     []string
	}{
		{"init.d/02-gh.sh", "gh", fakeGh, "github.com",
			[]string{`GH_HOSTS_JSON={"hosts":{"github.com":[{"state":"success","active":true}]}}`, "GH_OK=1"},
			[]string{`GH_HOSTS_JSON={"hosts":{}}`, "GH_OK="}},
		{"init.d/60-glab.sh", "glab", fakeGlab, "gitlab.com",
			[]string{"GLAB_BROKEN="},
			[]string{"GLAB_BROKEN=gitlab.com"}},
	} {
		t.Run(tc.cli, func(t *testing.T) {
			f := newCredentialOwnerInit(t, tc.script, tc.cli, tc.fake)
			writeTestExecutable(t, filepath.Join(f.bin, "yq"), "#!/bin/sh\necho gitlab.com\n")
			writeFile(t, filepath.Join(f.dir, "home", ".config", "glab-cli", "config.yml"), "hosts: {}\n")
			writeFile(t, f.gitconfig, "[credential]\n\thelper = \"!/usr/local/bin/git-credential-toolbox\"\n"+
				"[credential \"https://forge.example.internal\"]\n\thelper = \"!/opt/other-helper\"\n")
			f.run(t, tc.loggedIn...)
			if got := f.owned(t); strings.Join(got, ",") != tc.host {
				t.Fatalf("logged in: owned %q, want [%s]", got, tc.host)
			}
			_ = os.Remove(f.owners) // the entrypoint's reset
			f.run(t, tc.loggedOut...)
			if got := strings.Join(f.allHelpers(t), "\n"); got != foreign {
				t.Errorf("logged out: helpers\n%s\nwant only\n%s", got, foreign)
			}
			if got := f.owned(t); got != nil {
				t.Errorf("logged out: owned %q, want none", got)
			}
		})
	}
}

// TestForgeInitLeavesAHostItCannotRecordOnTheBridge: a helper whose
// owned-host record fails to land is taken back, so the host stays on the
// bridge instead of keeping an unowned helper that fans out to it.
func TestForgeInitLeavesAHostItCannotRecordOnTheBridge(t *testing.T) {
	f := newCredentialOwnerInit(t, "init.d/02-gh.sh", "gh", fakeGh)
	if err := os.Mkdir(f.owners, 0o755); err != nil { // an unwritable record
		t.Fatal(err)
	}
	out := f.run(t, `GH_HOSTS_JSON={"hosts":{"github.com":[{"state":"success","active":true}]}}`, "GH_OK=1")
	if got := f.helpers(t); got != nil {
		t.Errorf("helpers %q, want none", got)
	}
	if !strings.Contains(out, "github.com stays on the git credential bridge") {
		t.Errorf("report %q, want the github.com failure", out)
	}
}

// fakeGlab answers `glab auth status [--hostname h]`: every host but those in
// $GLAB_BROKEN authenticates.
const fakeGlab = `#!/bin/sh
[ "$1 $2" = "auth status" ] || exit 1
if [ "$3" = --hostname ]; then
    case " $GLAB_BROKEN " in *" $4 "*) exit 1 ;; esac
    exit 0
fi
[ -z "$GLAB_BROKEN" ]
`

// TestGlabInitOwnsItsAuthenticatedHosts: glab records as owned exactly the
// hosts it registers its helper for, and a second start changes nothing.
func TestGlabInitOwnsItsAuthenticatedHosts(t *testing.T) {
	f := newCredentialOwnerInit(t, "init.d/60-glab.sh", "glab", fakeGlab)
	// yq only lists the configured hosts here; the parse is not under test.
	writeTestExecutable(t, filepath.Join(f.bin, "yq"), "#!/bin/sh\nprintf '%s\\n' gitlab.com gitlab.example.internal\n")
	writeFile(t, filepath.Join(f.dir, "home", ".config", "glab-cli", "config.yml"), "hosts: {}\n")
	glab := "!" + filepath.Join(f.bin, "glab") + " auth git-credential"
	for range 2 {
		f.run(t, "GLAB_BROKEN=gitlab.example.internal")
		if got, want := strings.Join(f.helpers(t), "\n"), "credential.https://gitlab.com.helper "+glab; got != want {
			t.Errorf("helpers %q, want %q", got, want)
		}
		if got := f.owned(t); strings.Join(got, ",") != "gitlab.com" {
			t.Errorf("owned %q, want [gitlab.com]", got)
		}
	}
}

// TestEntrypointResetsCredentialOwnersBeforeTheInitSequence: ownership is
// recomputed at every start (ActionStart re-runs the entrypoint), so a CLI
// logged out since the last start owns nothing. The reset sits above the Init
// Sequence, whose scripts record owners in parallel.
func TestEntrypointResetsCredentialOwnersBeforeTheInitSequence(t *testing.T) {
	text := readAsset(t, "entrypoint.sh")
	reset := strings.Index(text, "rm -f "+credentialOwnersPath)
	initSeq := strings.Index(text, `bash "$f"`)
	if reset < 0 || initSeq < 0 || reset > initSeq {
		t.Errorf("entrypoint: owned-host reset at %d, Init Sequence at %d; want the reset of %s first", reset, initSeq, credentialOwnersPath)
	}
}
