package build

import (
	"os"
	"strings"
	"testing"
)

// TestSmokeTestIsParsedBeforeItRuns: bash reads a script as it runs it, so an
// edit to smoke-test.sh during a long `make test` shifts the offsets under the
// running shell and fails it with a syntax error the file does not have. A body
// held in one function is parsed whole before its first command runs, and an
// `exit` on the line that calls it stops bash before it reads on from its old
// offset once the function returns.
func TestSmokeTestIsParsedBeforeItRuns(t *testing.T) {
	b, err := os.ReadFile(smokeTestFile)
	if err != nil {
		t.Fatalf("read smoke-test.sh: %v", err)
	}
	var code []string
	for _, line := range strings.Split(string(b), "\n") {
		if s := strings.TrimSpace(line); s != "" && !strings.HasPrefix(s, "#") {
			code = append(code, line)
		}
	}
	if len(code) < 3 {
		t.Fatalf("smoke-test.sh has %d code lines: expected `main() {` … `}` followed by `main \"$@\"; exit`", len(code))
	}
	if code[0] != "main() {" || code[len(code)-2] != "}" || code[len(code)-1] != `main "$@"; exit` {
		t.Fatalf("smoke-test.sh must hold all of its code in `main() {` … `}` followed by `main \"$@\"; exit`; first code line %q, last %q",
			code[0], code[len(code)-1])
	}
}
