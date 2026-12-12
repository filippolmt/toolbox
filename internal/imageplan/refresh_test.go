package imageplan

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/filippolmt/toolbox/internal/sessionplan"
	"github.com/filippolmt/toolbox/internal/ui"
)

// TestSyncRefreshOffersOnEitherComparison is ReasonRefresh's tree: "behind"
// is the store against the running container's digest, always evaluated, or
// the registry against the store, read from the probe cache when warm and
// probed when cold. `never` and SkipRegistry skip only the registry half; no
// tty skips everything; the unanswered window follows quiescence; a yes on a
// registry ahead stands only on a pull that landed.
func TestSyncRefreshOffersOnEitherComparison(t *testing.T) {
	const (
		old    = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
		local  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
		remote = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	)
	for _, tc := range []struct {
		name      string
		policy    string
		container string // the digest the running Shell was created from
		repoDgst  string // the store's
		remote    string
		warm      string
		running   Running
		storeID   string // the store image's ID, when the case compares IDs
		tty       bool
		answer    func(*asked) prompt
		pullFails bool

		wantAsked   int
		wantElapsed ui.Elapsed
		wantPulls   int
		wantProbes  int
		want        Outcome
	}{
		{
			name: "store ahead of the container: yes needs no pull", policy: "auto",
			container: old, repoDgst: local, remote: local, tty: true, answer: askedYes,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, wantProbes: 1, want: OutcomeAccepted,
		},
		{
			name: "a quiescent Shell lets the window answer yes", policy: "auto",
			container: old, repoDgst: local, remote: local, running: Running{Quiescent: true},
			tty: true, answer: askedYes,
			wantAsked: 1, wantElapsed: ui.ElapsedYes, wantProbes: 1, want: OutcomeAccepted,
		},
		{
			name: "registry ahead, cold cache: one probe, and yes pulls", policy: "auto",
			container: local, repoDgst: local, remote: remote, tty: true, answer: askedYes,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, wantProbes: 1, wantPulls: 1, want: OutcomeAccepted,
		},
		{
			name: "registry ahead, warm cache: no probe", policy: "auto",
			container: local, repoDgst: local, remote: remote, warm: remote, tty: true, answer: askedYes,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, wantPulls: 1, want: OutcomeAccepted,
		},
		{
			name: "registry ahead and the pull fails: the running Shell stays", policy: "auto",
			container: local, repoDgst: local, remote: remote, tty: true, answer: askedYes, pullFails: true,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, wantProbes: 1, wantPulls: 1, want: OutcomeUnsettled,
		},
		{
			name: "nothing behind: plain join", policy: "auto",
			container: local, repoDgst: local, remote: local, tty: true, answer: askedYes,
			wantProbes: 1, want: OutcomeCurrent,
		},
		{
			name: "an unknown container digest is never behind", policy: "auto",
			container: "", repoDgst: local, remote: local, tty: true, answer: askedYes,
			wantProbes: 1, want: OutcomeCurrent,
		},
		{
			name: "no answer means no", policy: "auto",
			container: old, repoDgst: local, remote: local, tty: true, answer: askedNo,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, wantProbes: 1, want: OutcomeDeclined,
		},
		{
			name: "ctrl+c is no answer", policy: "auto",
			container: old, repoDgst: local, remote: local, tty: true, answer: askedAndStopped,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, wantProbes: 1, want: OutcomeInterrupted,
		},
		{
			name: "no tty: no probe and no offer", policy: "auto",
			container: old, repoDgst: local, remote: remote, tty: false, answer: askedYes,
			want: OutcomeUnsettled,
		},
		{
			name: "never: no probe, a store ahead still offered", policy: "never",
			container: old, repoDgst: local, remote: remote, tty: true, answer: askedYes,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, want: OutcomeAccepted,
		},
		{
			name: "never: a registry ahead alone is not seen", policy: "never",
			container: local, repoDgst: local, remote: remote, tty: true, answer: askedYes,
			want: OutcomeUnsettled,
		},
		{
			name: "SkipRegistry: no probe, a store ahead still offered", policy: "auto",
			container: old, repoDgst: local, remote: remote, running: Running{SkipRegistry: true},
			tty: true, answer: askedYes,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, want: OutcomeAccepted,
		},
		{
			name: "SkipRegistry: a registry ahead alone is not seen", policy: "auto",
			container: local, repoDgst: local, remote: remote, running: Running{SkipRegistry: true},
			tty: true, answer: askedYes,
			want: OutcomeUnsettled,
		},
		{
			name: "a second local build is offered by image ID", policy: "auto",
			repoDgst: "", remote: remote, storeID: "sha256:build2", running: Running{ContainerImageID: "sha256:build1"},
			tty: true, answer: askedYes,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, want: OutcomeAccepted,
		},
		{
			name: "the same image by ID is not behind, whatever the digests say", policy: "auto",
			container: old, repoDgst: local, remote: local, storeID: "sha256:same", running: Running{ContainerImageID: "sha256:same"},
			tty: true, answer: askedYes,
			wantProbes: 1, want: OutcomeCurrent,
		},
		{
			name: "a local build ahead of a registry container is offered", policy: "auto",
			container: local, repoDgst: "", remote: remote, tty: true, answer: askedYes,
			wantAsked: 1, wantElapsed: ui.ElapsedNo, want: OutcomeAccepted,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := storeWith(t, tc.repoDgst, tc.remote)
			if tc.storeID != "" {
				inspect := mock.inspectFn
				mock.inspectFn = func(ctx context.Context, ref string) (client.ImageInspectResult, error) {
					res, err := inspect(ctx, ref)
					res.ID = tc.storeID
					return res, err
				}
			}
			if tc.pullFails {
				mock.pullFn = func() (io.ReadCloser, error) { return nil, errors.New("offline") }
			}
			var put asked
			withPrompt(t, tc.tty, tc.answer(&put))
			stateDir := t.TempDir()
			if tc.warm != "" {
				stateDir = warmStateDir(t, tc.warm)
			}
			running := tc.running
			running.ContainerDigest = tc.container

			got := Sync(context.Background(), mock.docker(), sessionplan.Image{Ref: "ghcr.io/example:latest", PullPolicy: tc.policy},
				stateDir, ReasonRefresh, running)

			if got != tc.want {
				t.Errorf("Sync() = %v, want %v", got, tc.want)
			}
			if put.times != tc.wantAsked {
				t.Errorf("asked %d times, want %d", put.times, tc.wantAsked)
			}
			if tc.wantAsked > 0 && put.elapsed != tc.wantElapsed {
				t.Errorf("the unanswered window would answer %v, want %v", put.elapsed, tc.wantElapsed)
			}
			if n := mock.docker().ImagePullCalls(); n != tc.wantPulls {
				t.Errorf("ImagePull called %d times, want %d", n, tc.wantPulls)
			}
			if n := mock.docker().DistributionInspectCalls(); n != tc.wantProbes {
				t.Errorf("the registry was probed %d times, want %d", n, tc.wantProbes)
			}
		})
	}
}

