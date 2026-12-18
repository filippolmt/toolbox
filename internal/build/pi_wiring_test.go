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
		for _, line := range piInstallStatement(s, piInstall) {
			if lockCall.MatchString(line) {
				t.Errorf("%s locks the pi install; it writes no shared file: %s", tc.script, strings.TrimSpace(line))
			}
		}
	}
}

var (
	lockCall     = regexp.MustCompile(`\btoolbox_with_\w+_lock\b|\bflock\b`)
	shellComment = regexp.MustCompile(`(^|\s)#.*$`)
	paragraphGap = regexp.MustCompile(`\n[ \t]*\n`)
	shellFuncDef = regexp.MustCompile(`^\s*(?:function\s+)?(\w+)\s*\(\)`)
)

// piInstallStatement returns, comments stripped, the lines of every
// blank-line-delimited paragraph of script that runs install, plus every line
// that calls a function such a paragraph defines: a lock taken on the line
// before the install, around a multi-line block holding it, or around a
// function wrapping it lands in one of them.
// shortcut: a lock held from earlier in the script (an `exec 9>f; flock 9`
// paragraph of its own) is not seen; widen to the whole script if one appears.
func piInstallStatement(script, install string) []string {
	var code []string
	for _, l := range strings.Split(script, "\n") {
		code = append(code, shellComment.ReplaceAllString(l, ""))
	}
	var out []string
	for _, para := range paragraphGap.Split(strings.Join(code, "\n"), -1) {
		if !strings.Contains(para, install) {
			continue
		}
		lines := strings.Split(para, "\n")
		out = append(out, lines...)
		for _, l := range lines {
			m := shellFuncDef.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			call := regexp.MustCompile(`\b` + regexp.QuoteMeta(m[1]) + `\b`)
			for _, c := range code {
				if call.MatchString(c) && !shellFuncDef.MatchString(c) {
					out = append(out, c)
				}
			}
		}
	}
	return out
}
