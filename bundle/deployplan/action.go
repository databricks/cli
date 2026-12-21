package deployplan

import (
	"fmt"
	"strings"
)

type Action struct {
	// Full resource key, e.g. "resources.jobs.foo" or "resources.jobs.foo.permissions"
	ResourceKey string
	ActionType  ActionType
	// Gone mirrors PlanEntry.Gone: the delete is a state-only cleanup because the
	// resource is no longer at its recorded ID (confirmed by a read, another object at
	// that ID, or an empty-ID state entry).
	Gone bool
	// OtherObject mirrors PlanEntry.OtherObject: another object holds the recorded ID.
	OtherObject bool
	// StateOnly mirrors PlanEntry.StateOnly: applying the action only changes the state
	// (a delete of a resource without DoDelete, or a re-key).
	StateOnly bool
	// ChangesID mirrors PlanEntry.ChangesID: the update may give the resource a new ID.
	ChangesID bool
}

func (a Action) String() string {
	return fmt.Sprintf("  %s %s", a.ActionType, a.ResourceKey)
}

// IsStateOnly reports whether applying this action makes no backend call and only changes the
// state (see PlanEntry.IsStateOnly). Such actions are omitted from human output and need no
// approval.
func (a Action) IsStateOnly() bool {
	return a.Gone || a.StateOnly
}

func (a Action) IsChildResource() bool {
	// Permissions and grants are the only child nodes. Match the suffix rather than count the dots:
	// a state written by an earlier CLI can hold a resource key containing ".", e.g. "resources.jobs.a.b".
	hasChildSuffix := strings.HasSuffix(a.ResourceKey, ".permissions") || strings.HasSuffix(a.ResourceKey, ".grants")
	return hasChildSuffix && strings.Count(a.ResourceKey, ".") >= 3
}

type ActionType string

// Actions are ordered in increasing severity.
// If case of several options, action with highest severity wins.
// Note, Create/Delete are handled explicitly and never compared.
const (
	Undefined ActionType = ""
	Skip      ActionType = "skip"
	Update    ActionType = "update"
	Create    ActionType = "create"
	Recreate  ActionType = "recreate"
	Delete    ActionType = "delete"
)

var actionOrder = map[ActionType]int{
	Undefined: 0,
	Skip:      1,
	Update:    2,
	Create:    3,
	Recreate:  4,
	Delete:    5,
}

// AppliedLine renders the user-facing line reporting that action has been applied
// to resourceKey, e.g. "Created jobs.foo". The past-tense verb is the action name
// plus "d" (create->Created, delete->Deleted, ...), capitalized to match the
// sentence case of other output. "bundle plan" keeps the lower-case present tense,
// so the two are still distinguishable at a glance.
func AppliedLine(resourceKey string, action ActionType) string {
	verb := string(action) + "d"
	return strings.ToUpper(verb[:1]) + verb[1:] + " " + strings.TrimPrefix(resourceKey, "resources.")
}

// RemovedFromStateLine renders the user-facing line reporting that resourceKey
// was removed from deployment state without a confirmed remote deletion.
func RemovedFromStateLine(resourceKey string) string {
	return "Removed " + strings.TrimPrefix(resourceKey, "resources.") + " from state"
}

// GetHigherAction returns the action with higher severity between a and b.
// Actions are ordered by severity in actionOrder map.
func GetHigherAction(a, b ActionType) ActionType {
	if actionOrder[a] > actionOrder[b] {
		return a
	}
	return b
}
