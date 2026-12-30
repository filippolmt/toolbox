package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

const goneBranch = "Blocked: %[1]s has deleted %[2]s, and this push would create it again, with commits no open request " +
	"carries: its request was probably merged. Start a new branch from the updated default branch and move the commits " +
	"there: `git fetch %[1]s`, `git switch -c <new-branch> %[1]s/<default-branch>`, `git cherry-pick <sha>`, then " +
	"`git push -u %[1]s HEAD`. If %[2]s is a new branch that only reuses the name, `git fetch --prune %[1]s` forgets the old one."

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

// checkPush blocks a push that would create again a branch that was published
// on the remote and that the remote has since deleted. Whatever it cannot
// determine lets the push through, and the remote is asked last.
func checkPush(call gitCall) string {
	if call.unsettled || !keepsRepository(call.globals) {
		return ""
	}
	g := pushOptions.parse(call.args)
	if g.flags["delete"] || g.flags["dry-run"] || g.flags["help"] {
		return ""
	}
	everyBranch := g.flags["all"] || g.flags["branches"] || g.flags["mirror"]
	operands := g.operands()
	switch {
	case g.flags["repo"] && len(operands) == 0:
		return "" // the parser does not keep the option's value
	case g.flags["tags"] && len(operands) < 2:
		return "" // tags only
	}

	ctx, cancel := context.WithDeadline(context.Background(), call.deadline)
	defer cancel()
	repo, ok := readRepository(ctx, call.cwd)
	if !ok {
		return ""
	}
	remote := repo.defaultRemote()
	if len(operands) > 0 {
		remote, operands = operands[0], operands[1:]
	}
	refs := repo.publishedRefs(remote, operands, everyBranch)
	if len(refs) == 0 || !pushesWhereItFetches(ctx, call.cwd, remote) {
		return ""
	}
	if gone := firstGone(ctx, call.cwd, remote, refs); gone != "" {
		return fmt.Sprintf(goneBranch, remote, strings.TrimPrefix(gone, "refs/heads/"))
	}
	return ""
}

// firstGone asks the remote for refs and returns the first it does not have,
// or "" when it has them all or does not answer.
func firstGone(ctx context.Context, dir, remote string, refs []string) string {
	list, err := git(ctx, dir, append([]string{"ls-remote", "--heads", "--", remote}, refs...)...)
	if err != nil {
		return ""
	}
	present := map[string]bool{}
	for line := range strings.Lines(list) {
		_, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		present[ref] = true
	}
	for _, ref := range refs {
		if !present[ref] {
			return ref
		}
	}
	return ""
}

// pushesWhereItFetches reports whether the remote's push URLs, pushurl and
// pushInsteadOf applied, reach the repository that the lookup asks.
func pushesWhereItFetches(ctx context.Context, dir, remote string) bool {
	fetch, err := git(ctx, dir, "remote", "get-url", "--", remote)
	if err != nil {
		return false
	}
	push, err := git(ctx, dir, "remote", "get-url", "--push", "--all", "--", remote)
	if err != nil {
		return false
	}
	for url := range strings.Lines(push) {
		if !sameRepository(strings.TrimSpace(fetch), strings.TrimSpace(url)) {
			return false
		}
	}
	return true
}

// repositoryURL splits a git URL, scp-like and local paths included, into its
// host and path, past the scheme, the user, the port and a trailing .git.
var repositoryURL = regexp.MustCompile(`^(?:[a-z+]+://)?(?:[^/@]+@)?([^/:]*)(?::[0-9]+/|[:/])/*(.*?)(?:\.git)?/*$`)

