package container

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/filippolmt/toolbox/internal/dockeridentity"
	"github.com/filippolmt/toolbox/internal/dockertest"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

const testHerdrVolume = "toolbox-herdr-data"

// herdrPlan is a Herdr Core Shell plan as far as the container edge reads it:
// the runtime dir, the state bind and the retired volume to migrate onto it.
func herdrPlan(t *testing.T) *sessionplan.SessionPlan {
	t.Helper()
	plan := testPlan(t, testWorkspace(t), nil)
	plan.ContainerName = "toolbox-herdr"
	plan.Detached = true
	plan.RuntimeDir = sessionplan.HerdrCoreRuntimeDir
	state := t.TempDir()
	plan.Migration = sessionplan.VolumeMigration{Volume: testHerdrVolume, Container: testHerdrVolume + "_migrate", Source: state}
	plan.Binds = append(plan.Binds, mountplan.Bind{Source: state, Target: sessionplan.HerdrCoreStateTarget, Mode: "rw"})
	return plan
}

// herdrMigrationMock answers a missing Herdr Core Shell and records every
// container create by name, the copier's config, and the volume removed.
type herdrMigrationMock struct {
	created  []string
	copyCfg  *container.Config
	copyHost *container.HostConfig
	removed  []string
	// onCopy runs when the copier is created: what its tar would leave behind.
	onCopy func()
}

func (r *herdrMigrationMock) client(volumeExists bool, copyExit int64) *mockClient {
	m := &mockClient{
		inspectFn: func(context.Context, string) (container.InspectResponse, error) {
			return container.InspectResponse{}, &dockertest.NotFoundError{Msg: "no such container"}
		},
		imgInspFn: func(context.Context, string) (client.ImageInspectResult, error) {
			return client.ImageInspectResult{}, nil
		},
		createFn: func(_ context.Context, cfg *container.Config, hostCfg *container.HostConfig, name string) (container.CreateResponse, error) {
			r.created = append(r.created, name)
			if strings.HasSuffix(name, "_migrate") {
				r.copyCfg, r.copyHost = cfg, hostCfg
				if r.onCopy != nil {
					r.onCopy()
				}
			}
			return container.CreateResponse{ID: name}, nil
		},
		startFn: func(context.Context, string, client.ContainerStartOptions) error { return nil },
		waitFn: func(context.Context, string, client.ContainerWaitOptions) (int64, error) {
			return copyExit, nil
		},
		volRemoveFn: func(_ context.Context, name string, _ client.VolumeRemoveOptions) error {
			r.removed = append(r.removed, name)
			return nil
		},
	}
	if !volumeExists {
		m.volInspectFn = func(_ context.Context, name string) (client.VolumeInspectResult, error) {
			return client.VolumeInspectResult{}, &dockertest.NotFoundError{Msg: "no such volume: " + name}
		}
	}
	return m
}

// herdr-core's sockets go to XDG_RUNTIME_DIR once it exists: the Shell gets a
// private tmpfs there, owned by the session user, since the state bind (a
// Host Share) cannot hold a socket.
func TestShellHerdrCoreShellMountsAPrivateRuntimeDir(t *testing.T) {
	plan := herdrPlan(t)
	plan.Migration = sessionplan.VolumeMigration{}
	want := fmt.Sprintf("rw,uid=%d,gid=%d,mode=0700", os.Getuid(), os.Getgid())
	if got := shellTmpfs(t, plan)[sessionplan.HerdrCoreRuntimeDir]; got != want {
		t.Errorf("runtime dir tmpfs = %q, want %q", got, want)
	}
}

// No retired volume: nothing to migrate, and no volume is created any more.
func TestShellHerdrCoreShellWithoutARetiredVolumeMigratesNothing(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	var r herdrMigrationMock
	if _, err := Shell(context.Background(), r.client(false, 0), herdrPlan(t)); err != nil {
		t.Fatalf("Shell: %v", err)
	}
	if want := []string{"toolbox-herdr"}; !slices.Equal(r.created, want) {
		t.Errorf("created %v, want only the Shell %v", r.created, want)
	}
	if len(r.removed) != 0 {
		t.Errorf("removed %v, want nothing", r.removed)
	}
}

// A retired volume and an empty bind: its files are copied onto the bind, as
// the session user and without the sockets, before the Shell is created, and
// the volume is removed once the copy succeeded.
func TestShellHerdrCoreShellMigratesItsRetiredVolume(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	plan := herdrPlan(t)
	var r herdrMigrationMock
	if _, err := Shell(context.Background(), r.client(true, 0), plan); err != nil {
		t.Fatalf("Shell: %v", err)
	}
	if want := []string{testHerdrVolume + "_migrate", "toolbox-herdr"}; !slices.Equal(r.created, want) {
		t.Fatalf("created %v, want %v", r.created, want)
	}
	if !sessionplan.IsToolboxContainerName(r.created[0]) {
		t.Errorf("copier %q is not toolbox-managed", r.created[0])
	}
	wantBinds := []string{testHerdrVolume + ":/from:ro", plan.Migration.Source + ":/to"}
	if !slices.Equal(r.copyHost.Binds, wantBinds) {
		t.Errorf("copier Binds = %v, want %v", r.copyHost.Binds, wantBinds)
	}
	if owner := dockeridentity.Resolve(nil).UserSpec; r.copyCfg.User != owner {
		t.Errorf("copier User = %q, want the session user %q", r.copyCfg.User, owner)
	}
	if script := strings.Join(r.copyCfg.Cmd, " "); !strings.Contains(script, "--exclude='*.sock'") {
		t.Errorf("copier Cmd = %q, want the sockets left behind", script)
	}
	if want := []string{testHerdrVolume}; !slices.Equal(r.removed, want) {
		t.Errorf("removed %v, want %v", r.removed, want)
	}
}

