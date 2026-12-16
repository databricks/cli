package deployplan

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRemoteValueRecreates(t *testing.T) {
	ref := RemoteValueRef{Field: "name", Ref: "${resources.experiments.e.tags[0].value}", Target: "resources.experiments.e"}
	plan := &Plan{Plan: map[string]*PlanEntry{
		// Recreated because its name took the remote value.
		"resources.models.b": {Action: Recreate, Changes: Changes{"name": {Action: Recreate, Old: "changed", New: "initial"}}, RemoteValueRefs: []RemoteValueRef{ref}},
		"resources.models.a": {Action: Recreate, Changes: Changes{"name": {Action: Recreate, Old: "changed", New: "initial"}}, RemoteValueRefs: []RemoteValueRef{ref}},
		// Only the remote copy of the field drifted: the deployed and planned values agree.
		"resources.models.drifted": {
			Action:          Recreate,
			Changes:         Changes{"name": {Action: Recreate, Old: "initial", New: "initial", Remote: "edited"}},
			RemoteValueRefs: []RemoteValueRef{ref},
		},
		// The configuration adds the field with a literal its omitted empty deployed value cannot hold.
		"resources.models.added_to_block": {
			Action:          Recreate,
			Changes:         Changes{"config.table_name_prefix": {Action: Recreate, New: "t-initial"}},
			RemoteValueRefs: []RemoteValueRef{{Field: "config.table_name_prefix", Ref: ref.Ref, Target: ref.Target, Template: "t-" + ref.Ref}},
		},
		// Recreated by a change to another field: the remote value only updates its description.
		"resources.models.other_field": {
			Action:          Recreate,
			Changes:         Changes{"name": {Action: Recreate}, "description": {Action: Update}},
			RemoteValueRefs: []RemoteValueRef{{Field: "description", Ref: ref.Ref, Target: ref.Target}},
		},
		// A recreate on a field containing the referencing one.
		"resources.models.nested": {
			Action:          Recreate,
			Changes:         Changes{"tags": {Action: Recreate, Old: []map[string]any{{"key": "k", "value": "initial"}}}},
			RemoteValueRefs: []RemoteValueRef{{Field: "tags[0].value", Ref: ref.Ref, Target: ref.Target}},
		},
		// The configuration adds the block holding the referencing field.
		"resources.models.added_block": {
			Action:          Recreate,
			Changes:         Changes{"config": {Action: Recreate}},
			RemoteValueRefs: []RemoteValueRef{{Field: "config.catalog_name", Ref: ref.Ref, Target: ref.Target}},
		},
		// The configuration adds the referencing field to a deployed block.
		"resources.models.added_field": {
			Action:          Recreate,
			Changes:         Changes{"config": {Action: Recreate, Old: map[string]any{"other": "x"}}},
			RemoteValueRefs: []RemoteValueRef{{Field: "config.catalog_name", Ref: ref.Ref, Target: ref.Target}},
		},
		// The deployed block holds the field, which the remote value changes.
		"resources.models.in_block": {
			Action:          Recreate,
			Changes:         Changes{"config": {Action: Recreate, Old: map[string]any{"catalog_name": "main-initial"}}},
			RemoteValueRefs: []RemoteValueRef{{Field: "config.catalog_name", Ref: ref.Ref, Target: ref.Target, Template: "main-" + ref.Ref}},
		},
		// The configuration adds a sibling entry; the field keeps its value.
		"resources.models.sibling": {
			Action: Recreate,
			Changes: Changes{"versions": {
				Action: Recreate,
				Old:    []any{"v-initial"},
				New:    []any{"v-initial", "v-other"},
			}},
			RemoteValueRefs: []RemoteValueRef{{Field: "versions[0]", Ref: ref.Ref, Target: ref.Target, Template: "v-" + ref.Ref}},
		},
		// An element added at a key the remote value gives.
		"resources.models.new_member": {
			Action:          Recreate,
			Changes:         Changes{"members[member='initial']": {Action: Recreate}},
			RemoteValueRefs: []RemoteValueRef{{Field: "members[member='initial'].feature_name", Ref: ref.Ref, Target: ref.Target}},
		},
		// Neither side can be read (a key selector into a plan's JSON): still flagged.
		"resources.models.unreadable": {
			Action: Recreate,
			Changes: Changes{"members": {
				Action: Recreate,
				Old:    []any{map[string]any{"feature_name": "initial"}},
				New:    []any{map[string]any{"feature_name": "initial"}, map[string]any{"feature_name": "other"}},
			}},
			RemoteValueRefs: []RemoteValueRef{{Field: "members[member='initial'].feature_name", Ref: ref.Ref, Target: ref.Target}},
		},
		// The deployed field cannot be read, and the template has a literal: still flagged.
		"resources.models.unreadable_template": {
			Action: Recreate,
			Changes: Changes{"members": {
				Action: Recreate,
				Old:    []any{map[string]any{"feature_name": "f-initial"}},
				New:    []any{map[string]any{"feature_name": "f-initial"}, map[string]any{"feature_name": "other"}},
			}},
			RemoteValueRefs: []RemoteValueRef{{Field: "members[member='initial'].feature_name", Ref: ref.Ref, Target: ref.Target, Template: "f-" + ref.Ref}},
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
		"resources.models.in_block config.catalog_name",
		"resources.models.nested tags[0].value",
		"resources.models.new_member members[member='initial'].feature_name",
		"resources.models.unreadable members[member='initial'].feature_name",
		"resources.models.unreadable_template members[member='initial'].feature_name",
	}, keys)
}

func TestFitsTemplate(t *testing.T) {
	for _, tc := range []struct {
		deployed any
		template string
		fits     bool
	}{
		{"anything", "", true},
		{123, "model-${a.b}", true},
		{"model-x", "model-${a.b}", true},
		{"model-", "model-${a.b}", true},
		{"other-x", "model-${a.b}", false},
		{"job-model-x", "job-${a.b}-${c.d}", true},
		{"x-job-y", "${a.b}-job-${c.d}", true},
		{"x-jo", "${a.b}-job-${c.d}", false},
		{"ab", "a${x.y}ba", false},
		{"aba", "a${x.y}ba", true},
		{"lit-${a.b}-x", "lit-$${a.b}-${c.d}", true},
		{"lit-y-x", "lit-$${a.b}-${c.d}", false},
		{"plain", "plain", true},
	} {
		assert.Equal(t, tc.fits, fitsTemplate(tc.deployed, tc.template), "%v %q", tc.deployed, tc.template)
	}
}