// TestSyncRefreshFromTheCacheLeavesTheAttemptStampAlone: a warm cache decides
// the question but claims no probe, so the poller's attempt clock is not
// re-stamped from a cached digest.
func TestSyncRefreshFromTheCacheLeavesTheAttemptStampAlone(t *testing.T) {
	const (
		local  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
		remote = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	)
	stateDir := warmStateDir(t, remote)
	stamp := filepath.Join(stateDir, "update-check.stamp")
	past := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := os.Chtimes(stamp, past, past); err != nil {
		t.Fatal(err)
	}
	var put asked
	withPrompt(t, true, askedNo(&put))

	got := Sync(context.Background(), storeWith(t, local, remote).docker(), sessionplan.Image{Ref: "ghcr.io/example:latest", PullPolicy: "auto"},
		stateDir, ReasonRefresh, Running{ContainerDigest: local})

	if got != OutcomeDeclined || put.times != 1 {
		t.Fatalf("Sync() = %v after %d questions, want OutcomeDeclined after one", got, put.times)
	}
	info, err := os.Stat(stamp)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Errorf("attempt stamp moved to %v, want it left at %v", info.ModTime(), past)
	}
}

// What a replacement would end is printed above the question; a process table
// that could not be read says so rather than looking like a Shell with
// nothing to lose.
func TestSyncRefreshPrintsTheCasualtiesBeforeTheQuestion(t *testing.T) {
	const (
		old   = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
		local = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	)
	for _, tc := range []struct {
		name    string
		running Running
		want    string
		absent  string
	}{
		{"agents listed", Running{Casualties: []string{"claude"}}, "claude", "Could not read"},
		{"unreadable table", Running{}, "Could not read", "Replacing the Shell would end"},
		{"quiescent", Running{Quiescent: true}, "", "Could not read"},
		{"another version", Running{Quiescent: true, Orca: "v1", ReplacementOrca: "v2"}, "The replacement runs Orca v2 in place of v1.", "Could not read"},
		{"another workspace", Running{Quiescent: true, Workspace: "/a", ReplacementWorkspace: "/b"}, "The replacement runs on /b in place of /a.", "Could not read"},
		{"unknown running version", Running{Quiescent: true, ReplacementOrca: "v2"}, "", "The replacement runs Orca"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var put asked
			withPrompt(t, true, askedNo(&put))
			running := tc.running
			running.ContainerDigest = old
			out := captureStderr(t, func() {
				Sync(context.Background(), storeWith(t, local, local).docker(), sessionplan.Image{Ref: "ghcr.io/example:latest", PullPolicy: "never"},
					t.TempDir(), ReasonRefresh, running)
			})
			if put.times != 1 {
				t.Fatalf("asked %d times, want once", put.times)
			}
			if !strings.Contains(out, tc.want) || strings.Contains(out, tc.absent) {
				t.Errorf("output %q: want %q, not %q", out, tc.want, tc.absent)
			}
		})
	}
}
