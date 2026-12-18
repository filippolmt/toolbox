package devrules

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// toolSkipWindow is how far below an exec.LookPath call a t.Skip still counts
// as skipping on that lookup.
const toolSkipWindow = 6

// skipsWithoutCIGuard returns the 1-based lines of every exec.LookPath call in
// a Go test source that a t.Skip follows within toolSkipWindow lines with no
// os.Getenv("CI") check between them. Such a test retires itself silently on a
// runner missing the tool; under $CI it must fail instead.
func skipsWithoutCIGuard(src string) []int {
	lines := strings.Split(src, "\n")
	var bad []int
	for i, line := range lines {
		if !strings.Contains(line, "exec.LookPath(") {
			continue
		}
		for _, next := range lines[i+1 : min(len(lines), i+1+toolSkipWindow)] {
			if strings.Contains(next, `os.Getenv("CI")`) {
				break
			}
			if strings.Contains(next, "t.Skip") {
				bad = append(bad, i+1)
				break
			}
		}
	}
	return bad
}

func TestSkipsWithoutCIGuard(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []int
	}{
		{"bare skip", "if _, err := exec.LookPath(\"jq\"); err != nil {\n\tt.Skip(\"no jq\")\n}", []int{1}},
		{"skipf in a loop", "for _, tool := range tools {\n\tif _, err := exec.LookPath(tool); err != nil {\n\t\tt.Skipf(\"%s\", tool)\n\t}\n}", []int{2}},
		{"guarded", "if _, err := exec.LookPath(\"zsh\"); err != nil {\n\tif os.Getenv(\"CI\") != \"\" {\n\t\tt.Fatal(\"x\")\n\t}\n\tt.Skip(\"no zsh\")\n}", nil},
		{"fatal only", "p, err := exec.LookPath(\"git\")\nif err != nil {\n\tt.Fatalf(\"%v\", err)\n}", nil},
		{"lookup passed as a value", "if _, _, err := pick(exec.LookPath); err == nil {\n\tt.Skip(\"player installed\")\n}", nil},
	} {
		if got := skipsWithoutCIGuard(tc.src); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestAMissingToolNeverSkipsUnderCI: a test that executes a tool and skips
// when PATH lacks it must fail under $CI instead, or a runner that lost the
// tool turns the test off with nothing red. In internal/build the guard is
// requireTools; elsewhere an inline os.Getenv("CI") check.
func TestAMissingToolNeverSkipsUnderCI(t *testing.T) {
	root := repoRoot(t)
	walkTestFiles(t, root, func(rel, body string) {
		if rel == "internal/devrules/tool_skip_test.go" {
			return
		}
		for _, line := range skipsWithoutCIGuard(body) {
			t.Errorf("%s:%d skips on a missing tool without failing under $CI — use requireTools or an os.Getenv(\"CI\") check", rel, line)
		}
	})
}

// walkTestFiles calls fn with the repo-relative path and body of every Go test
// file in the repo. dist/ is gitignored build and scratch output: make
// go-dockergate keeps a whole Go module cache under dist/.scratch, and a
// scratch checkout there would answer for tests the working tree renamed. A
// directory below root holding a .git entry is another checkout (an agent
// worktree under .claude/worktrees/, whose .git is a file) and is skipped too.
func walkTestFiles(t *testing.T, root string, fn func(rel, body string)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || path == filepath.Join(root, "dist")) {
			return filepath.SkipDir
		}
		if d.IsDir() && path != root {
			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
				return filepath.SkipDir
			}
		}
		if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		fn(filepath.ToSlash(rel), string(b))
		return nil
	})
	if err != nil {
		t.Fatalf("walk test files: %v", err)
	}
}

// TestWalkTestFilesSkipsNestedCheckouts pins walkTestFiles' skip of a nested
// checkout, whether its .git is a file (a linked worktree) or a directory (a
// clone), while the root's own .git does not end the walk.
func TestWalkTestFilesSkipsNestedCheckouts(t *testing.T) {
	root := t.TempDir()
	wt := filepath.Join(root, ".claude", "worktrees", "agent-1")
	clone := filepath.Join(root, "vendored")
	for path, body := range map[string]string{
		filepath.Join(root, ".git", "HEAD"):      "ref: refs/heads/main\n",
		filepath.Join(root, "pkg", "a_test.go"):  "package pkg\n",
		filepath.Join(wt, ".git"):                "gitdir: ../../../.git/worktrees/agent-1\n",
		filepath.Join(wt, "pkg", "a_test.go"):    "package pkg\n",
		filepath.Join(clone, ".git", "HEAD"):     "ref: refs/heads/main\n",
		filepath.Join(clone, "pkg", "a_test.go"): "package pkg\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	walkTestFiles(t, root, func(rel, _ string) { got = append(got, rel) })
	if want := []string{"pkg/a_test.go"}; !slices.Equal(got, want) {
		t.Errorf("walked %v, want %v", got, want)
	}
}
