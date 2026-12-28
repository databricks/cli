package direct

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/deployplan/plantext"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secretLiteral = "dummy-credential"

func secretAdapter(t *testing.T) *dresources.Adapter {
	t.Helper()
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	adapter, ok := adapters["secrets"]
	require.True(t, ok)
	return adapter
}

// syncedRoot gives a Go-literal config the dynamic value that a loaded bundle has, which GetResourceConfig reads.
func syncedRoot(t *testing.T, root *config.Root) *config.Root {
	t.Helper()
	require.NoError(t, root.Mutate(func(v dyn.Value) (dyn.Value, error) { return v, nil }))
	return root
}

// TestRedactPlanEntryRedactsNewStateAndChanges checks that the literal is absent from the new_state
// and changes of a plan entry, and that the non-sensitive fields are kept.
func TestRedactPlanEntryRedactsNewStateAndChanges(t *testing.T) {
	adapter := secretAdapter(t)

	newState := &structvar.StructVarJSON{}
	var err error
	newState.Value, err = json.Marshal(map[string]any{
		"name":         "s",
		"catalog_name": "main",
		"schema_name":  "default",
		"value":        secretLiteral,
	})
	require.NoError(t, err)

	entry := &deployplan.PlanEntry{
		Action:   deployplan.Update,
		NewState: newState,
		Changes: deployplan.Changes{
			"value": {Action: deployplan.Update, Old: "", New: secretLiteral, Remote: secretLiteral},
			"name":  {Action: deployplan.Skip, Old: "s", New: "s", Remote: "s"},
		},
	}

	require.NoError(t, redactPlanEntry(adapter, entry))

	out, err := json.Marshal(entry)
	require.NoError(t, err)
	assert.NotContains(t, string(out), secretLiteral)

	var redacted struct {
		NewState struct {
			Value map[string]any `json:"value"`
		} `json:"new_state"`
	}
	require.NoError(t, json.Unmarshal(out, &redacted))
	assert.Equal(t, "[redacted]", redacted.NewState.Value["value"])
	assert.Equal(t, "main", redacted.NewState.Value["catalog_name"])
	assert.Equal(t, "[redacted]", entry.Changes["value"].New)
	assert.Equal(t, "s", entry.Changes["name"].New)
}

func secretRoot(t *testing.T, value string, variables map[string]*variable.Variable) *config.Root {
	t.Helper()
	root := &config.Root{
		Variables: variables,
		Resources: config.Resources{
			Secrets: map[string]*resources.Secret{
				"s": {Secret: catalog.Secret{Name: "s", Value: value}},
			},
		},
	}
	return syncedRoot(t, root)
}

