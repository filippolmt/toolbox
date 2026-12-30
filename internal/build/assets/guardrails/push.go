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
	"`git push -u %[1]s HEAD`. If %[2]s was never on %[1]s, or is a new branch that reuses the name, run " +
	"`git branch --unset-upstream <local-branch>` and `git fetch --prune %[1]s`, then push again."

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

// firstGone asks the remote for its branches and returns the first of refs it
// does not have, or "" when it has them all, does not answer, or has no branch
// at all: that is a new repository, which deleted nothing.
func firstGone(ctx context.Context, dir, remote string, refs []string) string {
	list, err := git(ctx, dir, "ls-remote", "--heads", "--", remote)
	if err != nil || list == "" {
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

// repositoryURL splits a git URL, scp-like and local paths included, into its
// scheme, host, port and path, past the user and a trailing .git.
var repositoryURL = regexp.MustCompile(`^(?:([a-z+]+)://)?(?:[^/@]+@)?([^/:]*)(?::([0-9]+)/|[:/])/*(.*?)(?:\.git)?/*$`)

// sameRepository reports whether two URLs name one repository, whatever the
// protocol. Each protocol has a port of its own, so ports count only within one.
func sameRepository(a, b string) bool {
	x, y := repositoryURL.FindStringSubmatch(a), repositoryURL.FindStringSubmatch(b)
	if x == nil || y == nil {
		return a == b
	}
	samePort := x[1] != y[1] || x[3] == y[3]
	return x[2] == y[2] && samePort && x[4] == y[4]
}

// repository is what decides where a push goes: the current branch, the
// configuration, and the local and remote-tracking branches.
type repository struct {
	branch string              // short name of the current branch, "" when HEAD is detached
	config map[string][]string // every value of a key, in git's order
	refs   []string            // every refs/heads/… and refs/remotes/…
}

// readRepository reads the repository at dir, and reports false when it cannot.
func readRepository(ctx context.Context, dir string) (repository, bool) {
	list, err := git(ctx, dir, "config", "--list", "-z")
	if err != nil {
		return repository{}, false
	}
	refs, err := git(ctx, dir, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
	if err != nil {
		return repository{}, false
	}
	config := map[string][]string{}
	for entry := range strings.SplitSeq(list, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		config[key] = append(config[key], value)
	}
	head, _ := git(ctx, dir, "symbolic-ref", "-q", "HEAD") // fails when HEAD is detached
	branch := strings.TrimPrefix(strings.TrimSpace(head), "refs/heads/")
	return repository{branch: branch, config: config, refs: strings.Fields(refs)}, true
}

// setting returns the value git uses for a single-valued key: the last.
func (r repository) setting(key string) string {
	if values := r.config[key]; len(values) > 0 {
		return values[len(values)-1]
	}
	return ""
}

// publishedRefs returns the refs that a push to remote updates and that were
// published there before. A remote that is not a configured name, or that
// remaps what is pushed, has none.
func (r repository) publishedRefs(remote string, refspecs []string, everyBranch bool) []string {
	if r.setting("remote."+remote+".url") == "" || r.config["remote."+remote+".push"] != nil || r.config["remote."+remote+".mirror"] != nil {
		return nil
	}
	pushed := r.destinations(refspecs)
	if everyBranch {
		pushed = r.refs // published keeps the local branches
	}
	var refs []string
	for _, ref := range pushed {
		if r.published(remote, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// published reports whether ref is a branch published on remote before: the
// configured upstream of a local branch, or one that left a remote-tracking
// ref, as a push without -u does.
func (r repository) published(remote, ref string) bool {
	name, isBranch := strings.CutPrefix(ref, "refs/heads/")
	if !isBranch {
		return false
	}
	if tracking := "refs/remotes/" + remote + "/" + name; slices.Contains(r.refs, tracking) && r.tracksBranch(remote, tracking) {
		return true
	}
	return slices.ContainsFunc(r.refs, func(local string) bool {
		branch, ok := strings.CutPrefix(local, "refs/heads/")
		return ok && r.setting("branch."+branch+".remote") == remote && r.setting("branch."+branch+".merge") == ref
	})
}

// tracksBranch reports whether a remote-tracking ref stands for a branch: a
// fetch refspec can also map other refs there, such as pull requests.
func (r repository) tracksBranch(remote, tracking string) bool {
	return !slices.ContainsFunc(r.config["remote."+remote+".fetch"], func(refspec string) bool {
		src, dst, _ := strings.Cut(strings.TrimPrefix(refspec, "+"), ":")
		before, after, glob := strings.Cut(dst, "*")
		matches := tracking == dst || glob && strings.HasPrefix(tracking, before) && strings.HasSuffix(tracking, after)
		return matches && !strings.HasPrefix(src, "refs/heads/")
	})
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
		if remote := r.setting(key); remote != "" {
			return remote
		}
	}
	return "origin"
}

// defaultRef returns the ref a push with no refspec updates, or "" when
// push.default creates none.
func (r repository) defaultRef() string {
	switch r.setting("push.default") {
	case "nothing", "matching":
		return ""
	}
	// simple refuses an upstream of another name, which differs here too.
	return r.namedRef(r.branch)
}

// destination returns the ref a refspec updates, or "" when it deletes one or
// pushes no branch.
func (r repository) destination(refspec string) string {
	src, dst, explicit := strings.Cut(strings.TrimPrefix(refspec, "+"), ":")
	branch := strings.TrimPrefix(src, "refs/heads/")
	switch {
	case explicit && (src == "" || dst == ""):
		return ""
	case explicit:
	case src == "HEAD" || src == "@":
		dst = r.branch
	case slices.Contains(r.refs, "refs/heads/"+branch):
		return r.namedRef(branch)
	default:
		return "" // a tag, or nothing git can push
	}
	if strings.HasPrefix(dst, "refs/") {
		return dst
	}
	return "refs/heads/" + dst
}

// namedRef returns the ref that pushing a branch by its bare name updates:
// push.default=upstream sends it to its upstream, any other to its own name.
func (r repository) namedRef(branch string) string {
	switch r.setting("push.default") {
	case "upstream", "tracking":
		return r.setting("branch." + branch + ".merge")
	}
	return "refs/heads/" + branch
}

// git runs git in dir and returns its output. It cannot prompt: git's own
// prompts and askpass helpers are off, and in a session of its own it has no
// terminal for SSH to ask on. Past the deadline the whole session is killed,
// the transport included.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	// No shell, and the only variable word is a configured remote's name, after
	// --. The directory is the command's, so the programs its git configuration
	// names may run: accepted, with its limits, in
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
