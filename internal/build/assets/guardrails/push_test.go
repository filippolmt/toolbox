package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// pushRepo builds a clone of a local bare repository, on branch "gone": it has
// an upstream the remote has since deleted, the state a merge leaves behind.
// "kept" has one that is still there, "fresh" has none, and the remote "fork"
// is a second bare repository.
func pushRepo(t *testing.T) string {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, value, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, value) // restored after the test
			_ = os.Unsetenv(name)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)

	root := t.TempDir()
	origin, fork, work := filepath.Join(root, "origin.git"), filepath.Join(root, "fork.git"), filepath.Join(root, "work")
	mustGit(t, root, "init", "-q", "--bare", origin)
	mustGit(t, root, "init", "-q", "--bare", fork)
	mustGit(t, root, "init", "-q", "-b", "main", work)
	mustGit(t, work, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x")
	mustGit(t, work, "remote", "add", "origin", origin)
	mustGit(t, work, "remote", "add", "fork", fork)
	for _, branch := range []string{"kept", "fresh", "gone"} {
		mustGit(t, work, "switch", "-q", "-c", branch)
		if branch != "fresh" {
			mustGit(t, work, "push", "-q", "-u", "origin", branch)
		}
	}
	mustGit(t, origin, "update-ref", "-d", "refs/heads/gone")
	return work
}

// inDir hands every case the same working directory, unless it names its own.
func inDir(dir string, cases []guardrailCase) []guardrailCase {
	for i := range cases {
		if cases[i].cwd == "" {
			cases[i].cwd = dir
		}
	}
	return cases
}