// Secrets currently override value changes before state-only classification. Construct one to
// protect the persistence path if a sensitive field is classified as state-only.
func TestStateOnlySensitiveValueIsRedactedAndRestored(t *testing.T) {
	adapter := secretAdapter(t)
	const key = "resources.secrets.s"
	const id = "main.default.s"

	value, err := json.Marshal(&catalog.Secret{Name: "s", CatalogName: "main", SchemaName: "default", Value: secretLiteral})
	require.NoError(t, err)
	entry := &deployplan.PlanEntry{
		Action:    deployplan.Update,
		StateOnly: true,
		NewState:  &structvar.StructVarJSON{Value: value},
		RemoteState: &catalog.Secret{
			Value:          secretLiteral,
			EffectiveValue: secretLiteral,
		},
		Changes: deployplan.Changes{
			"value": {Action: deployplan.Update, StateOnly: true, Reason: deployplan.ReasonRemoteAlreadySet, New: secretLiteral, Remote: secretLiteral},
		},
	}
	require.NoError(t, redactPlanEntry(adapter, entry))
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: entry}}
	var text bytes.Buffer
	_, err = plantext.Render(t.Context(), &text, plan, plantext.Options{Detail: plantext.SkippedFields})
	require.NoError(t, err)
	assert.NotContains(t, text.String(), secretLiteral)
	assert.Contains(t, text.String(), "state only")

	data, err := json.Marshal(plan)
	require.NoError(t, err)
	assert.NotContains(t, string(data), secretLiteral)
	var saved deployplan.Plan
	require.NoError(t, json.Unmarshal(data, &saved))
	states, _, errs := restoreSavedPlanStates(secretRoot(t, secretLiteral, nil), &saved, func(string) (*dresources.Adapter, error) {
		return adapter, nil
	})
	require.Empty(t, errs)
	restored := states[key].Value.(*catalog.Secret)
	require.Equal(t, secretLiteral, restored.Value)

	path := filepath.Join(t.TempDir(), "resources.json")
	seedDeploymentState(t, path, key, id, &catalog.Secret{Name: "s", Comment: "keep"}, nil)
	db := &dstate.DeploymentState{}
	require.NoError(t, db.Open(t.Context(), path, dstate.WritingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	d := &DeploymentUnit{ResourceKey: key, Adapter: adapter}
	require.NoError(t, d.RecordState(t.Context(), db, id, restored, saved.Plan[key]))
	wal, err := os.ReadFile(path + ".wal")
	require.NoError(t, err)
	assert.NotContains(t, string(wal), secretLiteral)
	assert.NotContains(t, string(wal), deployplan.RedactedValue)
	stored := finalizedStateEntry(t, db, path, key)
	assert.NotContains(t, string(stored.State), secretLiteral)
	assert.NotContains(t, string(stored.State), deployplan.RedactedValue)
	var got catalog.Secret
	require.NoError(t, json.Unmarshal(stored.State, &got))
	assert.Empty(t, got.Value)
	assert.Equal(t, "keep", got.Comment)
}

const (
	msgValueMissing = "resource resources.secrets.s: the config has no value for sensitive field value; set the variable it uses with --var or BUNDLE_VAR_<name>"
	msgNotInConfig  = "resource resources.secrets.gone is not in the config; run 'bundle plan' again"
	msgUnplannedRef = "resource resources.secrets.s: sensitive field value now references resources.catalogs.c, which the saved plan does not depend on; run 'bundle plan' again"
)

// TestRestoreSensitiveFields checks the value a saved plan's sensitive field is restored to: what a
// plain deploy sends from the same config. A reference is kept for apply to resolve, and an escaped
// reference is sent as the literal it escapes.
func TestRestoreSensitiveFields(t *testing.T) {
	adapter := secretAdapter(t)

	tests := []struct {
		name        string
		resourceKey string
		planned     string
		configValue string
		wantValue   string
		wantRefs    map[string]string
		plannedRefs map[string]string
		dependsOn   []deployplan.DependsOnEntry
		wantErr     string
	}{
		{
			name:        "redaction marker is replaced by the config value",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			configValue: secretLiteral,
			wantValue:   secretLiteral,
		},
		{
			name:        "plaintext from a plan saved by an older CLI is replaced by the config value",
			resourceKey: "resources.secrets.s",
			planned:     "stale-plaintext",
			configValue: secretLiteral,
			wantValue:   secretLiteral,
		},
		{
			name:        "zero in the plan but set in the config is restored",
			resourceKey: "resources.secrets.s",
			planned:     "",
			configValue: secretLiteral,
			wantValue:   secretLiteral,
		},
		{
			name:        "zero in both is skipped",
			resourceKey: "resources.secrets.s",
			planned:     "",
			configValue: "",
			wantValue:   "",
		},
		{
			name:        "non-zero in the plan with an empty config value is an error",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			configValue: "",
			wantErr:     msgValueMissing,
		},
		{
			name:        "non-zero in the plan with the resource missing from config is an error",
			resourceKey: "resources.secrets.gone",
			planned:     deployplan.RedactedValue,
			configValue: secretLiteral,
			wantErr:     msgNotInConfig,
		},
		{
			name:        "a reference in the config is kept for apply to resolve",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			configValue: "${resources.catalogs.c.name}",
			wantValue:   "${resources.catalogs.c.name}",
			wantRefs:    map[string]string{"value": "${resources.catalogs.c.name}"},
			dependsOn:   []deployplan.DependsOnEntry{{Node: "resources.catalogs.c", Label: "${resources.catalogs.c.name}"}},
		},
		{
			name:        "a reference the plan does not depend on is an error",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			configValue: "${resources.catalogs.c.name}",
			wantErr:     msgUnplannedRef,
		},
		{
			name:        "a reference the plan had is dropped when the config has a literal",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			plannedRefs: map[string]string{"value": "${resources.catalogs.c.name}"},
			configValue: secretLiteral,
			wantValue:   secretLiteral,
			dependsOn:   []deployplan.DependsOnEntry{{Node: "resources.catalogs.c", Label: "${resources.catalogs.c.name}"}},
		},
		{
			name:        "an escaped reference is sent as the literal it escapes",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			configValue: "pre-$${x}",
			wantValue:   "pre-${x}",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := secretRoot(t, tc.configValue, nil)
			planned := &structvar.StructVar{Value: &catalog.Secret{Name: "s", Value: tc.planned}, Refs: tc.plannedRefs}
			err := restoreSensitiveFields(adapter, tc.resourceKey, tc.dependsOn, planned, root)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			secret := planned.Value.(*catalog.Secret)
			assert.Equal(t, tc.wantValue, secret.Value)
			assert.Empty(t, secret.EffectiveValue)
			if tc.wantRefs == nil {
				assert.Empty(t, planned.Refs)
			} else {
				assert.Equal(t, tc.wantRefs, planned.Refs)
			}
		})
	}
}

