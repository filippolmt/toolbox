package container

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/filippolmt/toolbox/internal/dockeridentity"
	"github.com/filippolmt/toolbox/internal/sessionplan"
	"github.com/filippolmt/toolbox/internal/ui"
)

// migrateVolume moves a retired data volume's files onto the bind that
// replaced it: copied as the session user, sockets left behind (the bind is
// a Host Share and cannot hold one, and they die with the container anyway),
// and the volume removed only once the copy succeeded. Best-effort: anything
// short of that keeps the volume and names it, and the Shell starts on the
// bind regardless.
//
// shortcut: remove once no toolbox-herdr-data* volume is expected in the wild,
// like mountplan.MigrateLegacyToolboxState.
func migrateVolume(ctx context.Context, cli client.APIClient, base sessionplan.Image, m sessionplan.VolumeMigration) {
	switch _, err := cli.VolumeInspect(ctx, m.Volume, client.VolumeInspectOptions{}); {
	case cerrdefs.IsNotFound(err):
		return
	case err != nil:
		ui.Warning("could not inspect " + m.Volume + " (" + err.Error() + "): its earlier state was not moved to " + m.Source)
		return
	}
	switch entries, err := os.ReadDir(m.Source); {
	case err != nil:
		ui.Warning("could not read " + m.Source + " (" + err.Error() + "): " + m.Volume + " was not moved there")
		return
	case slices.ContainsFunc(entries, isState):
		ui.Warning(m.Volume + " still holds earlier state, but " + m.Source + " is in use now: remove the volume with `docker volume rm " + m.Volume + "` once you no longer need it")
		return
	}

	ui.Info("Moving " + m.Volume + " to " + m.Source + "...")
	err := runOneShot(ctx, cli, m.Container, &container.Config{
		Image:      base.Ref,
		User:       dockeridentity.Resolve(nil).UserSpec,
		Entrypoint: []string{"sh", "-c"},
		// Through a file, not a pipe: sh has no pipefail, and a failed read
		// would otherwise report success. GNU tar skips every socket on create
		// ("socket ignored", exit 0); the exclude only silences that for
		// herdr-core's own. TestMigrateVolumeMovesFilesAndLeavesSocketsBehind
		// pins both, with a socket of another name.
		Cmd: []string{"set -e; tar -C /from --exclude='*.sock' -cf /tmp/state.tar .; tar -C /to -xf /tmp/state.tar"},
	}, []string{m.Volume + ":/from:ro", m.Source + ":/to"}, m.Volume+" copier", migrationCopyTimeout)
	if err != nil {
		// The bind held no state above (at most Finder's .DS_Store, which the
		// clear takes too): clearing it again keeps herdr-core off a partial
		// copy, so it starts on empty state unless the clear fails too. Either
		// way the volume keeps the earlier state.
		state := "the Shell starts on empty state"
		if clearErr := clearDir(m.Source); clearErr != nil {
			state = "a partial copy may remain in " + m.Source + " (" + clearErr.Error() + ")"
		}
		ui.Warning("copying " + m.Volume + ": " + err.Error() + ": " + state + " and the volume is kept; copy its files into " + m.Source + " by hand with the Shell stopped, or remove it with `docker volume rm " + m.Volume + "`")
		return
	}
	if _, err := cli.VolumeRemove(ctx, m.Volume, client.VolumeRemoveOptions{}); err != nil {
		ui.Warning("moved " + m.Volume + " to " + m.Source + " but could not remove it (" + err.Error() + "): remove it with `docker volume rm " + m.Volume + "`")
	}
}

// migrationCopyTimeout bounds the copier. A copy takes as long as there is
// state to move, over a Host Share that can be slow, so it is not held to the
// initialiser's deadline; it is generous because cutting a copy short only
// costs a retry by hand, while a hung daemon still ends.
var migrationCopyTimeout = 10 * time.Minute

// clearDir removes what dir holds, keeping dir itself (it is a bind source).
// It tries every entry, so one it cannot remove leaves no more behind than
// itself, and reports each failure.
func clearDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, removeAll(filepath.Join(dir, e.Name())))
	}
	return errors.Join(errs...)
}

// removeAll is clearDir's removal. Tests swap it: root, which the test
// container runs as, can remove any entry.
var removeAll = os.RemoveAll

// isState reports whether a bind entry is state herdr-core or the developer
// wrote: anything but Finder's .DS_Store, which macOS drops in any directory
// opened once.
func isState(e os.DirEntry) bool { return e.Name() != ".DS_Store" }