// TestBlocksPushToAGoneUpstream: a forge deletes the branch when it merges the
// request, and git push then creates it again and reports success.
func TestBlocksPushToAGoneUpstream(t *testing.T) {
	work := pushRepo(t)
	elsewhere := t.TempDir()
	checkCases(t, inDir(work, []guardrailCase{
		{name: "bare", command: "git push", blocked: true},
		{name: "remote only", command: "git push origin", blocked: true},
		{name: "remote and branch", command: "git push origin gone", blocked: true},
		{name: "set upstream", command: "git push -u origin gone", blocked: true},
		{name: "HEAD", command: "git push origin HEAD", blocked: true},
		{name: "at sign", command: "git push origin @", blocked: true},
		{name: "full ref", command: "git push origin refs/heads/gone", blocked: true},
		{name: "explicit destination", command: "git push origin HEAD:gone", blocked: true},
		{name: "forced refspec", command: "git push origin +fresh:refs/heads/gone", blocked: true},
		{name: "second refspec", command: "git push origin kept gone", blocked: true},
		{name: "force with lease", command: "git push --force-with-lease", blocked: true},
		{name: "option value is not the remote", command: "git push -o ci.skip origin gone", blocked: true},
		{name: "tags beside the branch", command: "git push --tags origin gone", blocked: true},
		{name: "git -C", command: "git -C " + work + " push", cwd: elsewhere, blocked: true},
		{name: "after cd", command: "cd " + work + " && git push", cwd: elsewhere, blocked: true},
		{name: "unrelated option of git", command: "git -c core.quotePath=false push", blocked: true},
		{name: "after a commit", command: `git add x && git commit -m "$(cat msg)" && git push`, blocked: true},
		{name: "inside a substitution", command: "out=$(git push 2>&1)", blocked: true},
		{name: "after a cd inside a substitution", command: "root=$(cd / && pwd); git push", blocked: true},

		{name: "all branches", command: "git push --all", blocked: true},
		{name: "all branches, by alias and remote", command: "git push --branches origin", blocked: true},
		{name: "mirror", command: "git push --mirror origin", blocked: true},
		{name: "after a command that only names checkout", command: "grep -rn checkout . ; git push", blocked: true},
		{name: "behind env", command: "env GIT_EDITOR=true git push", blocked: true},
		{name: "in a case inside a subshell", command: "(cd " + work + "; case a in b|c) ls;; a) git push;; esac)", cwd: elsewhere, blocked: true},
		{name: "in a case with whole patterns", command: "(cd " + work + "; case a in (a) git push;; esac)", cwd: elsewhere, blocked: true},
		{name: "after a fetch", command: "git fetch origin && git push", blocked: true},
		{name: "after reading the remotes", command: "git remote -v && git push", blocked: true},
		{name: "after reading push configuration", command: "git config --get remote.origin.url; git push", blocked: true},
		{name: "after reading push configuration, bare", command: "git config remote.origin.url; git push", blocked: true},
		{name: "git -C behind env -S", command: "env -S git -C . push", blocked: true},
		{name: "after unrelated configuration", command: "git config user.name x && git push", blocked: true},
		{name: "after listing branches", command: "git branch -vv && git push", blocked: true},
		{name: "after a cd in a subshell", command: "(cd / && ls) && git push", blocked: true},
		{name: "after a cd in a child shell", command: "bash -c 'cd / && ls'; git push", blocked: true},
		{name: "in a subshell", command: "(cd " + work + " && git push)", cwd: elsewhere, blocked: true},

		{name: "another branch", command: "git push origin kept"},
		{name: "another branch name", command: "git push origin HEAD:feat/other"},
		{name: "another remote", command: "git push fork gone"},
		{name: "remote by URL", command: "git push ../origin.git gone"},
		{name: "remote in an option", command: "git push --repo=fork"},
		{name: "delete", command: "git push --delete origin gone"},
		{name: "delete, short", command: "git push -d origin gone"},
		{name: "delete by refspec", command: "git push origin :gone"},
		{name: "tags only", command: "git push --tags"},
		{name: "tags only, remote named", command: "git push origin --tags"},
		{name: "one tag", command: "git push origin tag gone"},
		{name: "dry run", command: "git push --dry-run"},
		{name: "dry run, short", command: "git push -n"},
		{name: "all branches to a remote that never had them", command: "git push --all fork"},
		{name: "mirror to a remote that never had them", command: "git push fork --mirror"},
		{name: "the way out in one line", command: "git switch -c new origin/main && git cherry-pick abc && git push -u origin HEAD"},
		{name: "after checkout", command: "git checkout -b new; git push -u origin HEAD"},
		{name: "after a switch inside bash -c", command: `bash -c "git switch new" && git push`},
		{name: "after renaming the branch", command: "git branch -m new && git push -u origin HEAD"},
		{name: "after renaming the branch, in a cluster", command: "git branch -qm new && git push -u origin HEAD"},
		{name: "after dropping the upstream", command: "git branch --unset-upstream && git push -u origin HEAD"},
		{name: "after a pruning fetch", command: "git fetch --prune origin && git push -u origin HEAD"},
		{name: "after a pruning fetch, short", command: "git fetch -qp && git push -u origin HEAD"},
		{name: "after pruning the remote", command: "git remote prune origin; git push -u origin HEAD"},
		{name: "after moving the remote", command: "git remote set-url origin /elsewhere && git push origin HEAD"},
		{name: "after push configuration", command: "git config remote.pushDefault fork && git push"},
		{name: "after deleting the branch", command: "git branch -D gone && git push --all"},
		{name: "after stash branch", command: "git stash branch new stash@{0} && git push -u origin HEAD"},
		{name: "after another tool's checkout", command: "gh pr checkout 5 && git push"},
		{name: "after a subshell in this repository", command: "(cd " + work + " && ls); git push", cwd: elsewhere},
		{name: "in a substitution of a line that switches", command: "git switch -c new && out=$(git push -u origin HEAD 2>&1)"},
		{name: "in a substitution of a line that changes directory", command: "cd /elsewhere && out=$(git push 2>&1)"},
		{name: "after cd to an untracked directory", command: "cd " + work + " && cd - && git push", cwd: elsewhere},
		{name: "after popd", command: "pushd " + work + " && popd && git push", cwd: elsewhere},
		{name: "another repository by --git-dir", command: "git --git-dir=/elsewhere/.git push"},
		{name: "another repository by GIT_DIR", command: "GIT_DIR=/elsewhere/.git git push"},
		{name: "push configuration on the command line", command: "git -c remote.pushDefault=fork push"},
		{name: "another repository through env", command: "env GIT_DIR=/elsewhere/.git git push"},
		{name: "another repository through env -S", command: "env -S 'GIT_DIR=/elsewhere/.git git push'"},
		{name: "another directory through env before -S", command: "env -C /elsewhere -S 'git push'"},
		{name: "another directory through env", command: "env -C /elsewhere git push"},
		{name: "another directory through sudo", command: "sudo --chdir=/elsewhere git push"},
		{name: "another directory through env around a shell", command: "env -C /elsewhere bash -c 'git push'"},
		{name: "after a case inside a subshell", command: "(cd " + work + "; case a in a) ls;; esac); git push", cwd: elsewhere},
		{name: "push configuration in the environment", command: "GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=remote.pushDefault GIT_CONFIG_VALUE_0=fork git push"},
		{name: "destination the hook cannot expand", command: "git push origin $(git branch --show-current)"},
		{name: "outside a repository", command: "git push", cwd: elsewhere},
	}))
}