func TestCheckSensitivePlanValues(t *testing.T) {
	sensitive := true
	variables := map[string]*variable.Variable{
		"api_credential": {Sensitive: &sensitive},
		"target_schema":  {},
	}
	secretPlan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.secrets.s": {NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"s","value":"[redacted]"}`)}},
	}}
	zeroPlan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.secrets.s": {NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"s"}`)}},
	}}
	jobsPlan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.j": {NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"j"}`)}},
	}}

	tests := []struct {
		name    string
		root    *config.Root
		plan    *deployplan.Plan
		wantErr string
	}{
		{
			name: "plan without sensitive resources needs nothing",
			root: secretRoot(t, "", variables),
			plan: jobsPlan,
		},
		{
			name: "sensitive value set in the config passes",
			root: secretRoot(t, secretLiteral, variables),
			plan: secretPlan,
		},
		{
			name: "zero in the plan and set in the config passes",
			root: secretRoot(t, secretLiteral, variables),
			plan: zeroPlan,
		},
		{
			name:    "empty config value is reported",
			root:    secretRoot(t, "", variables),
			plan:    secretPlan,
			wantErr: msgValueMissing,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			errs := CheckSensitivePlanValues(t.Context(), tc.root, nil, tc.plan)
			if tc.wantErr == "" {
				assert.Empty(t, errs)
				return
			}
			require.Len(t, errs, 1)
			assert.EqualError(t, errs[0], tc.wantErr)
		})
	}
}

// TestCheckSensitivePlanValuesOneErrorPerResource checks that each resource with a missing value gets its
// own error, and that a resource missing from the config is reported once.
func TestCheckSensitivePlanValuesOneErrorPerResource(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Secrets: map[string]*resources.Secret{
			"a": {Secret: catalog.Secret{Name: "a"}},
			"b": {Secret: catalog.Secret{Name: "b"}},
		},
	}})
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.secrets.a":    {NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"a","value":"[redacted]"}`)}},
		"resources.secrets.b":    {NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"b","value":"[redacted]"}`)}},
		"resources.secrets.gone": {NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"gone","value":"[redacted]"}`)}},
	}}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 3)
	assert.EqualError(t, errs[0], "resource resources.secrets.a: the config has no value for sensitive field value; set the variable it uses with --var or BUNDLE_VAR_<name>")
	assert.EqualError(t, errs[1], "resource resources.secrets.b: the config has no value for sensitive field value; set the variable it uses with --var or BUNDLE_VAR_<name>")
	assert.EqualError(t, errs[2], msgNotInConfig)
}

// TestRedactPlanEntryDropsSensitiveRefs checks that a reference left in a sensitive field is not written
// to the plan, since its template would show the secret, and that the state cache's map keeps it.
func TestRedactPlanEntryDropsSensitiveRefs(t *testing.T) {
	adapter := secretAdapter(t)
	refs := map[string]string{"value": "dummy-credential-${resources.catalogs.c.id}"}

	entry := &deployplan.PlanEntry{
		Action: deployplan.Create,
		NewState: &structvar.StructVarJSON{
			Value: []byte(`{"name":"s","value":"dummy-credential-${resources.catalogs.c.id}"}`),
			Refs:  refs,
		},
	}

	require.NoError(t, redactPlanEntry(adapter, entry))

	out, err := json.Marshal(entry)
	require.NoError(t, err)
	assert.NotContains(t, string(out), "dummy-credential")
	assert.Empty(t, entry.NewState.Refs)
	assert.Equal(t, "dummy-credential-${resources.catalogs.c.id}", refs["value"])
}

// TestResolveReferencesAfterApplyKeepsRedactedEntry checks that apply resolving a reference does not write
// the resolved value back into the plan entry, which would put the secret back into memory after redaction.
func TestResolveReferencesAfterApplyKeepsRedactedEntry(t *testing.T) {
	b := &DeploymentBundle{Plan: deployplan.NewPlanDirect()}
	b.Plan.Plan["resources.catalogs.c"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	b.RemoteStateCache.Store("resources.catalogs.c", &catalog.CatalogInfo{Name: "resolved-name"})

	redactedJSON := []byte(`{"name":"s","value":"[redacted]"}`)
	entry := &deployplan.PlanEntry{Action: deployplan.Create, NewState: &structvar.StructVarJSON{Value: redactedJSON}}
	b.StateCache.Store("resources.secrets.s", &structvar.StructVar{
		Value: &catalog.Secret{Name: "s"},
		Refs:  map[string]string{"value": "${resources.catalogs.c.name}"},
	})

	require.True(t, b.resolveReferences(t.Context(), "resources.secrets.s", entry, "cannot create", false))

	sv, ok := b.StateCache.Load("resources.secrets.s")
	require.True(t, ok)
	assert.Equal(t, "resolved-name", sv.Value.(*catalog.Secret).Value)
	assert.JSONEq(t, string(redactedJSON), string(entry.NewState.Value))
}

// TestCheckSensitivePlanValuesKeepsPlanRefs checks that the check resolves a saved plan's references on
// copies, so the plan entry still holds the reference after the check and apply can restore it.
func TestCheckSensitivePlanValuesKeepsPlanRefs(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Catalogs: map[string]*resources.Catalog{"c": {CreateCatalog: catalog.CreateCatalog{Name: "c"}}},
		Secrets:  map[string]*resources.Secret{"s": {Secret: catalog.Secret{Name: "s", Value: "${resources.catalogs.c.name}"}}},
	}})
	wantRefs := map[string]string{
		"value":   "${resources.catalogs.c.name}",
		"comment": "c-${resources.catalogs.c.name}",
	}
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.catalogs.c"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.secrets.s"] = &deployplan.PlanEntry{NewState: &structvar.StructVarJSON{
		Value: []byte(`{"name":"s","value":"[redacted]","comment":"c-${resources.catalogs.c.name}"}`),
		Refs:  maps.Clone(wantRefs),
	}, DependsOn: []deployplan.DependsOnEntry{{Node: "resources.catalogs.c", Label: "${resources.catalogs.c.name}"}}}

	require.Empty(t, CheckSensitivePlanValues(t.Context(), root, nil, plan))
	assert.Equal(t, wantRefs, plan.Plan["resources.secrets.s"].NewState.Refs)
}