// sameRepository reports whether two URLs name one repository, whatever the
// protocol.
func sameRepository(a, b string) bool {
	x, y := repositoryURL.FindStringSubmatch(a), repositoryURL.FindStringSubmatch(b)
	if x == nil || y == nil {
		return a == b
	}
	return x[1] == y[1] && x[2] == y[2]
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

// repository is what decides where a push goes: the current branch, the
// configuration, and the local and remote-tracking branches.
type repository struct {
	branch string // short name of the current branch
	config map[string]string
	refs   []string // every refs/heads/… and refs/remotes/…
}

// readRepository reads the repository at dir, and reports false when it
// cannot or when no branch is checked out.
func readRepository(ctx context.Context, dir string) (repository, bool) {
	head, err := git(ctx, dir, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return repository{}, false
	}
	list, err := git(ctx, dir, "config", "--list", "-z")
	if err != nil {
		return repository{}, false
	}
	refs, err := git(ctx, dir, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
	if err != nil {
		return repository{}, false
	}
	config := map[string]string{}
	for entry := range strings.SplitSeq(list, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		config[key] = value
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(head), "refs/heads/")
	return repository{branch: branch, config: config, refs: strings.Fields(refs)}, ok
}

// publishedRefs returns the refs that a push to remote updates and where the
// branch it pushes was published before: the current branch, or every local
// one. A remote that is not a configured name, or that remaps what is pushed,
// has none.
func (r repository) publishedRefs(remote string, refspecs []string, everyBranch bool) []string {
	_, refspecsConfigured := r.config["remote."+remote+".push"]
	_, mirror := r.config["remote."+remote+".mirror"]
	if r.config["remote."+remote+".url"] == "" || refspecsConfigured || mirror {
		return nil
	}
	var refs []string
	if everyBranch {
		for _, ref := range r.refs {
			if branch, local := strings.CutPrefix(ref, "refs/heads/"); local && r.published(branch, remote, ref) {
				refs = append(refs, ref)
			}
		}
		return refs
	}
	for _, ref := range r.destinations(refspecs) {
		if r.published(r.branch, remote, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// published reports whether branch was published as ref on remote: ref is its
// configured upstream, or has the branch's name and left a remote-tracking
// ref, as a push without -u does.
func (r repository) published(branch, remote, ref string) bool {
	if !strings.HasPrefix(ref, "refs/heads/") {
		return false
	}
	if r.config["branch."+branch+".remote"] == remote && r.config["branch."+branch+".merge"] == ref {
		return true
	}
	return ref == "refs/heads/"+branch && slices.Contains(r.refs, "refs/remotes/"+remote+"/"+branch)
}

// destinations returns the refs a push with these refspecs updates.
func (r repository) destinations(refspecs []string) []string {
	if len(refspecs) == 0 {
		return []string{r.defaultRef()}
	}
	var refs []string
	for k := 0; k < len(refspecs); k++ {
		if refspecs[k] == "tag" {
			k++ // `tag <name>` pushes refs/tags/<name>
			continue
		}
		refs = append(refs, r.destination(refspecs[k]))
	}
	return refs
}

func (r repository) defaultRemote() string {
	for _, key := range []string{"branch." + r.branch + ".pushremote", "remote.pushdefault", "branch." + r.branch + ".remote"} {
		if remote := r.config[key]; remote != "" {
			return remote
		}
	}
	return "origin"
}

// defaultRef returns the ref a push with no refspec updates, or "" when
// push.default creates none.
func (r repository) defaultRef() string {
	switch r.config["push.default"] {
	case "nothing", "matching":
		return ""
	}
	// simple refuses an upstream of another name, which differs here too.
	return r.namedRef()
}

// destination returns the ref a refspec updates, or "" when it deletes one.
func (r repository) destination(refspec string) string {
	src, dst, explicit := strings.Cut(strings.TrimPrefix(refspec, "+"), ":")
	switch {
	case explicit && (src == "" || dst == ""):
		return ""
	case explicit:
	case src == "HEAD" || src == "@":
		dst = r.branch
	case strings.TrimPrefix(src, "refs/heads/") == r.branch:
		return r.namedRef()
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
func (r repository) namedRef() string {
	switch r.config["push.default"] {
	case "upstream", "tracking":
		return r.config["branch."+r.branch+".merge"]
	}
	return "refs/heads/" + r.branch
}

// git runs git in dir and returns its output. It cannot prompt: git's own
// prompts and askpass helpers are off, and in a session of its own it has no
// terminal for SSH to ask on. Past the deadline the whole session is killed,
// the transport included.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	// No shell, and the variable words are a configured remote's name and refs of
	// branches published on it, after --. The directory is the command's, so the programs its git
	// configuration names may run: accepted, with its limits, in
	// docs/internals/image-build.md#the-push-lookr.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "credential.interactive=false"}, args...)...) //nolint:gosec // G204: see above
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	return string(out), err
}