// TestPushFollowsTheCurrentBranchAndConfiguration: the destination of a push is
// the repository's state and configuration as much as its arguments.
func TestPushFollowsTheCurrentBranchAndConfiguration(t *testing.T) {
	for _, c := range []struct {
		name    string
		setup   []string // git arguments, one command each
		command string
		blocked bool
	}{
		{"upstream still there", []string{"switch kept"}, "git push", false},
		{"first push of a branch with no upstream", []string{"switch fresh"}, "git push -u origin fresh", false},
		{"detached HEAD", []string{"switch --detach"}, "git push origin HEAD", false},
		{"detached HEAD to a deleted branch", []string{"switch --detach"}, "git push origin HEAD:gone", true},
		{"detached HEAD, all branches", []string{"switch --detach"}, "git push --all origin", true},
		{"deleted branch named from another one", []string{"switch kept"}, "git push origin gone", true},
		{"deleted branch named from another one, pruned", []string{"switch kept", "fetch -q --prune"}, "git push origin gone", true},
		{"tag with the name of a deleted branch", []string{"switch kept", "branch -D gone", "tag gone"}, "git push origin gone", false},
		{"never published branch named from another one", []string{"switch kept"}, "git push origin fresh", false},
		{"pull request ref under the remote's name", []string{"switch -c pr/12", "update-ref refs/remotes/origin/pr/12 HEAD",
			"config --add remote.origin.fetch +refs/pull/*/head:refs/remotes/origin/pr/*"}, "git push -u origin HEAD", false},
		{"upstream not fetched since it went", []string{"update-ref refs/remotes/origin/gone HEAD"}, "git push", true},
		{"after a pruning fetch", []string{"fetch -q --prune"}, "git push", true},
		{"branch of another name", []string{"branch -m work"}, "git push", false},
		{"branch of another name, upstream mode", []string{"branch -m work", "config push.default upstream"}, "git push", true},
		{"branch of another name, named in upstream mode", []string{"branch -m work", "config push.default upstream"}, "git push origin work", true},
		{"HEAD ignores upstream mode", []string{"branch -m work", "config push.default upstream"}, "git push origin HEAD", false},
		{"matching creates nothing", []string{"config push.default matching"}, "git push", false},
		{"branch pushes to another remote", []string{"config branch.gone.pushRemote fork"}, "git push", false},
		{"every branch pushes to another remote", []string{"config remote.pushDefault fork"}, "git push", false},
		{"named remote wins over pushDefault", []string{"config remote.pushDefault fork"}, "git push origin gone", true},
		{"configured refspecs", []string{"config remote.origin.push refs/heads/*:refs/heads/u/*"}, "git push", false},
		{"push URL of another repository", []string{"config remote.origin.pushurl ../fork.git"}, "git push", false},
		{"push URL rewritten to another repository", []string{"config remote.origin.url ../origin.git", "config url.../fork.pushInsteadOf ../origin"}, "git push", false},
		{"push URL of the same repository", []string{"config remote.origin.url ../origin.git", "config remote.origin.pushurl ../origin"}, "git push", true},
		{"published without -u", []string{"branch --unset-upstream"}, "git push origin HEAD", true},
		{"published without -u, tracking the default branch", []string{"branch -u origin/kept"}, "git push origin gone", true},
		{"published without -u, still there", []string{"switch kept", "branch --unset-upstream"}, "git push origin HEAD", false},
		{"published without -u, pruned", []string{"branch --unset-upstream", "fetch -q --prune"}, "git push origin HEAD", false},
		{"published without -u, pushed elsewhere", []string{"branch --unset-upstream"}, "git push fork HEAD", false},
		{"all branches from another one", []string{"switch kept"}, "git push --all", true},
		{"all branches, none gone", []string{"switch kept", "branch -D gone"}, "git push --all origin", false},
		{"remote that cannot be read", []string{"config remote.origin.url /nonexistent.git"}, "git push", false},
		{"upstream remote given as a URL", []string{"config branch.gone.remote ../origin.git"}, "git push", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			work := pushRepo(t)
			for _, s := range c.setup {
				mustGit(t, work, strings.Fields(s)...)
			}
			checkCases(t, []guardrailCase{{name: c.command, command: c.command, cwd: work, blocked: c.blocked}})
		})
	}
}

// TestFirstPushToAnEmptyRemotePasses: cloning an empty repository configures
// the upstream of a branch the remote never had.
func TestFirstPushToAnEmptyRemotePasses(t *testing.T) {
	work := pushRepo(t)
	origin := filepath.Join(filepath.Dir(work), "origin.git")
	mustGit(t, origin, "update-ref", "-d", "refs/heads/kept")
	checkCases(t, inDir(work, []guardrailCase{
		{name: "bare", command: "git push"},
		{name: "set upstream", command: "git push -u origin gone"},
		{name: "all branches", command: "git push --all origin"},
	}))
}

