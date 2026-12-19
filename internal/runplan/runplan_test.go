package runplan

import (
	"errors"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"

	"github.com/filippolmt/toolbox/internal/dockertest"
)

func TestComputeActionConnectWhenRunning(t *testing.T) {
	inspect := container.InspectResponse{
		ID:    "abc123",
		State: &container.State{Running: true},
	}
	op, err := Compute(inspect, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if op.Action != ActionConnect {
		t.Errorf("Action = %v, want ActionConnect", op.Action)
	}
	if op.ExistingID != "abc123" {
		t.Errorf("ExistingID = %q, want %q", op.ExistingID, "abc123")
	}
}

func TestComputeActionStartWhenStopped(t *testing.T) {
	inspect := container.InspectResponse{
		ID:    "stopped123",
		State: &container.State{Running: false},
	}
	op, err := Compute(inspect, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if op.Action != ActionStart {
		t.Errorf("Action = %v, want ActionStart", op.Action)
	}
	if op.ExistingID != "stopped123" {
		t.Errorf("ExistingID = %q, want %q", op.ExistingID, "stopped123")
	}
}

// A stopped AutoRemove container is the daemon's to reap, not ours to start:
// Compute takes the create branch and names the reaped container in Reaped, so
// the caller can remove it by ID before asking for the name. A stopped container
// without AutoRemove — the explicit false or a legacy one with no HostConfig —
// keeps the start branch.
func TestComputeStoppedContainerByAutoRemove(t *testing.T) {
	for _, tc := range []struct {
		name       string
		hostConfig *container.HostConfig
		want       Op
	}{
		{"reaped by the daemon", &container.HostConfig{AutoRemove: true}, Op{Action: ActionCreate, Reaped: "stopped123"}},
		{"kept by the daemon", &container.HostConfig{AutoRemove: false}, Op{Action: ActionStart, ExistingID: "stopped123"}},
		{"no host config", nil, Op{Action: ActionStart, ExistingID: "stopped123"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op, err := Compute(container.InspectResponse{
				ID:         "stopped123",
				State:      &container.State{Running: false},
				HostConfig: tc.hostConfig,
			}, nil)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if op != tc.want {
				t.Errorf("Op = %+v, want %+v", op, tc.want)
			}
		})
	}
}

func TestComputeActionCreateWhenNotFound(t *testing.T) {
	op, err := Compute(container.InspectResponse{}, &dockertest.NotFoundError{Msg: "no such container"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if op.Action != ActionCreate {
		t.Errorf("Action = %v, want ActionCreate", op.Action)
	}
	if op.ExistingID != "" {
		t.Errorf("ExistingID = %q, want empty", op.ExistingID)
	}
}

// TestComputeActionCreateWhenEmptyInspect pins the regression: a zero
// InspectResponse (empty ID, nil State) must route to ActionCreate so
// callers don't act on a half-populated record when reading
// inspect.ID / inspect.State / inspect.HostConfig.
func TestComputeActionCreateWhenEmptyInspect(t *testing.T) {
	op, err := Compute(container.InspectResponse{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if op.Action != ActionCreate {
		t.Errorf("Action = %v, want ActionCreate", op.Action)
	}
}

func TestComputeReturnsInspectError(t *testing.T) {
	want := errors.New("daemon connection refused")
	op, err := Compute(container.InspectResponse{}, want)
	if !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
	if op.Action != 0 || op.ExistingID != "" {
		t.Errorf("Op = %+v, want zero value on error", op)
	}
}

func TestActionString(t *testing.T) {
	cases := map[Action]string{
		ActionConnect: "connect",
		ActionStart:   "start",
		ActionCreate:  "create",
		Action(99):    "unknown",
	}
	for action, want := range cases {
		if got := action.String(); got != want {
			t.Errorf("Action(%d).String() = %q, want %q", action, got, want)
		}
	}
}

// The share label records a Shell's --share set in one canonical spelling, so
// two creates with the same set in another order, with a repeat, an empty
// token, the always-shared bridge or a retired RTK name label alike,
// and reads back the set it records: the literal, since the label outlives the
// binary that wrote it.
func TestShareLabelRecordsTheCanonicalShareSet(t *testing.T) {
	labels := ShareLabels([]string{"gh", "claude", "gh", "bridge", "", "rtk"})
	if got := labels["toolbox.share"]; got != "claude,gh" {
		t.Fatalf("toolbox.share = %q, want claude,gh", got)
	}
	share, recorded := Share(container.InspectResponse{Config: &container.Config{Labels: labels}})
	if !recorded || !slices.Equal(share, []string{"claude", "gh"}) {
		t.Errorf("Share = %q, %v; want [claude gh], true", share, recorded)
	}
}

// An empty set is recorded too, apart from a Shell that records none: one
// created before the label, or an inspect with no Config.
func TestShareTellsAnEmptySetFromNoRecord(t *testing.T) {
	share, recorded := Share(container.InspectResponse{Config: &container.Config{Labels: ShareLabels(nil)}})
	if !recorded || len(share) != 0 {
		t.Errorf("empty set: Share = %q, %v; want [], true", share, recorded)
	}
	for name, inspect := range map[string]container.InspectResponse{
		"unlabelled": {Config: &container.Config{Labels: DetachedLabels()}},
		"nil Config": {},
	} {
		if share, recorded := Share(inspect); recorded || share != nil {
			t.Errorf("%s: Share = %q, %v; want nil, false", name, share, recorded)
		}
	}
}
