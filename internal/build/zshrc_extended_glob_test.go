package build

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// extendedGlob matches the EXTENDED_GLOB operators that zsh, with the option
// off, reads as literal characters: a `#`/`##` repeat after a bracket or group,
// and a `(#…)` glob flag. Parameter forms (`${#x}`, `$#`) do not match.
var extendedGlob = regexp.MustCompile(`[\])]##?|\(#[a-zA-Z]`)

// TestZshrcUsesNoExtendedGlobWithoutSettingIt: /etc/zsh/zshrc runs with
// EXTENDED_GLOB off, so `[A-Za-z0-9_]#` there is a literal `#`: the pattern
// matches nothing and the code around it fails silently, with zsh -n content.
// A pattern that needs the operator sets the option where it is used.
func TestZshrcUsesNoExtendedGlobWithoutSettingIt(t *testing.T) {
	b, err := Assets.ReadFile("assets/zshrc.sh")
	if err != nil {
		t.Fatalf("read zshrc.sh: %v", err)
	}
	if hits := extendedGlobLines(string(b)); len(hits) > 0 {
		t.Errorf("zshrc.sh uses EXTENDED_GLOB syntax, which is off there (write it without, or setopt extendedglob locally):\n%s", strings.Join(hits, "\n"))
	}
}

func TestExtendedGlobLinesFindsTheOperators(t *testing.T) {
	for _, line := range []string{
		`[[ $k == [A-Za-z_][A-Za-z0-9_]# ]]`,
		`print -l (foo|bar)##`,
		`print -l (#i)readme*`,
	} {
		if len(extendedGlobLines(line)) != 1 {
			t.Errorf("not caught: %s", line)
		}
	}
	for _, line := range []string{
		`n=${#plugins}`,
		`[ $# -eq 0 ]`,
		`# a comment with [x]# in it`,
		`setopt extendedglob; [[ $k == [a-z]# ]]`,
	} {
		if hits := extendedGlobLines(line); len(hits) != 0 {
			t.Errorf("false positive: %s", line)
		}
	}
}

// extendedGlobLines returns the code lines using extended glob operators, as
// "N: line"; a file that sets extendedglob anywhere returns none.
func extendedGlobLines(src string) []string {
	if regexp.MustCompile(`(?i)setopt\s+(local_options\s+)?extended_?glob`).MatchString(src) {
		return nil
	}
	var hits []string
	for i, line := range strings.Split(src, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if extendedGlob.MatchString(line) {
			hits = append(hits, strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
		}
	}
	return hits
}
