package container

// Detached Shell Refresh: what Shell does on a join of a running Detached
// Shell whose plan may offer it. The question is imageplan's (ReasonRefresh)
// and is tested there; these pin the container a yes spends, the join every
// other answer keeps, and what Image Freshness is told about the Shell.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/filippolmt/toolbox/internal/imagefreshness"
	"github.com/filippolmt/toolbox/internal/runplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

const refreshedDigest = "sha256:the-image-the-shell-was-created-from"

// runningDetached is the running, labelled Detached Shell a join finds.
func runningDetached(id string) container.InspectResponse {
	inspect := existingInspect(true, runplan.DetachedLabels())
	inspect.ID = id
	inspect.Config.Env = []string{sessionplan.ImageDigestEnv + "=" + refreshedDigest}
	return inspect
}

// refreshPlan is a detached plan that may offer the refresh: what
// sessionplan derives for `toolbox herdr`.
func refreshPlan(t *testing.T) *sessionplan.SessionPlan {
	t.Helper()
	plan := testPlan(t, testWorkspace(t), nil)
	plan.Detached, plan.RefreshOnJoin = true, true
	return plan
}

// refreshMock joins the running Shell called id on every read until it is
// removed, and creates its replacement.
func refreshMock(id string) (*mockClient, *map[string]string) {
	mock := createPathMock("sha256:fresh")
	removed := false
	mock.inspectFn = func(context.Context, string) (container.InspectResponse, error) {
		if removed {
			return container.InspectResponse{}, errors.New("unexpected read after removal")
		}
		return runningDetached(id), nil
	}
	mock.removeFn = func(context.Context, string, client.ContainerRemoveOptions) error {
		removed = true
		return nil
	}
	labels := map[string]string{}
	mock.createFn = func(_ context.Context, cfg *container.Config, _ *container.HostConfig, _ string) (container.CreateResponse, error) {
		labels = cfg.Labels
		return container.CreateResponse{ID: "new123"}, nil
	}
	return mock, &labels
}

func TestShellDetachedRefreshYesReplacesTheShellDetached(t *testing.T) {
	execed, restore := stubExecShell()
	defer restore()
	stubPrefetch(t)
	mock, labels := refreshMock("herdr1")
	refreshes := stubRefresh(t, mock, imagefreshness.Replace)

	if _, err := Shell(context.Background(), mock, refreshPlan(t)); err != nil {
		t.Fatalf("Shell() error: %v", err)
	}
	if got := refreshKinds(refreshes); !slices.Equal(got, []imagefreshness.StartKind{imagefreshness.StartRefresh}) {
		t.Errorf("start kinds = %v, want one StartRefresh", got)
	}
	if lastRunning.ContainerDigest != refreshedDigest {
		t.Errorf("Image Freshness was told the Shell runs %q, want %q", lastRunning.ContainerDigest, refreshedDigest)
	}
	remove, create := slices.Index(mock.calls, "ContainerRemove"), slices.Index(mock.calls, "ContainerCreate")
	if remove < 0 || create < remove {
		t.Fatalf("calls %v, want the running Shell removed and then its replacement created", mock.calls)
	}
	if (*labels)["toolbox.detached"] != "true" {
		t.Errorf("replacement labels = %v, want it still a Detached Shell", *labels)
	}
	if *execed {
		t.Error("a Detached Shell Refresh opened a terminal")
	}
}

func TestShellDetachedRefreshNotTakenJoinsTheShellUntouched(t *testing.T) {
	for _, tc := range []struct {
		name      string
		directive imagefreshness.Directive
		wantErr   bool
	}{
		{"no", imagefreshness.Proceed, false},
		{"ctrl+c", imagefreshness.Interrupt, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			execed, restore := stubExecShell()
			defer restore()
			stubPrefetch(t)
			mock, _ := refreshMock("herdr1")
			stubRefresh(t, mock, tc.directive)
			plan := refreshPlan(t)
			withOverlay(t, plan)

			_, err := Shell(context.Background(), mock, plan)
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("Shell() error = %v, want error = %v", err, tc.wantErr)
			}
			for _, call := range []string{"ContainerRemove", "ContainerCreate", "ContainerStart", "ImageBuild"} {
				if slices.Contains(mock.calls, call) {
					t.Errorf("%s on a refresh not taken: %v", call, mock.calls)
				}
			}
			if *execed {
				t.Error("a join of a Detached Shell opened a terminal")
			}
		})
	}
}

