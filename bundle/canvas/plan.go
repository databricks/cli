package canvas

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structpath"
)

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
func planForPage(plan *deployplan.Plan) (pagePlan, error) {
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
			c := pageChange{Action: change.Action}
			// The plan redacts the values of a sensitive field itself. Doing it
			// again here means the page does not depend on that. The plan does
			// not redact a credential given in plain text.
			hidden := isSensitiveField(key, field) || deployplan.IsPlaintextCredential(field)
			var err error
			if c.Old, err = valueForPage(change.Old, hidden); err != nil {
				return pagePlan{}, err
			}
			if c.New, err = valueForPage(change.New, hidden); err != nil {
				return pagePlan{}, err
			}
			if c.Remote, err = valueForPage(change.Remote, hidden); err != nil {
				return pagePlan{}, err
			}
			if reduced.Changes == nil {
				reduced.Changes = map[string]pageChange{}
			}
			reduced.Changes[field] = c
		}
		out.Plan[key] = reduced
	}
	return out, nil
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

// valueForPage returns one side of a change as the page embeds it: masked if
// hidden is set, and otherwise with every credential inside it masked.
func valueForPage(v any, hidden bool) (any, error) {
	if hidden {
		return mask(v), nil
	}
	// A change holds typed values (structs, enums). Their JSON form is what the
	// page embeds, and it has the keys that tell where a credential is.
	encoded, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	// Without UseNumber, an int64 above 2^53 would be rounded.
	decoder.UseNumber()
	var raw any
	if err := decoder.Decode(&raw); err != nil {
		return nil, err
	}
	return maskCredentials(raw), nil
}

// maskCredentials masks the value of every key of v, at any depth, that holds a
// credential in plain text. A block that is added as a whole, such as a served
// entity, is one change, and would otherwise carry the credential inside it.
func maskCredentials(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for key, item := range v {
			if deployplan.IsPlaintextCredential(key) {
				v[key] = mask(item)
			} else {
				v[key] = maskCredentials(item)
			}
		}
	case []any:
		for i, item := range v {
			v[i] = maskCredentials(item)
		}
	}
	return v
}

// mask hides a value. Nothing and the empty string carry no secret and stay,
// so the page can still tell a value that is set from one that is not.
func mask(v any) any {
	if v == nil || v == "" {
		return v
	}
	return deployplan.RedactedValue
}
