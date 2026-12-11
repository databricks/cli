package deployplan

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRemoteValueRecreates(t *testing.T) {
	ref := RemoteValueRef{Field: "name", Ref: "${resources.experiments.e.tags[0].value}", Target: "resources.experiments.e"}
	plan := &Plan{Plan: map[string]*PlanEntry{
		// Recreated because its name took the remote value.
		"resources.models.b": {Action: Recreate, Changes: Changes{"name": {Action: Recreate}}, RemoteValueRefs: []RemoteValueRef{ref}},
		"resources.models.a": {Action: Recreate, Changes: Changes{"name": {Action: Recreate}}, RemoteValueRefs: []RemoteValueRef{ref}},
		// Recreated by a change to another field: the remote value only updates its description.
		"resources.models.other_field": {
			Action:          Recreate,
			Changes:         Changes{"name": {Action: Recreate}, "description": {Action: Update}},
			RemoteValueRefs: []RemoteValueRef{{Field: "description", Ref: ref.Ref, Target: ref.Target}},
		},
		// A recreate on a field containing the referencing one.
		"resources.models.nested": {
			Action:          Recreate,
			Changes:         Changes{"tags": {Action: Recreate}},
			RemoteValueRefs: []RemoteValueRef{{Field: "tags[0].value", Ref: ref.Ref, Target: ref.Target}},
		},
		// Not recreated.
		"resources.models.updated": {Action: Update, Changes: Changes{"name": {Action: Update}}, RemoteValueRefs: []RemoteValueRef{ref}},
		// Recreated with no remote value.
		"resources.models.plain": {Action: Recreate, Changes: Changes{"name": {Action: Recreate}}},
		// The deployed name fits the template: the referenced value changed (an out-of-band tag edit).
		"resources.models.edited": {
			Action:          Recreate,
			Changes:         Changes{"name": {Action: Recreate, Old: "model-initial"}},
			RemoteValueRefs: []RemoteValueRef{{Field: "name", Ref: ref.Ref, Target: ref.Target, Template: "model-" + ref.Ref}},
		},
		// The deployed name does not fit the template: the configuration renamed it.
		"resources.models.renamed": {
			Action:          Recreate,
			Changes:         Changes{"name": {Action: Recreate, Old: "model-initial"}},
			RemoteValueRefs: []RemoteValueRef{{Field: "name", Ref: ref.Ref, Target: ref.Target, Template: "renamed-" + ref.Ref}},
		},
	}}

	var keys []string
	for _, r := range plan.RemoteValueRecreates() {
		keys = append(keys, r.ResourceKey+" "+r.Field)
	}
	assert.Equal(t, []string{
		"resources.models.a name",
		"resources.models.b name",
		"resources.models.edited name",
		"resources.models.nested tags[0].value",
	}, keys)
}