// A bind that already holds state wins: the retired volume is left alone and
// named, so its removal stays the developer's call.
func TestShellHerdrCoreShellKeepsARetiredVolumeWhenTheBindHasState(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	plan := herdrPlan(t)
	if err := os.WriteFile(filepath.Join(plan.Migration.Source, "core.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	var r herdrMigrationMock
	out := captureStderr(t, func() {
		if _, err := Shell(context.Background(), r.client(true, 0), plan); err != nil {
			t.Fatalf("Shell: %v", err)
		}
	})
	if want := []string{"toolbox-herdr"}; !slices.Equal(r.created, want) {
		t.Errorf("created %v, want only the Shell %v", r.created, want)
	}
	if len(r.removed) != 0 {
		t.Errorf("removed %v, want the volume kept", r.removed)
	}
	if !strings.Contains(out, testHerdrVolume) {
		t.Errorf("stderr = %q, want the kept volume named", out)
	}
}

// A copy that fails keeps the volume, names it, and still starts the Shell.
// Whatever it extracted before failing is cleared, so herdr-core starts on
// empty state rather than on a partial copy.
func TestShellHerdrCoreShellKeepsItsRetiredVolumeWhenTheCopyFails(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	plan := herdrPlan(t)
	r := herdrMigrationMock{onCopy: func() {
		if err := os.MkdirAll(filepath.Join(plan.Migration.Source, "default"), 0o700); err != nil {
			t.Fatal(err)
		}
	}}
	out := captureStderr(t, func() {
		if _, err := Shell(context.Background(), r.client(true, 1), plan); err != nil {
			t.Fatalf("Shell: %v", err)
		}
	})
	if entries, err := os.ReadDir(plan.Migration.Source); err != nil || len(entries) != 0 {
		t.Errorf("bind after a failed copy: %v, %v; want it empty again", entries, err)
	}
	if len(r.removed) != 0 {
		t.Errorf("removed %v after a failed copy, want the volume kept", r.removed)
	}
	if !slices.Contains(r.created, "toolbox-herdr") {
		t.Errorf("created %v, want the Shell started anyway", r.created)
	}
	if !strings.Contains(out, testHerdrVolume) {
		t.Errorf("stderr = %q, want the kept volume named", out)
	}
}

// A bind it cannot read is reported as such, not as one already in use, and
// the volume is left alone.
func TestShellHerdrCoreShellReportsAnUnreadableBind(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	plan := herdrPlan(t)
	plan.Migration.Source = filepath.Join(plan.Migration.Source, "missing")
	var r herdrMigrationMock
	out := captureStderr(t, func() {
		if _, err := Shell(context.Background(), r.client(true, 0), plan); err != nil {
			t.Fatalf("Shell: %v", err)
		}
	})
	if len(r.removed) != 0 || slices.Contains(r.created, testHerdrVolume+"_migrate") {
		t.Errorf("created %v, removed %v; want the volume left alone", r.created, r.removed)
	}
	if !strings.Contains(out, "could not read") || strings.Contains(out, "in use now") {
		t.Errorf("stderr = %q, want the read failure named", out)
	}
}

// A partial copy it cannot clear is not passed off as empty state: the
// warning says what may remain. The bind turned into a file makes the clear
// fail even for root, whom permissions would not stop.
func TestShellHerdrCoreShellSaysWhenItCannotClearAFailedCopy(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	plan := herdrPlan(t)
	r := herdrMigrationMock{onCopy: func() {
		if err := os.Remove(plan.Migration.Source); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(plan.Migration.Source, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}}
	out := captureStderr(t, func() {
		if _, err := Shell(context.Background(), r.client(true, 1), plan); err != nil {
			t.Fatalf("Shell: %v", err)
		}
	})
	if !strings.Contains(out, "a partial copy may remain") || strings.Contains(out, "starts on empty state") {
		t.Errorf("stderr = %q, want the uncleared copy named, not empty state claimed", out)
	}
}

// The copy is bounded by its own deadline, not the ownership initialiser's:
// a chown answers at once, a copy takes as long as there is state to move.
// The initialiser's deadline is cut below the copy's duration here.
func TestShellHerdrCoreShellCopyOutlivesTheInitialiserDeadline(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	defer func(d time.Duration) { oneShotTimeout = d }(oneShotTimeout)
	oneShotTimeout = 10 * time.Millisecond
	var r herdrMigrationMock
	m := r.client(true, 0)
	m.waitFn = func(_ context.Context, id string, _ client.ContainerWaitOptions) (int64, error) {
		if strings.HasSuffix(id, "_migrate") {
			time.Sleep(50 * time.Millisecond)
		}
		return 0, nil
	}
	if _, err := Shell(context.Background(), m, herdrPlan(t)); err != nil {
		t.Fatalf("Shell: %v", err)
	}
	if want := []string{testHerdrVolume}; !slices.Equal(r.removed, want) {
		t.Errorf("removed %v, want %v: the copy was cut off by the initialiser's deadline", r.removed, want)
	}
}

// Finder's .DS_Store is not state: a bind holding only that is still empty
// for the migration, which would otherwise never run on a macOS host whose
// developer opened the directory once.
func TestShellHerdrCoreShellMigratesOntoABindHoldingOnlyDSStore(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	plan := herdrPlan(t)
	if err := os.WriteFile(filepath.Join(plan.Migration.Source, ".DS_Store"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var r herdrMigrationMock
	if _, err := Shell(context.Background(), r.client(true, 0), plan); err != nil {
		t.Fatalf("Shell: %v", err)
	}
	if want := []string{testHerdrVolume}; !slices.Equal(r.removed, want) {
		t.Errorf("removed %v, want %v migrated past .DS_Store", r.removed, want)
	}
}
