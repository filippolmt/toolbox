//go:build dockergate

package container

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/filippolmt/toolbox/internal/dockeridentity"
	"github.com/filippolmt/toolbox/internal/imageref"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

// A retired state volume holding files and a live-looking socket ends up as
// the files alone on the bind, readable by the session user, and the volume
// is gone. Runs the copier's real tar in the runtime image: the mock tests
// only see its argv.
func TestMigrateVolumeMovesFilesAndLeavesSocketsBehind(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cli, err := NewClient()
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })

	image := os.Getenv("IMAGE_TAG")
	if image == "" {
		image = imageref.DefaultRegistryImage
	}
	volume := fmt.Sprintf("toolbox-migrate-gate-%x", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = cli.VolumeRemove(context.Background(), volume, client.VolumeRemoveOptions{Force: true})
	})
	if _, err := cli.VolumeCreate(ctx, client.VolumeCreateOptions{Name: volume}); err != nil {
		t.Fatalf("VolumeCreate: %v", err)
	}
	owner := dockeridentity.Resolve(nil).UserSpec
	seed := `set -e; mkdir -p /v/default/screens; echo '{"id":1}' > /v/default/core.json; echo snap > /v/default/screens/t1.snap
python3 -c 'import socket; socket.socket(socket.AF_UNIX).bind("/v/default/default.sock"); socket.socket(socket.AF_UNIX).bind("/v/default/holder")'
chown -R ` + owner + ` /v; chmod 0700 /v`
	if err := runOneShot(ctx, cli, volume+"_seed", &container.Config{Image: image, User: "0:0", Entrypoint: []string{"sh", "-c"}, Cmd: []string{seed}},
		[]string{volume + ":/v"}, "migration gate seeder", oneShotTimeout); err != nil {
		t.Fatalf("seed: %v", err)
	}

	state := t.TempDir()
	migrateVolume(ctx, cli, sessionplan.Image{Ref: image}, sessionplan.VolumeMigration{Volume: volume, Container: volume + "_migrate", Source: state})

	if got, err := os.ReadFile(filepath.Join(state, "default", "core.json")); err != nil || string(got) != "{\"id\":1}\n" {
		t.Errorf("core.json on the bind = %q, %v; want the volume's copy", got, err)
	}
	if _, err := os.Stat(filepath.Join(state, "default", "screens", "t1.snap")); err != nil {
		t.Errorf("nested file not moved: %v", err)
	}
	for _, sock := range []string{"default.sock", "holder"} {
		if _, err := os.Lstat(filepath.Join(state, "default", sock)); !os.IsNotExist(err) {
			t.Errorf("socket %s on the bind: Lstat = %v, want it left behind", sock, err)
		}
	}
	if _, err := cli.VolumeInspect(ctx, volume, client.VolumeInspectOptions{}); !cerrdefs.IsNotFound(err) {
		t.Errorf("VolumeInspect after the move = %v, want the volume removed", err)
	}
}
