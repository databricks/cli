package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tag a remote value comes from: configured "configured", held remotely as "remote".
const matrixTag = "${resources.experiments.e.tags[0].value}"

// matrixBundle plans an experiment whose tag is held remotely with another value, a job and grants whose
// fields of every shape reference that tag, and a job that does not take a remote value.
func matrixBundle(t *testing.T) *DeploymentBundle {
	t.Helper()
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	b := &DeploymentBundle{Adapters: adapters, Plan: deployplan.NewPlanDirect()}

	add := func(key string, action deployplan.ActionType, config any, refs map[string]string) {
		b.Plan.Plan[key] = &deployplan.PlanEntry{Action: action, NewState: &structvar.StructVarJSON{}}
		b.StateCache.Store(key, structvar.NewStructVar(config, refs))
	}

	add(experimentKey, deployplan.Skip, &ml.CreateExperiment{Tags: []ml.ExperimentTag{{Key: "owner", Value: "configured"}}}, nil)
	b.RemoteStateCache.Store(experimentKey, &ml.Experiment{Tags: []ml.ExperimentTag{
		{Key: "owner", Value: "remote"},
		{Key: "mlflow.experiment.sourceName", Value: "unconfigured"},
	}})

	add("resources.jobs.plain", deployplan.Update, &jobs.JobSettings{Name: "plain"}, nil)
	// Its ID is known only once it is created, so a reference to it stays in the template.
	add("resources.jobs.created", deployplan.Create, &jobs.JobSettings{Name: "created"}, nil)
	add("resources.jobs.j", deployplan.Update, &jobs.JobSettings{
		Name:               matrixTag,
		Description:        "lit-$" + matrixTag + "-${resources.jobs.plain.name}",
		GitSource:          &jobs.GitSource{GitUrl: "u", GitProvider: jobs.GitProviderGitHub, GitBranch: matrixTag},
		EmailNotifications: &jobs.JobEmailNotifications{OnFailure: []string{matrixTag}},
		Tags:               map[string]string{"env": matrixTag},
		Tasks:              []jobs.Task{{TaskKey: "t", Description: matrixTag}},
	}, map[string]string{
		"name":                              matrixTag,
		"description":                       "lit-$" + matrixTag + "-${resources.jobs.plain.name}",
		"git_source.git_branch":             matrixTag,
		"email_notifications.on_failure[0]": matrixTag,
		"tags.env":                          matrixTag,
		"tasks[0].description":              matrixTag,
	})
	add("resources.schemas.s.grants", deployplan.Update, &dresources.GrantsState{
		SecurableType: "schema",
		FullName:      "c.s",
		EmbeddedSlice: []catalog.PrivilegeAssignment{{Principal: matrixTag}},
	}, map[string]string{"[0].principal": matrixTag})

	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	for _, key := range []string{"resources.jobs.plain", "resources.jobs.j", "resources.schemas.s.grants"} {
		require.True(t, b.resolveReferences(ctx, key, b.Plan.Plan[key], key, true), "%s: %v", key, logdiag.FlushCollected(ctx))
	}
	return b
}

// planRecreate resolves the dependent's references, diffs its deployed state against the result, marks every
// change as a recreate and reports whether the recreate asks for approval.
func planRecreate(t *testing.T, b *DeploymentBundle, key string, config any, refs map[string]string, deployed any) bool {
	t.Helper()
	entry := &deployplan.PlanEntry{Action: deployplan.Recreate, NewState: &structvar.StructVarJSON{}}
	b.Plan.Plan[key] = entry
	b.StateCache.Store(key, structvar.NewStructVar(config, refs))

	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	require.True(t, b.resolveReferences(ctx, key, entry, key, true), "%v", logdiag.FlushCollected(ctx))
	sv, _ := b.StateCache.Load(key)

	adapter, err := b.getAdapterForKey(key)
	require.NoError(t, err)
	diff, err := structdiff.GetStructDiff(deployed, sv.Value, adapter.KeyedSlices())
	require.NoError(t, err)
	require.NotEmpty(t, diff, "the dependent must change")
	entry.Changes = deployplan.Changes{}
	for _, ch := range diff {
		entry.Changes[ch.Path.String()] = &deployplan.ChangeDesc{Action: deployplan.Recreate, Old: ch.Old, New: ch.New}
	}

	for _, r := range b.Plan.RemoteValueRecreates() {
		if r.ResourceKey == key {
			return true
		}
	}
	return false
}

// The lookup side: a dependent named after a field, reached by every reference shape, that took a remote value.
func TestRemoteValueRecreateMatrix_ReferenceShapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		ref  string
		// pure names the dependent after the field alone ("${...}"), not "m-${...}".
		pure   bool
		prompt bool
	}{
		{"remote field", matrixTag, false, true},
		{"field the config does not hold", "${resources.experiments.e.tags[1].value}", false, true},
		{"struct field", "${resources.jobs.j.name}", false, true},
		{"[0] on a struct", "${resources.jobs.j.git_source[0].branch}", false, true},
		{"struct field, DABs spelling", "${resources.jobs.j.git_source.git_branch}", false, true},
		{"[0] on an embedded list", "${resources.schemas.s.grants[0].principal}", false, true},
		{"list index", "${resources.jobs.j.email_notifications.on_failure[0]}", false, true},
		{"map key", "${resources.jobs.j.tags.env}", false, true},
		{"keyed list by index", "${resources.jobs.j.tasks[0].description}", false, true},
		{"keyed list, Terraform spelling", "${resources.jobs.j.task[0].description}", false, true},
		// A pure reference: ResolveRef would read the literal "${...}" text a partial one substitutes as another
		// reference, which predates remote values.
		{"escaped reference beside a configured one", "${resources.jobs.j.description}", true, false},
		{"no remote value", "${resources.jobs.plain.name}", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := matrixBundle(t)
			name := "m-" + tc.ref
			if tc.pure {
				name = tc.ref
			}
			got := planRecreate(t, b, "resources.jobs.d", &jobs.JobSettings{Name: name}, map[string]string{"name": name}, &jobs.JobSettings{Name: "m-deployed"})
			assert.Equal(t, tc.prompt, got)
		})
	}
}

