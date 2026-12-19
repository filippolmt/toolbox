// Package runplan owns the pure decision step inside container.Shell:
// given the result of ContainerInspect, decide whether to connect to a
// running container, start a stopped one the daemon keeps, or create a fresh
// one — after any stopped AutoRemove container the daemon is reaping.
//
// Mirrors the Plan-family pattern: ConfigPlan / MountPlan / SessionPlan
// compose at design-time before any Docker call; RunPlan composes at
// runtime from the ContainerInspect snapshot. DaemonReaps, the AutoRemove
// test the decision turns on, is shared with teardown's exit policy so the
// two never disagree on which containers the daemon removes. Lifecycle
// dispatches on the typed Op rather than re-deriving the branch inline.
//
// It also owns the Detached Shell label and the share label, for the same
// reason: every reader and the one writer share a single spelling.
package runplan

import (
	"slices"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"

	"github.com/filippolmt/toolbox/internal/mountplan"
)

// Action enumerates the three terminal outcomes Compute can return.
type Action int

const (
	// ActionConnect: container exists and is Running — exec directly.
	ActionConnect Action = iota
	// ActionStart: container exists, is not running, and the daemon keeps it
	// (no AutoRemove) — start, then exec.
	ActionStart
	// ActionCreate: no usable container record, or a stopped AutoRemove one the
	// daemon is reaping — ensure image, create, start, exec.
	ActionCreate
)

// String renders the Action as a stable lowercase token. Used by tests
// and by callers building log messages.
func (a Action) String() string {
	switch a {
	case ActionConnect:
		return "connect"
	case ActionStart:
		return "start"
	case ActionCreate:
		return "create"
	default:
		return "unknown"
	}
}

// Op is the typed decision returned by Compute. ExistingID carries the
// container ID for ActionConnect / ActionStart so the caller can dispatch
// ContainerStart / exec without re-inspecting; empty for ActionCreate.
//
// Reaped is set only on ActionCreate: the ID of a stopped container the daemon
// is reaping under the name the create needs, which the caller force-removes
// first. Why by ID: CONTEXT.md, Run Plan.
type Op struct {
	Action     Action
	ExistingID string
	Reaped     string
}

// DaemonReaps reports whether the daemon removes this container once it stops
// (HostConfig.AutoRemove) — the one test for whether a stopped container is
// still ours to start, and whether exiting it can be left to the daemon.
func DaemonReaps(inspect container.InspectResponse) bool {
	return inspect.HostConfig != nil && inspect.HostConfig.AutoRemove
}

// detachedLabel marks a Detached Shell: a container that outlives every
// terminal attached to it. → CONTEXT.md, Detached Shell.
const detachedLabel = "toolbox.detached"

// detachedValue is shared so the writer and the readers cannot disagree.
const detachedValue = "true"

// DetachedInLabels reports whether a label set marks a Detached Shell: the
// reader for a list summary, which carries labels and no Config.
func DetachedInLabels(labels map[string]string) bool {
	return labels[detachedLabel] == detachedValue
}

// IsDetached reports whether an inspected container is a Detached Shell, nil
// Config included.
func IsDetached(inspect container.InspectResponse) bool {
	return inspect.Config != nil && DetachedInLabels(inspect.Config.Labels)
}

// DetachedLabels is the label set that marks a container as a Detached Shell.
func DetachedLabels() map[string]string {
	return map[string]string{detachedLabel: detachedValue}
}

// shareLabel records the --share set a Detached Shell was created with, so a
// command that plans it again keeps its binds. → CONTEXT.md, Detached Shell.
const shareLabel = "toolbox.share"

// ShareLabels is the label set that records share in its canonical form
// (mountplan.CanonicalShare), comma-joined, so the same set always reads the
// same. An empty set is recorded too, as an empty value.
func ShareLabels(share []string) map[string]string {
	return map[string]string{shareLabel: strings.Join(mountplan.CanonicalShare(share), ",")}
}

// SameShare reports whether two --share sets are the same once canonical.
func SameShare(a, b []string) bool {
	return slices.Equal(mountplan.CanonicalShare(a), mountplan.CanonicalShare(b))
}

// Share returns the share set an inspected container records, and whether it
// records one: a Shell created before the label records none, nil Config
// included.
func Share(inspect container.InspectResponse) ([]string, bool) {
	if inspect.Config == nil {
		return nil, false
	}
	v, ok := inspect.Config.Labels[shareLabel]
	switch {
	case !ok:
		return nil, false
	case v == "":
		return []string{}, true
	}
	return strings.Split(v, ","), true
}

// Compute derives the Op from a ContainerInspect result.
//
// An InspectResponse with an empty ID is treated as "no usable record":
// the SDK can return that on edge cases (mocks, daemon shape changes),
// and dispatching ContainerStart / exec on an empty ExistingID would
// target nothing. Both empty-ID and NotFound errors route to
// ActionCreate so the caller falls through to create-fresh instead of
// touching a half-populated record. A stopped container the daemon reaps
// routes to ActionCreate too, its ID in Op.Reaped. Any other inspect error is
// returned verbatim and the caller should abort.
func Compute(inspect container.InspectResponse, inspectErr error) (Op, error) {
	hasData := inspectErr == nil && inspect.ID != ""
	if hasData {
		if inspect.State != nil && inspect.State.Running {
			return Op{Action: ActionConnect, ExistingID: inspect.ID}, nil
		}
		// A stopped container the daemon reaps is on its way out — a terminal
		// hangup kills it and returns before the removal ends — so starting it
		// races the daemon ("No such container"). Only a container the daemon
		// keeps (legacy, no AutoRemove) is ours to start.
		if DaemonReaps(inspect) {
			return Op{Action: ActionCreate, Reaped: inspect.ID}, nil
		}
		return Op{Action: ActionStart, ExistingID: inspect.ID}, nil
	}
	if inspectErr == nil || cerrdefs.IsNotFound(inspectErr) {
		return Op{Action: ActionCreate}, nil
	}
	return Op{}, inspectErr
}