// Everything that can still fail runs before the running Shell is removed.
func TestShellDetachedRefreshKeepsTheShellWhenTheOverlayCannotBuild(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	stubPrefetch(t)
	mock, _ := refreshMock("herdr1")
	stubRefresh(t, mock, imagefreshness.Replace)
	mock.imgInspFn = func(context.Context, string) (client.ImageInspectResult, error) {
		return client.ImageInspectResult{}, errors.New("no such image")
	}
	plan := refreshPlan(t)
	withOverlay(t, plan)

	if _, err := Shell(context.Background(), mock, plan); err == nil {
		t.Fatal("Shell() error = nil, want the overlay failure to fail the refresh")
	}
	if slices.Contains(mock.calls, "ContainerRemove") {
		t.Errorf("the running Shell was removed for a replacement that could not be built: %v", mock.calls)
	}
}

// The yes was about one container; a second read that finds another under the
// name (a sibling run replaced it meanwhile) keeps that one.
func TestShellDetachedRefreshKeepsAShellReplacedWhileTheQuestionStood(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	stubPrefetch(t)
	mock, _ := refreshMock("herdr1")
	stubRefresh(t, mock, imagefreshness.Replace)
	reads := 0
	mock.inspectFn = func(context.Context, string) (container.InspectResponse, error) {
		reads++
		if reads == 1 {
			return runningDetached("herdr1"), nil
		}
		return runningDetached("herdr2"), nil
	}

	if _, err := Shell(context.Background(), mock, refreshPlan(t)); err != nil {
		t.Fatalf("Shell() error: %v", err)
	}
	if slices.Contains(mock.calls, "ContainerRemove") || slices.Contains(mock.calls, "ContainerCreate") {
		t.Errorf("a Shell another run had just replaced was replaced again: %v", mock.calls)
	}
}

// Only a plan carrying the switch offers: the Orca Shell and `toolbox herdr
// shell` join a running Detached Shell before any image work, as before.
func TestShellDetachedJoinWithoutTheSwitchOffersNothing(t *testing.T) {
	_, restore := stubExecShell()
	defer restore()
	mock, _ := refreshMock("herdr1")
	refreshes := stubRefresh(t, mock, imagefreshness.Replace)
	plan := refreshPlan(t)
	plan.RefreshOnJoin = false

	if _, err := Shell(context.Background(), mock, plan); err != nil {
		t.Fatalf("Shell() error: %v", err)
	}
	if len(*refreshes) != 0 || slices.Contains(mock.calls, "ContainerTop") || slices.Contains(mock.calls, "ContainerRemove") {
		t.Errorf("a plan without RefreshOnJoin reached the refresh: %d offers, calls %v", len(*refreshes), mock.calls)
	}
}

// The image ID is comparable with the store's only when the Shell runs the
// base: a `:local` overlay's ID never equals it.
func TestShellDetachedRefreshObservesTheImageIDOfABaseShellOnly(t *testing.T) {
	for _, tc := range []struct {
		name, created, wantID string
	}{
		{"base", "", "sha256:base-image"},
		{"overlay", "toolbox:local", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, restore := stubExecShell()
			defer restore()
			mock, _ := refreshMock("herdr1")
			plan := refreshPlan(t)
			created := cmp.Or(tc.created, plan.Image.Ref)
			mock.inspectFn = func(context.Context, string) (container.InspectResponse, error) {
				inspect := runningDetached("herdr1")
				inspect.Image, inspect.Config.Image = "sha256:base-image", created
				return inspect, nil
			}
			stubRefresh(t, mock, imagefreshness.Proceed)

			if _, err := Shell(context.Background(), mock, plan); err != nil {
				t.Fatalf("Shell() error: %v", err)
			}
			if lastRunning.ContainerImageID != tc.wantID {
				t.Errorf("ContainerImageID = %q, want %q", lastRunning.ContainerImageID, tc.wantID)
			}
		})
	}
}

// Image Freshness is told what a replacement would end: an idle Shell is
// quiescent, a process table the daemon will not give is not.
func TestShellDetachedRefreshObservesQuiescence(t *testing.T) {
	titles, idle := herdrCoreTop(false)
	for _, tc := range []struct {
		name          string
		top           func(context.Context, string) (client.ContainerTopResult, error)
		wantQuiescent bool
	}{
		{"idle", func(context.Context, string) (client.ContainerTopResult, error) {
			return client.ContainerTopResult{Titles: titles, Processes: idle}, nil
		}, true},
		{"top fails", func(context.Context, string) (client.ContainerTopResult, error) {
			return client.ContainerTopResult{}, errors.New("conflict")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, restore := stubExecShell()
			defer restore()
			mock, _ := refreshMock("herdr1")
			mock.topFn = tc.top
			stubRefresh(t, mock, imagefreshness.Proceed)

			if _, err := Shell(context.Background(), mock, refreshPlan(t)); err != nil {
				t.Fatalf("Shell() error: %v", err)
			}
			if lastRunning.Quiescent != tc.wantQuiescent {
				t.Errorf("quiescent = %v, want %v", lastRunning.Quiescent, tc.wantQuiescent)
			}
		})
	}
}