// The record side: the remote tag feeds a dependent's field of every shape, which the plan's changes name.
func TestRemoteValueRecreateMatrix_FieldShapes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		key      string
		config   any
		refs     map[string]string
		deployed any
		prompt   bool
	}{
		{
			name:     "struct field",
			key:      "resources.jobs.d",
			config:   &jobs.JobSettings{Name: matrixTag},
			refs:     map[string]string{"name": matrixTag},
			deployed: &jobs.JobSettings{Name: "configured"},
			prompt:   true,
		},
		{
			name:     "nested struct field",
			key:      "resources.jobs.d",
			config:   &jobs.JobSettings{GitSource: &jobs.GitSource{GitUrl: "u", GitProvider: jobs.GitProviderGitHub, GitBranch: matrixTag}},
			refs:     map[string]string{"git_source.git_branch": matrixTag},
			deployed: &jobs.JobSettings{GitSource: &jobs.GitSource{GitUrl: "u", GitProvider: jobs.GitProviderGitHub, GitBranch: "configured"}},
			prompt:   true,
		},
		{
			name:     "embedded list element",
			key:      "resources.schemas.d.grants",
			config:   &dresources.GrantsState{SecurableType: "schema", FullName: "c.d", EmbeddedSlice: []catalog.PrivilegeAssignment{{Principal: matrixTag}}},
			refs:     map[string]string{"[0].principal": matrixTag},
			deployed: &dresources.GrantsState{SecurableType: "schema", FullName: "c.d", EmbeddedSlice: []catalog.PrivilegeAssignment{{Principal: "configured"}}},
			prompt:   true,
		},
		{
			name:     "list index",
			key:      "resources.jobs.d",
			config:   &jobs.JobSettings{EmailNotifications: &jobs.JobEmailNotifications{OnFailure: []string{matrixTag}}},
			refs:     map[string]string{"email_notifications.on_failure[0]": matrixTag},
			deployed: &jobs.JobSettings{EmailNotifications: &jobs.JobEmailNotifications{OnFailure: []string{"configured"}}},
			prompt:   true,
		},
		{
			name:     "map key",
			key:      "resources.jobs.d",
			config:   &jobs.JobSettings{Tags: map[string]string{"env": matrixTag}},
			refs:     map[string]string{"tags.env": matrixTag},
			deployed: &jobs.JobSettings{Tags: map[string]string{"env": "configured"}},
			prompt:   true,
		},
		{
			name:     "map key in brackets",
			key:      "resources.jobs.d",
			config:   &jobs.JobSettings{Tags: map[string]string{"a.b": matrixTag}},
			refs:     map[string]string{"tags['a.b']": matrixTag},
			deployed: &jobs.JobSettings{Tags: map[string]string{"a.b": "configured"}},
			prompt:   true,
		},
		{
			name:     "keyed list element",
			key:      "resources.jobs.d",
			config:   &jobs.JobSettings{Tasks: []jobs.Task{{TaskKey: "t", Description: matrixTag}}},
			refs:     map[string]string{"tasks[0].description": matrixTag},
			deployed: &jobs.JobSettings{Tasks: []jobs.Task{{TaskKey: "t", Description: "configured"}}},
			prompt:   true,
		},
		{
			// The escaped tag must not mark the name as taking the remote value when another field references
			// the tag: the delayed reference leaves a wildcard the deployed name fits.
			name: "escaped reference beside a delayed one",
			key:  "resources.jobs.d",
			config: &jobs.JobSettings{
				Name:        "lit-$" + matrixTag + "-${resources.jobs.created.id}",
				Description: matrixTag,
			},
			refs: map[string]string{
				"name":        "lit-$" + matrixTag + "-${resources.jobs.created.id}",
				"description": matrixTag,
			},
			deployed: &jobs.JobSettings{Name: "lit-" + matrixTag + "-1", Description: "remote"},
			prompt:   false,
		},
		{
			name:     "escaped reference beside a configured one",
			key:      "resources.jobs.d",
			config:   &jobs.JobSettings{Name: "lit-$" + matrixTag + "-${resources.jobs.plain.name}"},
			refs:     map[string]string{"name": "lit-$" + matrixTag + "-${resources.jobs.plain.name}"},
			deployed: &jobs.JobSettings{Name: "renamed"},
			prompt:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := matrixBundle(t)
			assert.Equal(t, tc.prompt, planRecreate(t, b, tc.key, tc.config, tc.refs, tc.deployed))
		})
	}
}
