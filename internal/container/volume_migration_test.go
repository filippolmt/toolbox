package container

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// clearDir keeps going past an entry it cannot remove: the ones after it go
// too, and the failure is reported. Entries are read in name order, so "a"
// fails before "b" is reached. Root removes anything, so the failure is
// injected rather than built from permissions.
func TestClearDirRemovesWhatItCanAndReportsTheRest(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stuck := errors.New("stuck")
	defer func(f func(string) error) { removeAll = f }(removeAll)
	removeAll = func(path string) error {
		if filepath.Base(path) == "a" {
			return stuck
		}
		return os.RemoveAll(path)
	}

	if err := clearDir(dir); !errors.Is(err, stuck) {
		t.Errorf("clearDir = %v, want the failed entry reported", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "b")); !os.IsNotExist(err) {
		t.Errorf("b after clearDir: Lstat = %v, want it removed past the failure", err)
	}
}
