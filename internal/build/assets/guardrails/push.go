package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const goneUpstream = "Blocked: %[1]s no longer has %[2]s, the upstream of this branch: its request was probably merged and the " +
	"branch deleted. This push would create it again, with commits no open request carries. Start a new branch from the " +
	"updated default branch and move the commits there: `git fetch %[1]s`, `git switch -c <new-branch> %[1]s/<default-branch>`, " +
	"`git cherry-pick <sha>`, then `git push -u %[1]s HEAD`."

// lookupBudget bounds everything the push checks of one hook call run,
// however many pushes the line holds. It stays below the timeout that
// agent-guardrails.ts puts on the hook.
const lookupBudget = 2 * time.Second

var pushOptions = gitOptions{
	long: []string{"verbose", "quiet", "repo", "all", "branches", "mirror", "delete", "tags", "dry-run", "porcelain",
		"force", "force-with-lease", "force-if-includes", "recurse-submodules", "thin", "receive-pack", "exec",
		"set-upstream", "progress", "prune", "no-verify", "verify", "follow-tags", "signed", "atomic", "push-option",
		"ipv4", "ipv6", "help"},
	short: map[rune]string{'v': "verbose", 'q': "quiet", 'd': "delete", 'n': "dry-run", 'f': "force",
		'u': "set-upstream", 'o': "push-option", '4': "ipv4", '6': "ipv6", 'h': "help"},
	value:    set("repo", "recurse-submodules", "receive-pack", "exec", "push-option"),
	optional: set("force-with-lease", "signed"),
}

// checkPush blocks a push that would create the current branch's configured
// upstream again after the remote deleted it. Whatever it cannot determine
// lets the push through, and the remote is asked last.
func checkPush(call gitCall) string {
	if call.unsettled || !keepsRepository(call.globals) {
		return ""
	}
	g := pushOptions.parse(call.args)
	for _, passes := range []string{"delete", "dry-run", "all", "branches", "mirror", "help"} {
		if g.flags[passes] {
			return ""
		}
	}
	operands := g.operands()
	switch {
	case g.flags["repo"] && len(operands) == 0:
		return "" // the parser does not keep the option's value
	case g.flags["tags"] && len(operands) < 2:
		return "" // tags only
	}

	ctx, cancel := context.WithDeadline(context.Background(), call.deadline)
	defer cancel()
	up, ok := readUpstream(ctx, call.cwd)
	if !ok || !up.isDestination(operands) {
		return ""
	}
	// Exit 2 is the remote answering that it has no such ref.
	_, err := git(ctx, call.cwd, "ls-remote", "--exit-code", "--heads", "--", up.remote, up.ref)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		return fmt.Sprintf(goneUpstream, up.remote, strings.TrimPrefix(up.ref, "refs/heads/"))
	}
	return ""
}

// keepsRepository reports whether git's global options leave it on the
// repository and the push configuration that the lookup reads.
func keepsRepository(globals []string) bool {
	for k := 0; k < len(globals); k++ {
		name, _, _ := strings.Cut(globals[k], "=")
		switch name {
		case "--git-dir", "--bare", "--namespace", "--config-env":
			return false
		}
		if !gitGlobalValue[globals[k]] {
			continue
		}
		k++
		if name != "-c" || k >= len(globals) {
			continue
		}
		switch section, _, _ := strings.Cut(strings.ToLower(globals[k]), "."); section {
		case "push", "remote", "branch", "url":
			return false
		}
	}
	return true
}

// upstream is the current branch, its configured upstream and the settings
// that decide where a push of it goes.
type upstream struct {
	branch string // short name of the current branch
	remote string // the upstream's remote, a configured name
	ref    string // the upstream's ref on that remote, refs/heads/…
	config map[string]string
}

// readUpstream reads the upstream of the branch checked out in dir, and
// reports false when there is none to compare a push with.
func readUpstream(ctx context.Context, dir string) (upstream, bool) {
	head, err := git(ctx, dir, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return upstream{}, false
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(head), "refs/heads/")
	if !ok {
		return upstream{}, false
	}
	list, err := git(ctx, dir, "config", "--list", "-z")
	if err != nil {
		return upstream{}, false
	}
	config := map[string]string{}
	for entry := range strings.SplitSeq(list, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		config[key] = value
	}
	up := upstream{branch: branch, remote: config["branch."+branch+".remote"], ref: config["branch."+branch+".merge"], config: config}
	// A remote with no URL of its own is "." or a bare URL, not a name.
	return up, config["remote."+up.remote+".url"] != "" && strings.HasPrefix(up.ref, "refs/heads/")
}

// isDestination reports whether a push with these operands, a remote and
// refspecs, updates the upstream.
func (up upstream) isDestination(operands []string) bool {
	// These remap what is pushed, or where: the lookup asks the fetch URL.
	for _, key := range []string{"push", "mirror", "pushurl"} {
		if _, configured := up.config["remote."+up.remote+"."+key]; configured {
			return false
		}
	}
	if len(operands) == 0 {
		return up.defaultRemote() == up.remote && up.defaultRef() == up.ref
	}
	if operands[0] != up.remote {
		return false
	}
	refspecs := operands[1:]
	if len(refspecs) == 0 {
		return up.defaultRef() == up.ref
	}
	for k := 0; k < len(refspecs); k++ {
		if refspecs[k] == "tag" {
			k++ // `tag <name>` pushes refs/tags/<name>
			continue
		}
		if up.destination(refspecs[k]) == up.ref {
			return true
		}
	}
	return false
}

func (up upstream) defaultRemote() string {
	for _, key := range []string{"branch." + up.branch + ".pushremote", "remote.pushdefault"} {
		if remote := up.config[key]; remote != "" {
			return remote
		}
	}
	return up.remote
}

// defaultRef returns the ref a push with no refspec updates, or "" when
// push.default creates none.
func (up upstream) defaultRef() string {
	switch up.config["push.default"] {
	case "nothing", "matching":
		return ""
	}
	// simple refuses an upstream of another name, which differs here too.
	return up.namedRef()
}

// destination returns the ref a refspec updates, or "" when it deletes one.
func (up upstream) destination(refspec string) string {
	src, dst, explicit := strings.Cut(strings.TrimPrefix(refspec, "+"), ":")
	switch {
	case explicit && (src == "" || dst == ""):
		return ""
	case explicit:
	case src == "HEAD" || src == "@":
		dst = up.branch
	case strings.TrimPrefix(src, "refs/heads/") == up.branch:
		return up.namedRef()
	default:
		dst = src
	}
	if strings.HasPrefix(dst, "refs/") {
		return dst
	}
	return "refs/heads/" + dst
}

// namedRef returns the ref that pushing the branch by its bare name updates:
// push.default=upstream sends it to its upstream, any other to its own name.
func (up upstream) namedRef() string {
	switch up.config["push.default"] {
	case "upstream", "tracking":
		return up.ref
	}
	return "refs/heads/" + up.branch
}

// git runs git in dir and returns its output. It cannot prompt: git's own
// prompts and askpass helpers are off, and in a session of its own it has no
// terminal for SSH to ask on. Past the deadline the whole session is killed,
// the transport included.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	// No shell, and the only variable words are the configured upstream remote and
	// ref, after --. The directory is the command's, so the programs its git
	// configuration names may run: accepted, with its limits, in
	// docs/internals/image-build.md#the-push-lookup.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "credential.interactive=false"}, args...)...) //nolint:gosec // G204: see above
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	return string(out), err
}