// TestRestoreLeavesRedactedRemoteFieldForApply checks that a reference to a sensitive field of an unchanged
// secret is not resolved from the redacted remote state the plan carries. Apply reads it after the refresh.
func TestRestoreLeavesRedactedRemoteFieldForApply(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Secrets: map[string]*resources.Secret{
			"sec_a": {Secret: catalog.Secret{Name: "sec_a", Value: "credential"}},
			"sec_b": {Secret: catalog.Secret{Name: "sec_b", Value: "${resources.secrets.sec_a.effective_value}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.secrets.sec_a"] = &deployplan.PlanEntry{
		Action:      deployplan.Skip,
		RemoteState: map[string]any{"name": "sec_a", "effective_value": deployplan.RedactedValue},
	}
	plan.Plan["resources.secrets.sec_b"] = &deployplan.PlanEntry{
		Action:   deployplan.Create,
		NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"sec_b","value":"[redacted]"}`)},
		DependsOn: []deployplan.DependsOnEntry{
			{Node: "resources.secrets.sec_a", Label: "${resources.secrets.sec_a.effective_value}"},
		},
	}

	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	b := &DeploymentBundle{Adapters: adapters, Plan: plan}
	states, resolve, errs := restoreSavedPlanStates(root, plan, b.getAdapterForKey)
	require.Empty(t, errs)
	for resourceKey, sv := range states {
		b.StateCache.Store(resourceKey, sv)
	}
	_, errs = b.planRemoteStates(plan)
	require.Empty(t, errs)
	unresolved, resolveErrs := b.resolvePlanRefs(t.Context(), plan, resolve, b.restoreLookup(nil))
	require.Empty(t, resolveErrs)
	require.Empty(t, unresolved)

	sv, ok := b.StateCache.Load("resources.secrets.sec_b")
	require.True(t, ok)
	assert.Equal(t, "${resources.secrets.sec_a.effective_value}", sv.Refs["value"])
	assert.NotEqual(t, deployplan.RedactedValue, sv.Value.(*catalog.Secret).Value)
}

func TestUnplannedReference(t *testing.T) {
	dependsOn := []deployplan.DependsOnEntry{{Node: "resources.jobs.j"}}
	tests := []struct {
		name string
		ref  string
		want string
		ok   bool
	}{
		{
			name: "planned resource",
			ref:  "${resources.jobs.j.id}",
		},
		{
			name: "resource the plan does not depend on",
			ref:  "${resources.secrets.s.value}",
			want: "resources.secrets.s",
			ok:   true,
		},
		{
			name: "build output is not a plan dependency",
			ref:  "${artifacts.test_artifact.build}",
		},
		{
			name: "not a resource",
			ref:  "${bundle.name}",
			want: "bundle.name",
			ok:   true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := unplannedReference(dependsOn, tc.ref)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestCheckSensitivePlanValuesSkipsFailedReference checks that a secret that refers to a secret whose own restore
// failed is not reported as missing from the config. The referenced secret's error is the one to report.
func TestCheckSensitivePlanValuesSkipsFailedReference(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Secrets: map[string]*resources.Secret{
			"sec_a": {Secret: catalog.Secret{Name: "sec_a"}},
			"sec_b": {Secret: catalog.Secret{Name: "sec_b", Value: "${resources.secrets.sec_a.value}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.secrets.sec_a"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"sec_a","value":"[redacted]"}`)},
	}
	plan.Plan["resources.secrets.sec_b"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"sec_b","value":"[redacted]"}`)},
		DependsOn: []deployplan.DependsOnEntry{
			{Node: "resources.secrets.sec_a", Label: "${resources.secrets.sec_a.value}"},
		},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.EqualError(t, errs[0], "resource resources.secrets.sec_a: the config has no value for sensitive field value; set the variable it uses with --var or BUNDLE_VAR_<name>")
}

// TestCheckSensitivePlanValuesRefusesBuildOutput checks that a build output in a sensitive field of a planned
// resource is refused before any upload. deploy --plan does not run the build, so the value cannot be resolved there.
func TestCheckSensitivePlanValuesRefusesBuildOutput(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Secrets: map[string]*resources.Secret{
			"s": {Secret: catalog.Secret{Name: "s", Value: "${artifacts.test_artifact.build}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.secrets.s"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"s","value":"[redacted]"}`)},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.EqualError(t, errs[0], "resource resources.secrets.s: sensitive field value references build output ${artifacts.test_artifact.build}; deploy --plan cannot use a build output in a sensitive field, so run 'bundle deploy' without --plan")
}