// sshRemote points origin at an SSH URL whose transport is script, configured
// in the repository as core.sshCommand. The script gets the host as $1 and the
// remote command as $2; $ORIGIN is the bare repository.
func sshRemote(t *testing.T, work, script string) {
	t.Helper()
	origin := filepath.Join(filepath.Dir(work), "origin.git")
	ssh := filepath.Join(t.TempDir(), "transport")
	body := "#!/bin/sh\nORIGIN='" + origin + "'\n" + script + "\n"
	if err := os.WriteFile(ssh, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, work, "config", "remote.origin.url", "ssh://host"+origin)
	mustGit(t, work, "config", "core.sshCommand", ssh)
	mustGit(t, work, "config", "ssh.variant", "simple")
}

// TestPushLookupTakesNothingFromTheCommandLine: the lookup runs before the
// developer approves the command, so no program the agent names there may run.
// It cannot prompt either.
func TestPushLookupTakesNothingFromTheCommandLine(t *testing.T) {
	work := pushRepo(t)
	dir := t.TempDir()
	marker, seen := filepath.Join(dir, "ran"), filepath.Join(dir, "env")
	planted := filepath.Join(dir, "planted")
	if err := os.WriteFile(planted, []byte("#!/bin/sh\ntouch '"+marker+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sshRemote(t, work, `echo "$GIT_TERMINAL_PROMPT|$GIT_ASKPASS|$SSH_ASKPASS_REQUIRE" >'`+seen+`'; exec git-upload-pack "$ORIGIN"`)
	t.Setenv("GIT_ASKPASS", planted)
	checkCases(t, inDir(work, []guardrailCase{
		{name: "-c option", command: "git -c core.sshCommand=" + planted + " push", blocked: true},
		{name: "environment", command: "GIT_SSH_COMMAND=" + planted + " git push", blocked: true},
		{name: "receive-pack", command: "git push --receive-pack=" + planted + " origin gone", blocked: true},
		{name: "URL", command: "git push ext::" + planted + " gone"},
	}))
	if _, err := os.Stat(marker); err == nil {
		t.Error("the lookup ran a program named on the command line")
	}
	if got, _ := os.ReadFile(seen); string(got) != "0||never\n" {
		t.Errorf("transport saw prompt settings %q, want them off", got)
	}
}

// TestPushLookupStaysWithinItsBudget: a remote that does not answer must not
// hold up the push for longer than the budget, however many pushes the line
// holds. The transport does not outlive it.
func TestPushLookupStaysWithinItsBudget(t *testing.T) {
	work := pushRepo(t)
	pid := filepath.Join(t.TempDir(), "pid")
	sshRemote(t, work, "echo $$ >'"+pid+"'; exec sleep 60")
	start := time.Now()
	checkCases(t, []guardrailCase{{name: "silent remote", command: "git push; git push; git push", cwd: work}})
	if took := time.Since(start); took > 2*lookupBudget {
		t.Errorf("the hook took %s, want about %s", took, lookupBudget)
	}
	b, err := os.ReadFile(pid)
	if err != nil {
		t.Fatalf("the transport never ran: %v", err)
	}
	// SIGKILL is sent, not awaited: the kernel may still be tearing the process
	// down when the hook returns.
	proc := "/proc/" + strings.TrimSpace(string(b)) + "/stat"
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		stat, err := os.ReadFile(proc)
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the transport is still running: %s", stat)
		}
	}
}

// TestSameRepository: a remote is often fetched over HTTPS and pushed over SSH;
// the two URLs name one repository.
func TestSameRepository(t *testing.T) {
	for _, c := range []struct {
		fetch, push string
		want        bool
	}{
		{"https://example.com/team/app.git", "git@example.com:team/app.git", true},
		{"https://user@example.com/team/app", "ssh://git@example.com:2222/team/app.git", true},
		{"/srv/app.git", "/srv/app", true},
		{"https://example.com/team/app.git", "git@example.com:me/app.git", false},
		{"https://example.com/team/app.git", "https://example.org/team/app.git", false},
		{"/srv/app.git", "/srv/fork.git", false},
		{"http://localhost:3000/a/b.git", "http://localhost:4000/a/b.git", false},
	} {
		if got := sameRepository(c.fetch, c.push); got != c.want {
			t.Errorf("sameRepository(%q, %q) = %v, want %v", c.fetch, c.push, got, c.want)
		}
	}
}
