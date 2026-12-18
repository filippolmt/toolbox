package build

import (
	"regexp"
	"strings"
	"testing"
)

// TestInitDWiresPiEverywhereItWiresCodex pins the third agent into the init.d
// member that wires agents but has no test of its own. herdr's half lives in
// TestHerdrInitWiresPi; this covers atuin.
//
// The failure it exists to catch is silent by construction. pi is a first-class
// agent — internal/catalog bundles it, config.SupportedAgents declares it
// one — and none of that makes atuin's history
// capture see it. Drop this block and pi still launches, still resumes, and
// quietly runs unwired.
//
// The gate is the ~/.pi bind mount, never ~/.pi/agent: pi creates that itself
// on first run whether or not the state is mounted, so a hook installed behind
// the wrong gate is thrown away by the next `toolbox stop` — and in atuin's
// case the marker recording the install, which lives in the state volume,
// outlives it, so the retry never fires.
func TestInitDWiresPiEverywhereItWiresCodex(t *testing.T) {
	const piInstall = "atuin setup --only --agent-history --agents pi"

	for _, tc := range []struct {
		script string
		wants  []string
	}{
		{
			script: "assets/init.d/65-atuin.sh",
			wants: []string{
				`_pi_marker="$_atuin_hooks_dir/pi-${_atuin_key}"`,
				`[ ! -f "$_pi_marker" ] && toolbox_agent_available pi && toolbox_agent_persistent pi`,
				piInstall,
			},
		},
	} {
		b, err := Assets.ReadFile(tc.script)
		if err != nil {
			t.Fatalf("read %s: %v", tc.script, err)
		}
		s := string(b)
		for _, want := range tc.wants {
			if !strings.Contains(s, want) {
				t.Errorf("%s is missing %q", tc.script, want)
			}
		}
		// No lock. Each agent gets its own file under ~/.pi/agent/extensions/,
		// so there is no shared writer to serialise.
		for _, line := range locksAroundInstall(s, piInstall) {
			t.Errorf("%s locks the pi install; it writes no shared file: %s", tc.script, line)
		}
	}
}

// TestLocksAroundInstallSeesEveryLockForm holds the scan behind the no-lock
// check to each way a lock can wrap the install, so it cannot pass by seeing
// nothing.
func TestLocksAroundInstallSeesEveryLockForm(t *testing.T) {
	const install = "atuin setup --agents pi"
	for _, tc := range []struct {
		name, script, want string
	}{
		{"no lock", "# pi: no lock needed\nif " + install + "; then\n    : > m\nfi\n", ""},
		{"flock in a trailing comment", "if " + install + "; then  # no flock: own file\nfi\n", ""},
		{"lock in another paragraph", "toolbox_with_x_lock rm -f a\n\nif " + install + "; then\nfi\n", ""},
		{"helper on the line", "if toolbox_with_x_lock " + install + "; then\nfi\n", "if toolbox_with_x_lock " + install + "; then"},
		{"flock on the line", "flock 200 " + install + "\n", "flock 200 " + install},
		{"flock on the line before", "flock 9\n" + install + "\n", "flock 9"},
		{"subshell lock across a comment line", "(\n    flock 9\n    # pi\n    " + install + "\n) 9>f\n", "flock 9"},
		{"helper around a multi-line sh -c", "toolbox_with_x_lock sh -c '\n    # pi\n    " + install + "'\n", "toolbox_with_x_lock sh -c '"},
		{"helper around a wrapping function", "_pi() {\n    " + install + "\n}\n\nif toolbox_with_x_lock _pi; then\nfi\n", "if toolbox_with_x_lock _pi; then"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(locksAroundInstall(tc.script, install), "\n")
			if got != tc.want {
				t.Errorf("locksAroundInstall = %q, want %q", got, tc.want)
			}
		})
	}
}

var (
	lockCall     = regexp.MustCompile(`\btoolbox_with_\w+_lock\b|\bflock\b`)
	shellComment = regexp.MustCompile(`(^|\s)#.*$`)
	paragraphGap = regexp.MustCompile(`\n[ \t]*\n`)
	shellFuncDef = regexp.MustCompile(`^\s*(?:function\s+)?(\w+)\s*\(\)`)
)

// locksAroundInstall returns, trimmed and comments aside, each line of script
// that takes a lock around install: in a blank-line-delimited paragraph that
// runs it, or on a line calling a function such a paragraph defines.
// shortcut: a lock held from a paragraph of its own (`exec 9>f; flock 9` at the
// top of the script) is not seen; widen to the whole script if one appears.
func locksAroundInstall(script, install string) []string {
	var code []string
	for _, l := range strings.Split(script, "\n") {
		code = append(code, shellComment.ReplaceAllString(l, ""))
	}
	var scope []string
	for _, para := range paragraphGap.Split(script, -1) {
		var lines []string
		for _, l := range strings.Split(para, "\n") {
			lines = append(lines, shellComment.ReplaceAllString(l, ""))
		}
		if !strings.Contains(strings.Join(lines, "\n"), install) {
			continue
		}
		scope = append(scope, lines...)
		for _, l := range lines {
			m := shellFuncDef.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			call := regexp.MustCompile(`\b` + regexp.QuoteMeta(m[1]) + `\b`)
			for _, c := range code {
				if call.MatchString(c) && !shellFuncDef.MatchString(c) {
					scope = append(scope, c)
				}
			}
		}
	}
	var locks []string
	for _, l := range scope {
		if lockCall.MatchString(l) {
			locks = append(locks, strings.TrimSpace(l))
		}
	}
	return locks
}