// TestCheckSensitivePlanValuesRefusesUnplannedUnchangedReference checks that an unchanged secret whose sensitive
// field gained a reference after planning is refused, as a planned secret is. The reference is not in the plan's
// depends_on, so apply would not order the referenced secret before the unchanged one.
func TestCheckSensitivePlanValuesRefusesUnplannedUnchangedReference(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Secrets: map[string]*resources.Secret{
			"c": {Secret: catalog.Secret{Name: "c", Value: "literal"}},
			"u": {Secret: catalog.Secret{Name: "u", Value: "${resources.secrets.c.value}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.secrets.c"] = &deployplan.PlanEntry{
		Action:   deployplan.Create,
		NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"c","value":"[redacted]"}`)},
	}
	plan.Plan["resources.secrets.u"] = &deployplan.PlanEntry{Action: deployplan.Skip}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.EqualError(t, errs[0], "resource resources.secrets.u: sensitive field value now references resources.secrets.c, which the saved plan does not depend on; run 'bundle plan' again")

	plan.Plan["resources.secrets.u"].DependsOn = []deployplan.DependsOnEntry{
		{Node: "resources.secrets.c", Label: "${resources.secrets.c.value}"},
	}
	assert.Empty(t, CheckSensitivePlanValues(t.Context(), root, nil, plan))
}

// TestCheckSensitivePlanValuesAllowsUnplannedReferenceOutsideSensitiveFields checks that a reference a secret gains
// in a non-sensitive field after planning is not refused: an unchanged secret whose sensitive fields hold no
// reference is not resolved, so the reference is never sent.
func TestCheckSensitivePlanValuesAllowsUnplannedReferenceOutsideSensitiveFields(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Secrets: map[string]*resources.Secret{
			"c": {Secret: catalog.Secret{Name: "c", Value: "literal"}},
			"u": {Secret: catalog.Secret{Name: "u", Value: "literal", Comment: "${resources.secrets.c.value}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.secrets.c"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.secrets.u"] = &deployplan.PlanEntry{Action: deployplan.Skip}

	assert.Empty(t, CheckSensitivePlanValues(t.Context(), root, nil, plan))
}

// TestCheckSensitivePlanValuesRefusesUploadedLibraryPath checks that a secret that takes the path of a library of an
// unchanged job is refused: the build replaces the local path with the uploaded one, and deploy --plan does not run
// the build. A reference to a field the build does not change is still resolved.
func TestCheckSensitivePlanValuesRefusesUploadedLibraryPath(t *testing.T) {
	job := &resources.Job{}
	job.Name = "j"
	job.Tasks = []jobs.Task{{
		TaskKey:   "main",
		Libraries: []compute.Library{{Whl: "./dist/my_test_code-0.0.1-py3-none-any.whl"}},
	}}
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Jobs: map[string]*resources.Job{"j": job},
		Secrets: map[string]*resources.Secret{
			"s": {Secret: catalog.Secret{Name: "s", Value: "${resources.jobs.j.tasks[0].libraries[0].whl}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.jobs.j"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.secrets.s"] = &deployplan.PlanEntry{
		Action:    deployplan.Create,
		NewState:  &structvar.StructVarJSON{Value: []byte(`{"name":"s","value":"[redacted]"}`)},
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.j", Label: "${resources.jobs.j.tasks[0].libraries[0].whl}"}},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.EqualError(t, errs[0], "resource resources.secrets.s: field value references resources.jobs.j.tasks[0].libraries[0].whl, which the build uploads; deploy --plan does not run the build, so run 'bundle deploy' without --plan")

	root = syncedRoot(t, &config.Root{Resources: config.Resources{
		Jobs: map[string]*resources.Job{"j": job},
		Secrets: map[string]*resources.Secret{
			"s": {Secret: catalog.Secret{Name: "s", Value: "${resources.jobs.j.name}"}},
		},
	}})
	assert.Empty(t, CheckSensitivePlanValues(t.Context(), root, nil, plan))
}

// TestCheckSensitivePlanValuesRefusesUploadedLibraryPathWithTerraformNames checks that a reference spelled with the
// Terraform field names is refused like its DABs spelling: the restore resolves both to the same library field.
func TestCheckSensitivePlanValuesRefusesUploadedLibraryPathWithTerraformNames(t *testing.T) {
	job := &resources.Job{}
	job.Name = "j"
	job.Tasks = []jobs.Task{{
		TaskKey:   "main",
		Libraries: []compute.Library{{Whl: "./dist/my_test_code-0.0.1-py3-none-any.whl"}},
	}}
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Jobs: map[string]*resources.Job{"j": job},
		Secrets: map[string]*resources.Secret{
			"s": {Secret: catalog.Secret{Name: "s", Value: "${resources.jobs.j.task[0].library[0].whl}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.jobs.j"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.secrets.s"] = &deployplan.PlanEntry{
		Action:    deployplan.Create,
		NewState:  &structvar.StructVarJSON{Value: []byte(`{"name":"s","value":"[redacted]"}`)},
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.j", Label: "${resources.jobs.j.task[0].library[0].whl}"}},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.EqualError(t, errs[0], "resource resources.secrets.s: field value references resources.jobs.j.task[0].library[0].whl, which the build uploads; deploy --plan does not run the build, so run 'bundle deploy' without --plan")
}

// TestCheckSensitivePlanValuesAllowsLibraryPathThatBuildKeeps checks that a reference to a library path the build
// leaves unchanged is not refused: a workspace path in a task library, and an environment dependency that is a
// package name, a Maven coordinate or a padded package spec. All are sent as the config holds them.
func TestCheckSensitivePlanValuesAllowsLibraryPathThatBuildKeeps(t *testing.T) {
	for _, tc := range []struct {
		ref string
		dep string
	}{
		{
			ref: "${resources.jobs.j.tasks[0].libraries[0].whl}",
			dep: "requests==2.31.0",
		},
		{
			ref: "${resources.jobs.j.environments[0].spec.dependencies[1]}",
			dep: "requests==2.31.0",
		},
		{
			ref: "${resources.jobs.j.environments[0].spec.dependencies[1]}",
			dep: "com.databricks:spark-xml_2.12:0.17.0",
		},
		{
			ref: "${resources.jobs.j.environments[0].spec.dependencies[1]}",
			dep: " azure-communication-email==1.0.0b1",
		},
	} {
		job := &resources.Job{}
		job.Name = "j"
		job.Tasks = []jobs.Task{{
			TaskKey:   "main",
			Libraries: []compute.Library{{Whl: "/Volumes/main/default/libs/my_test_code-0.0.1-py3-none-any.whl"}},
		}}
		job.Environments = []jobs.JobEnvironment{{
			EnvironmentKey: "env",
			Spec:           &compute.Environment{Dependencies: []string{"requests==2.31.0", tc.dep}},
		}}
		root := syncedRoot(t, &config.Root{Resources: config.Resources{
			Jobs: map[string]*resources.Job{"j": job},
			Secrets: map[string]*resources.Secret{
				"s": {Secret: catalog.Secret{Name: "s", Value: tc.ref}},
			},
		}})
		plan := deployplan.NewPlanDirect()
		plan.Plan["resources.jobs.j"] = &deployplan.PlanEntry{Action: deployplan.Skip}
		plan.Plan["resources.secrets.s"] = &deployplan.PlanEntry{
			Action:    deployplan.Create,
			NewState:  &structvar.StructVarJSON{Value: []byte(`{"name":"s","value":"[redacted]"}`)},
			DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.j", Label: tc.ref}},
		}

		assert.Empty(t, CheckSensitivePlanValues(t.Context(), root, nil, plan), "%s = %q", tc.ref, tc.dep)
	}
}

// TestCheckSensitivePlanValuesRefusesUploadedEnvironmentDependency checks that a local wheel in environment
// dependencies is refused like a task library wheel: the build uploads both. A Maven coordinate and a padded
// package spec at the same place are sent unchanged, so they are not refused (see
// TestCheckSensitivePlanValuesAllowsLibraryPathThatBuildKeeps).
func TestCheckSensitivePlanValuesRefusesUploadedEnvironmentDependency(t *testing.T) {
	ref := "${resources.jobs.j.environments[0].spec.dependencies[1]}"
	job := &resources.Job{}
	job.Name = "j"
	job.Environments = []jobs.JobEnvironment{{
		EnvironmentKey: "env",
		Spec:           &compute.Environment{Dependencies: []string{"requests==2.31.0", "./dist/my_test_code-0.0.1-py3-none-any.whl"}},
	}}
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Jobs: map[string]*resources.Job{"j": job},
		Secrets: map[string]*resources.Secret{
			"s": {Secret: catalog.Secret{Name: "s", Value: ref}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.jobs.j"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.secrets.s"] = &deployplan.PlanEntry{
		Action:    deployplan.Create,
		NewState:  &structvar.StructVarJSON{Value: []byte(`{"name":"s","value":"[redacted]"}`)},
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.j", Label: ref}},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.EqualError(t, errs[0], "resource resources.secrets.s: field value references resources.jobs.j.environments[0].spec.dependencies[1], which the build uploads; deploy --plan does not run the build, so run 'bundle deploy' without --plan")
}

// unchangedApp returns the config and plan entry of an unchanged app whose env value holds a build output,
// a field the API does not return: the shape a reference must be refused for.
func unchangedApp() (*resources.App, *deployplan.PlanEntry) {
	return &resources.App{
		Name:           "app",
		SourceCodePath: "./app",
		Config: &resources.AppConfig{
			Command: []string{"python", "app.py"},
			Env:     []resources.AppEnvVar{{Name: "V", Value: "${artifacts.test_artifact.build}"}},
		},
	}, &deployplan.PlanEntry{Action: deployplan.Skip}
}

// TestCheckSensitivePlanValuesSkipsFailedRestoreDependents checks that only the failed restore is
// reported: a secret two references away from the failure is not refused for the input-only field it
// holds, since its resolution is skipped along with its dependency's.
func TestCheckSensitivePlanValuesSkipsFailedRestoreDependents(t *testing.T) {
	appConfig, appEntry := unchangedApp()
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Apps: map[string]*resources.App{"app": appConfig},
		Secrets: map[string]*resources.Secret{
			"sec_a": {Secret: catalog.Secret{Name: "sec_a"}},
			"sec_b": {Secret: catalog.Secret{Name: "sec_b", Value: "${resources.secrets.sec_a.value}"}},
			"sec_c": {Secret: catalog.Secret{Name: "sec_c", Value: "${resources.apps.app.config.env[0].value}", Comment: "${resources.secrets.sec_b.name}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.apps.app"] = appEntry
	plan.Plan["resources.secrets.sec_a"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"sec_a","value":"[redacted]"}`)},
	}
	plan.Plan["resources.secrets.sec_b"] = &deployplan.PlanEntry{
		NewState:  &structvar.StructVarJSON{Value: []byte(`{"name":"sec_b","value":"[redacted]"}`)},
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.secrets.sec_a", Label: "${resources.secrets.sec_a.value}"}},
	}
	plan.Plan["resources.secrets.sec_c"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{
			Value: []byte(`{"name":"sec_c","value":"[redacted]","comment":"[redacted]"}`),
			Refs:  map[string]string{"comment": "${resources.secrets.sec_b.name}"},
		},
		DependsOn: []deployplan.DependsOnEntry{
			{Node: "resources.apps.app", Label: "${resources.apps.app.config.env[0].value}"},
			{Node: "resources.secrets.sec_b", Label: "${resources.secrets.sec_b.name}"},
		},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.EqualError(t, errs[0], "resource resources.secrets.sec_a: the config has no value for sensitive field value; set the variable it uses with --var or BUNDLE_VAR_<name>")
}

