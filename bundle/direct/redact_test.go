package direct

import (
	"bytes"
	"encoding/json"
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

func secretRoot(t *testing.T, value string, withCatalog bool, variables map[string]*variable.Variable) *config.Root {
	t.Helper()
	root := &config.Root{
		Variables: variables,
		Resources: config.Resources{
			Secrets: map[string]*resources.Secret{
				"s": {Secret: catalog.Secret{Name: "s", Value: value}},
			},
		},
	}
	if withCatalog {
		root.Resources.Catalogs = map[string]*resources.Catalog{
			"c": {CreateCatalog: catalog.CreateCatalog{Name: "c"}},
		}
	}
	return syncedRoot(t, root)
}

// Secrets currently override value changes before state-only classification. Construct one to
// protect the persistence path if a sensitive field is classified as state-only. A state-only update
// sends nothing, so a saved plan keeps the redacted value and needs none in the config.
func TestStateOnlySensitiveValueIsRedactedAndNotRestored(t *testing.T) {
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
	states, errs := restoreSavedPlanStates(secretRoot(t, "", false, nil), &saved, func(string) (*dresources.Adapter, error) {
		return adapter, nil
	})
	require.Empty(t, errs)
	restored := states[key].Value.(*catalog.Secret)
	require.Equal(t, deployplan.RedactedValue, restored.Value)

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
	msgRefRefused   = "resource resources.secrets.s: sensitive field value references ${resources.catalogs.c.name}, which deploy --plan cannot resolve; run 'bundle deploy' without --plan"
	msgRefMissing   = "resources.catalogs.c is not in the config; run 'bundle plan' again"
)

// TestRestoreSensitiveFields checks the value a saved plan's sensitive field is restored to: what a
// plain deploy sends from the same config. A reference the config still holds is refused, and an
// escaped reference is sent as the literal it escapes.
func TestRestoreSensitiveFields(t *testing.T) {
	adapter := secretAdapter(t)

	tests := []struct {
		name        string
		resourceKey string
		planned     string
		configValue string
		wantValue   string
		plannedRefs map[string]string
		withCatalog bool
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
			name:        "a reference in the config is refused",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			configValue: "${resources.catalogs.c.name}",
			withCatalog: true,
			wantErr:     msgRefRefused,
		},
		{
			name:        "a reference to a resource the config no longer has reports the missing resource",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			configValue: "${resources.catalogs.c.name}",
			wantErr:     msgRefMissing,
		},
		{
			name:        "a reference the plan had is dropped when the config has a literal",
			resourceKey: "resources.secrets.s",
			planned:     deployplan.RedactedValue,
			plannedRefs: map[string]string{"value": "${resources.catalogs.c.name}"},
			configValue: secretLiteral,
			wantValue:   secretLiteral,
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
			root := secretRoot(t, tc.configValue, tc.withCatalog, nil)
			planned := &structvar.StructVar{Value: &catalog.Secret{Name: "s", Value: tc.planned}, Refs: tc.plannedRefs}
			err := restoreSensitiveFields(adapter, tc.resourceKey, planned, root)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			secret := planned.Value.(*catalog.Secret)
			assert.Equal(t, tc.wantValue, secret.Value)
			assert.Empty(t, secret.EffectiveValue)
			assert.Empty(t, planned.Refs)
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
			root: secretRoot(t, "", false, variables),
			plan: jobsPlan,
		},
		{
			name: "sensitive value set in the config passes",
			root: secretRoot(t, secretLiteral, false, variables),
			plan: secretPlan,
		},
		{
			name: "zero in the plan and set in the config passes",
			root: secretRoot(t, secretLiteral, false, variables),
			plan: zeroPlan,
		},
		{
			name:    "empty config value is reported",
			root:    secretRoot(t, "", false, variables),
			plan:    secretPlan,
			wantErr: msgValueMissing,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			errs := CheckSensitivePlanValues(tc.root, tc.plan)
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

	errs := CheckSensitivePlanValues(root, plan)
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

	errs := CheckSensitivePlanValues(root, plan)
	require.Len(t, errs, 1)
	assert.EqualError(t, errs[0], "resource resources.secrets.s: sensitive field value references ${artifacts.test_artifact.build}, which deploy --plan cannot resolve; run 'bundle deploy' without --plan")
}

// TestCheckSensitivePlanValuesSkipsUnchangedEntries checks that an unchanged (skip) plan entry is not
// checked: it has no new_state, so nothing in it is restored or read, and a reference one of its
// fields holds is never refused.
func TestCheckSensitivePlanValuesSkipsUnchangedEntries(t *testing.T) {
	root := syncedRoot(t, &config.Root{Resources: config.Resources{
		Secrets: map[string]*resources.Secret{
			"c": {Secret: catalog.Secret{Name: "c", Value: "literal"}},
			"u": {Secret: catalog.Secret{Name: "u", Value: "literal", Comment: "${resources.secrets.c.value}"}},
		},
	}})
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.secrets.c"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.secrets.u"] = &deployplan.PlanEntry{Action: deployplan.Skip}

	assert.Empty(t, CheckSensitivePlanValues(root, plan))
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

	_, errs := restoreSavedPlanStates(root, plan, b.getAdapterForKey)
	_, remoteErrs := b.planRemoteStates(plan)
	errs = append(errs, remoteErrs...)
	require.Len(t, errs, 2)
	assert.Contains(t, errs[0].Error(), "loading plan entry resources.jobs.j")
	assert.Contains(t, errs[1].Error(), "loading remote state for resources.jobs.j2")
}

func TestRefsForDisplayShowsOnlyReferencesOfSensitiveFields(t *testing.T) {
	refs := map[string]string{
		"value": "pw-${resources.jobs.a.name}-${resources.jobs.b.id}",
		"owner": "owner-${resources.jobs.a.id}",
	}
	assert.Equal(t, map[string]string{
		"value": "${resources.jobs.a.name}, ${resources.jobs.b.id}",
		"owner": "owner-${resources.jobs.a.id}",
	}, refsForDisplay(secretAdapter(t), refs))
	assert.Equal(t, "pw-${resources.jobs.a.name}-${resources.jobs.b.id}", refs["value"])
}

func TestRedactPlanEntryDropsCredentialTemplates(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	ref := "${resources.experiments.e.tags[0].value}"

	secret := &deployplan.PlanEntry{RemoteValueRefs: []deployplan.RemoteValueRef{
		{Field: "value", Ref: ref, Template: "pw-" + ref},
		{Field: "comment", Ref: ref, Template: "c-" + ref},
	}}
	require.NoError(t, redactPlanEntry(adapters["secrets"], secret))
	assert.Equal(t, []deployplan.RemoteValueRef{
		{Field: "value", Ref: ref},
		{Field: "comment", Ref: ref, Template: "c-" + ref},
	}, secret.RemoteValueRefs)

	job := &deployplan.PlanEntry{RemoteValueRefs: []deployplan.RemoteValueRef{
		{Field: "job_clusters[0].new_cluster.docker_image.basic_auth.password", Ref: ref, Template: "pw-" + ref},
		{Field: "name", Ref: ref, Template: "job-" + ref},
	}}
	require.NoError(t, redactPlanEntry(adapters["jobs"], job))
	assert.Equal(t, []deployplan.RemoteValueRef{
		{Field: "job_clusters[0].new_cluster.docker_image.basic_auth.password", Ref: ref},
		{Field: "name", Ref: ref, Template: "job-" + ref},
	}, job.RemoteValueRefs)
}
