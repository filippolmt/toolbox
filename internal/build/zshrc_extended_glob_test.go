package build

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	// extendedGlob matches the EXTENDED_GLOB operators zsh reads as literal
	// characters with the option off: a `#`/`##` repeat after a pattern
	// element (a character, `?`, `*`, a bracket or a group) and a `(#…)` flag.
	extendedGlob = regexp.MustCompile(`[\w?*\])]##?|\(#[a-zA-Z]`)
	// parameterForms are the `#` spellings that are no glob: `${#x}`,
	// `${x#prefix}`, `${a[1]##*/}` and `$#`. Removed before matching.
	parameterForms = regexp.MustCompile(`\$\{[^}]*\}|\$#`)
)

// TestZshrcUsesNoExtendedGlob: /etc/zsh/zshrc runs with EXTENDED_GLOB off, so
// `[A-Za-z0-9_]#` there is a literal `#`: the pattern matches nothing and the
// code around it fails silently, with zsh -n content.
func TestZshrcUsesNoExtendedGlob(t *testing.T) {
	b, err := Assets.ReadFile("assets/zshrc.sh")
	if err != nil {
		t.Fatalf("read zshrc.sh: %v", err)
	}
	if hits := extendedGlobLines(string(b)); len(hits) > 0 {
		t.Errorf("zshrc.sh uses EXTENDED_GLOB syntax, which is off there:\n%s", strings.Join(hits, "\n"))
	}
}

func TestExtendedGlobLinesFindsTheOperators(t *testing.T) {
	for _, line := range []string{
		`[[ $k == [A-Za-z_][A-Za-z0-9_]# ]]`,
		`print -l (foo|bar)##`,
		`print -l (#i)readme*`,
		`[[ $x == a#b ]]`,
		`[[ $x == x?# ]]`,
	} {
		if len(extendedGlobLines(line)) != 1 {
			t.Errorf("not caught: %s", line)
		}
	}
	for _, line := range []string{
		`n=${#plugins}`,
		`[ $# -eq 0 ]`,
		`v=${arr[1]#prefix} w=${x[(r)y]##*/}`,
		`# a comment with [x]# in it`,
		`run --flag  # a trailing comment`,
	} {
		if hits := extendedGlobLines(line); len(hits) != 0 {
			t.Errorf("false positive: %s", line)
		}
	}
}

// extendedGlobLines returns the code lines using extended glob operators, as
// "N: line".
func extendedGlobLines(src string) []string {
	var hits []string
	for i, line := range strings.Split(src, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if extendedGlob.MatchString(parameterForms.ReplaceAllString(line, "")) {
			hits = append(hits, strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
		}
	}
	return hits
}