// TestCheckSensitivePlanValuesSkipsFailedResolutionDependents checks that a secret whose dependency's
// references fail to resolve is not refused for the input-only field it holds: the dependency's error
// is the one to report.
func TestCheckSensitivePlanValuesSkipsFailedResolutionDependents(t *testing.T) {
	appConfig, appEntry := unchangedApp()
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Apps: map[string]*resources.App{"app": appConfig},
		Secrets: map[string]*resources.Secret{
			"sec_a": {Secret: catalog.Secret{Name: "sec_a", Value: "credential"}},
			"sec_b": {Secret: catalog.Secret{Name: "sec_b", Value: "${resources.secrets.sec_a.nonexistent}"}},
			"sec_c": {Secret: catalog.Secret{Name: "sec_c", Value: "${resources.apps.app.config.env[0].value}", Comment: "${resources.secrets.sec_b.name}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.apps.app"] = appEntry
	plan.Plan["resources.secrets.sec_a"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.secrets.sec_b"] = &deployplan.PlanEntry{
		NewState:  &structvar.StructVarJSON{Value: []byte(`{"name":"sec_b","value":"[redacted]"}`)},
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.secrets.sec_a", Label: "${resources.secrets.sec_a.nonexistent}"}},
	}
	plan.Plan["resources.secrets.sec_c"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{
			Value: []byte(`{"name":"sec_c","value":"[redacted]","comment":"[redacted]"}`),
			Refs:  map[string]string{"comment": "${resources.secrets.sec_b.name}"},
		},
		DependsOn: []deployplan.DependsOnEntry{
			{Node: "resources.apps.app", Label: "${resources.apps.app.config.env[0].value}"},
			{Node: "resources.secrets.sec_b", Label: "${resources.secrets.sec_b.name}"},
		},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.Contains(t, errs[0].Error(), "resource resources.secrets.sec_b: cannot resolve")
	assert.Contains(t, errs[0].Error(), "nonexistent")
}

// TestCheckSensitivePlanValuesSkipsOwnFailedResolution checks that a secret whose own reference
// resolution fails is not also refused for the input-only field it holds: the resolution error is
// the one to report.
func TestCheckSensitivePlanValuesSkipsOwnFailedResolution(t *testing.T) {
	appConfig, appEntry := unchangedApp()
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Apps: map[string]*resources.App{"app": appConfig},
		Secrets: map[string]*resources.Secret{
			"sec_a": {Secret: catalog.Secret{Name: "sec_a", Value: "credential"}},
			"sec_b": {Secret: catalog.Secret{Name: "sec_b", Value: "${resources.secrets.sec_a.nonexistent}", Comment: "${resources.apps.app.config.env[0].value}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.apps.app"] = appEntry
	plan.Plan["resources.secrets.sec_a"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.secrets.sec_b"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{
			Value: []byte(`{"name":"sec_b","value":"[redacted]","comment":"[redacted]"}`),
			Refs:  map[string]string{"comment": "${resources.apps.app.config.env[0].value}"},
		},
		DependsOn: []deployplan.DependsOnEntry{
			{Node: "resources.secrets.sec_a", Label: "${resources.secrets.sec_a.nonexistent}"},
			{Node: "resources.apps.app", Label: "${resources.apps.app.config.env[0].value}"},
		},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.Contains(t, errs[0].Error(), "resource resources.secrets.sec_b: cannot resolve")
	assert.Contains(t, errs[0].Error(), "nonexistent")
}

// TestCheckSensitivePlanValuesStillDelaysCreatedID checks that the id of a resource the plan creates
// stays delayed even with a state to read: the reference that reads it from the unchanged app's
// input-only field is refused, since apply would read it from the app's remote state, which never
// carries the field.
func TestCheckSensitivePlanValuesStillDelaysCreatedID(t *testing.T) {
	appConfig, appEntry := unchangedApp()
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Apps: map[string]*resources.App{"app": appConfig},
		Jobs: map[string]*resources.Job{"j": {Name: "j"}},
		Secrets: map[string]*resources.Secret{
			"s": {Secret: catalog.Secret{Name: "s", Value: "${resources.apps.app.config.env[0].value}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.apps.app"] = appEntry
	plan.Plan["resources.jobs.j"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"j"}`)},
	}
	plan.Plan["resources.secrets.s"] = &deployplan.PlanEntry{
		NewState:  &structvar.StructVarJSON{Value: []byte(`{"name":"s","value":"[redacted]"}`)},
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.apps.app", Label: "${resources.apps.app.config.env[0].value}"}},
	}

	errs := CheckSensitivePlanValues(t.Context(), root, nil, plan)
	require.Len(t, errs, 1)
	assert.Contains(t, errs[0].Error(), "resource resources.secrets.s: field value references resources.apps.app.config.env[0].value, which the API does not return")
}

// TestRestoreReportsBadPlanValuesPerResource checks that a new_state or remote_state a helper cannot
// load is reported once per resource, so one bad value does not hide another.
func TestRestoreReportsBadPlanValuesPerResource(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Jobs: map[string]*resources.Job{
			"j":  {Name: "j"},
			"j2": {Name: "j2"},
		},
	}})
	plan := deployplan.NewPlanDirect()
	// timeout_seconds is an int field: a string cannot load, and the remote state of j2 fails the same way.
	plan.Plan["resources.jobs.j"] = &deployplan.PlanEntry{
		NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"j","timeout_seconds":"abc"}`)},
	}
	plan.Plan["resources.jobs.j2"] = &deployplan.PlanEntry{
		// A field of JobRemote itself: a bad value inside the embedded settings is
		// tolerated by the SDK's unmarshaler.
		RemoteState: map[string]any{"name": "j2", "created_time": "abc"},
	}

	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	b := &DeploymentBundle{Adapters: adapters, Plan: plan}

	_, _, errs := restoreSavedPlanStates(root, plan, b.getAdapterForKey)
	_, remoteErrs := b.planRemoteStates(plan)
	errs = append(errs, remoteErrs...)
	require.Len(t, errs, 2)
	assert.Contains(t, errs[0].Error(), "loading plan entry resources.jobs.j")
	assert.Contains(t, errs[1].Error(), "loading remote state for resources.jobs.j2")
}

// TestRestoredTarget checks what a reference can reach once the state is restored: a build output is left for
// apply, and a resource the restore has no state for is reported as not in the config.
func TestRestoredTarget(t *testing.T) {
	b := &DeploymentBundle{}
	b.StateCache.Store("resources.secrets.s", &structvar.StructVar{})

	assert.NoError(t, b.restoredTarget("resources.secrets.s"))
	assert.ErrorIs(t, b.restoredTarget("artifacts.test_artifact.build"), errDelayed)
	assert.EqualError(t, b.restoredTarget("resources.secrets.gone"), "resources.secrets.gone is not in the config; run 'bundle plan' again")
}
