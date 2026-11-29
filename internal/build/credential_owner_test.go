package build

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// credentialOwners is the container path where the gh and glab Init Sequence
// scripts record the hosts they own and the bridge credential shim reads them:
// a shim↔init contract no compiler checks, so every test below swaps it for a
// temp file through withCredentialOwners, which fails when an asset lost it.
const credentialOwners = "/etc/toolbox/credential-owners"

func withCredentialOwners(t *testing.T, asset, body, path string) string {
	t.Helper()
	if !strings.Contains(body, credentialOwners) {
		t.Fatalf("%s: does not name %s — the Credential Owner state path drifted", asset, credentialOwners)
	}
	return strings.ReplaceAll(body, credentialOwners, path)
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
