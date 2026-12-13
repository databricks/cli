package canvas

import (
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structpath"
)

// redacted stands in for a value the page must not carry.
const redacted = "[redacted]"

// pagePlan is what the page embeds of a plan: for each entry its action and
// the fields that change. It has the shape of the plan's JSON, without the
// rest.
//
// A plan also holds the planned state and the remote state of every resource.
// The page draws neither, and the planned state can hold a sensitive value in
// plain text, so they are left out rather than trusted to be redacted.
type pagePlan struct {
	Plan map[string]pagePlanEntry `json:"plan"`
}

type pagePlanEntry struct {
	Action    deployplan.ActionType `json:"action,omitempty"`
	Gone      bool                  `json:"gone,omitempty"`
	StateOnly bool                  `json:"state_only,omitempty"`
	Changes   map[string]pageChange `json:"changes,omitempty"`
}

type pageChange struct {
	Action deployplan.ActionType `json:"action"`
	Old    any                   `json:"old,omitempty"`
	New    any                   `json:"new,omitempty"`
	Remote any                   `json:"remote,omitempty"`
}

// planForPage reduces plan to what the page draws.
func planForPage(plan *deployplan.Plan) pagePlan {
	out := pagePlan{Plan: make(map[string]pagePlanEntry, len(plan.Plan))}
	for key, entry := range plan.Plan {
		if entry == nil {
			continue
		}
		reduced := pagePlanEntry{
			Action:    entry.Action,
			Gone:      entry.Gone,
			StateOnly: entry.StateOnly,
		}
		for field, change := range entry.Changes {
			if change == nil {
				continue
			}
			c := pageChange{Action: change.Action, Old: change.Old, New: change.New, Remote: change.Remote}
			// The plan redacts these values itself. Doing it again here means the
			// page does not depend on that.
			if isSensitiveField(key, field) {
				c.Old, c.New, c.Remote = mask(c.Old), mask(c.New), mask(c.Remote)
			}
			if reduced.Changes == nil {
				reduced.Changes = map[string]pageChange{}
			}
			reduced.Changes[field] = c
		}
		out.Plan[key] = reduced
	}
	return out
}

// isSensitiveField reports whether field of the plan entry at key, such as
// "resources.secrets.api", is one its resource type declares as sensitive.
func isSensitiveField(key, field string) bool {
	parts := strings.Split(key, ".")
	if len(parts) < 3 || parts[0] != "resources" {
		return false
	}
	path, err := structpath.ParsePath(field)
	if err != nil {
		return false
	}
	for _, rule := range dresources.GetResourceConfig(parts[1]).SensitiveFields {
		if path.HasPatternPrefix(rule.Field) {
			return true
		}
	}
	return false
}

// mask hides a value. Nothing and the empty string carry no secret and stay,
// so the page can still tell a value that is set from one that is not.
func mask(v any) any {
	if v == nil || v == "" {
		return v
	}
	return redacted
}
