package resourcemutator

import (
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// State fields that no configuration field feeds.
var numberTextStateOnly = map[string]map[string]bool{
	// PrepareState always sets it to "".
	"secret_scopes": {"initial_manage_principal": true},
}

// The classification matches configuration paths against lifecycle rules, which name
// state fields. A rule field that is not a configuration field needs an alias.
func TestNumberTextRuleFieldsExistInConfig(t *testing.T) {
	configTypes := map[string]reflect.Type{}
	rt := reflect.TypeFor[config.Resources]()
	for f := range rt.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Type.Kind() == reflect.Map {
			configTypes[name] = f.Type.Elem()
		}
	}

	for resourceType := range dresources.SupportedResources {
		typ, ok := configTypes[resourceType]
		if !ok {
			continue
		}
		aliased := map[string]bool{}
		for _, state := range numberTextAliases[resourceType] {
			aliased[state] = true
		}
		for _, cfg := range []*dresources.ResourceLifecycleConfig{dresources.GetResourceConfig(resourceType), dresources.GetGeneratedResourceConfig(resourceType)} {
			var rules []dresources.FieldRule
			rules = append(rules, cfg.ProvidedIDRules()...)
			rules = append(rules, cfg.RecreateOnChanges...)
			rules = append(rules, cfg.UpdatableIDFields...)
			for _, r := range rules {
				if r.Field == nil {
					continue
				}
				first, _, _ := strings.Cut(strings.SplitN(r.Field.String(), ".", 2)[0], "[")
				if aliased[first] || numberTextStateOnly[resourceType][first] {
					continue
				}
				assert.NoError(t, structaccess.ValidatePattern(typ, r.Field), "%s: %s", resourceType, r.Field)
			}
		}
	}
}

func numberTextTelemetry(t *testing.T, yaml, target string) bundle.Telemetry {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(yaml))
	require.NoError(t, diags.Error())
	b := &bundle.Bundle{Config: *root}
	if target != "" {
		require.NoError(t, bundle.ApplySeq(t.Context(), b, mutator.EnvironmentsToTargets(), mutator.SelectTarget(target)).Error())
	}
	// In Initialize, SetVariables gives each variable its value before this mutator runs.
	require.NoError(t, bundle.ApplySeq(t.Context(), b, mutator.SetVariables(), RecordNumberTextTelemetry()).Error())
	return b.Telemetry
}

func TestRecordNumberTextTelemetryGroups(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		want bundle.Telemetry
	}{
		{
			name: "bundle name",
			yaml: "bundle:\n  name: 2024.10\n",
			want: bundle.Telemetry{YAMLNumberInDeploymentPath: true, YAMLNumberTrailingZero: true},
		},
		{
			name: "resource ID with leading zero",
			yaml: "resources:\n  secret_scopes:\n    s:\n      name: 007\n",
			want: bundle.Telemetry{YAMLNumberInResourceID: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "recreate field",
			yaml: "resources:\n  volumes:\n    v:\n      catalog_name: main\n      schema_name: s\n      name: v\n      storage_location: 1e3\n",
			want: bundle.Telemetry{YAMLNumberInRecreateField: true, YAMLNumberOtherSpelling: true},
		},
		{
			name: "rename field",
			yaml: "resources:\n  schemas:\n    s:\n      catalog_name: main\n      name: 2024.10\n",
			want: bundle.Telemetry{YAMLNumberInRenameField: true, YAMLNumberTrailingZero: true},
		},
		{
			name: "external ID through a variable",
			yaml: "variables:\n  policy:\n    default: 0012345678901234\nresources:\n  jobs:\n    j:\n      tasks:\n        - task_key: t\n          new_cluster:\n            policy_id: ${var.policy}\n",
			want: bundle.Telemetry{YAMLNumberInExternalID: true, YAMLNumberViaReference: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "job_run trigger",
			yaml: "resources:\n  job_runs:\n    r:\n      job_id: 1\n      lifecycle:\n        triggers:\n          - on_value_change: 2.50\n",
			want: bundle.Telemetry{YAMLNumberInJobRunTrigger: true, YAMLNumberTrailingZero: true},
		},
		{
			name: "other string",
			yaml: "resources:\n  jobs:\n    j:\n      tags:\n        v: 1.0\n",
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberTrailingZero: true},
		},
		{
			// An int field takes the number as a number, and a number formatted as written is not counted.
			name: "not counted",
			yaml: "resources:\n  jobs:\n    j:\n      max_concurrent_runs: 010\n      tags:\n        v: \"1.0\"\n        w: 7\n",
			want: bundle.Telemetry{},
		},
		{
			// The walk reuses path storage; a sibling visited later must not change the saved path.
			name: "sibling of an external ID",
			yaml: "resources:\n  jobs:\n    j:\n      tasks:\n        - task_key: t\n          new_cluster:\n            policy_id: 007\n            num_workers: 1\n            spark_version: x\n",
			want: bundle.Telemetry{YAMLNumberInExternalID: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "map key with a dot",
			yaml: "resources:\n  jobs:\n    j:\n      tasks:\n        - task_key: t\n          new_cluster:\n            spark_conf:\n              spark.sql.shuffle.partitions: 0200\n",
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberLeadingZero: true},
		},
		{
			// A tag the user names build_id is ordinary text, not a reference by ID.
			name: "tag named like an ID",
			yaml: "resources:\n  jobs:\n    j:\n      tags:\n        build_id: 007\n",
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "workspace profile",
			yaml: "workspace:\n  profile: 007\n",
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "variable element",
			yaml: "variables:\n  versions:\n    type: complex\n    default: [3.10]\nresources:\n  jobs:\n    j:\n      description: v${var.versions[0]}\n",
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberViaReference: true, YAMLNumberTrailingZero: true},
		},
		{
			// 0.00001 is formatted as written in a field, but interpolated as 1e-05.
			name: "small float interpolated",
			yaml: "variables:\n  rate:\n    default: 0.00001\nresources:\n  jobs:\n    j:\n      description: rate=${var.rate}\n",
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberViaReference: true, YAMLNumberOtherSpelling: true},
		},
		{
			name: "anchor",
			yaml: "resources:\n  jobs:\n    j:\n      name: &v 3.10\n    k:\n      name: *v\n",
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberTrailingZero: true},
		},
		{
			name: "unused variable",
			yaml: "variables:\n  v:\n    default: 3.10\n",
			want: bundle.Telemetry{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, numberTextTelemetry(t, tc.yaml, ""))
		})
	}
}

func TestRecordNumberTextTelemetryOverrides(t *testing.T) {
	// A target that replaces the number does not count it.
	yaml := `
resources:
  secret_scopes:
    s:
      name: 007
targets:
  dev: {}
  prod:
    resources:
      secret_scopes:
        s:
          name: production
`
	assert.Equal(t, bundle.Telemetry{YAMLNumberInResourceID: true, YAMLNumberLeadingZero: true}, numberTextTelemetry(t, yaml, "dev"))
	assert.Equal(t, bundle.Telemetry{}, numberTextTelemetry(t, yaml, "prod"))

	// A variable set with --var is a string and replaces its numeric default.
	root, diags := config.LoadFromBytes("databricks.yml", []byte("variables:\n  policy:\n    default: 007\nresources:\n  jobs:\n    j:\n      description: ${var.policy}\n"))
	require.NoError(t, diags.Error())
	b := &bundle.Bundle{Config: *root}
	require.NoError(t, b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		return dyn.SetByPath(v, dyn.MustPathFromString("variables.policy.value"), dyn.V("abc"))
	}))
	require.NoError(t, bundle.Apply(t.Context(), b, RecordNumberTextTelemetry()).Error())
	assert.Equal(t, bundle.Telemetry{}, b.Telemetry)

	// The legacy environments key is a target too.
	assert.Equal(t, bundle.Telemetry{YAMLNumberInResourceID: true, YAMLNumberLeadingZero: true},
		numberTextTelemetry(t, "resources:\n  secret_scopes:\n    s:\n      name: x\nenvironments:\n  dev:\n    resources:\n      secret_scopes:\n        s:\n          name: 007\n", "dev"))
}

func TestRecordNumberTextTelemetryTargets(t *testing.T) {
	yaml := `
resources:
  jobs:
    j:
      name: job
targets:
  dev:
    resources:
      jobs:
        j:
          name: 007
  prod: {}
`
	assert.Equal(t, bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberLeadingZero: true}, numberTextTelemetry(t, yaml, "dev"))
	assert.Equal(t, bundle.Telemetry{}, numberTextTelemetry(t, yaml, "prod"))
}

// Scenarios where the merged configuration differs from what a file wrote.
func TestRecordNumberTextTelemetryMerged(t *testing.T) {
	for _, tc := range []struct {
		name   string
		yaml   string
		target string
		want   bundle.Telemetry
	}{
		{
			// The target's task is appended after the root's, so its index in the file is not its index after merging.
			name:   "task added by a target",
			yaml:   "resources:\n  jobs:\n    j:\n      tasks:\n        - task_key: main\n          notebook_task:\n            notebook_path: /x\ntargets:\n  dev:\n    resources:\n      jobs:\n        j:\n          tasks:\n            - task_key: other\n              new_cluster:\n                spark_version: x\n                policy_id: 007\n",
			target: "dev",
			want:   bundle.Telemetry{YAMLNumberInExternalID: true, YAMLNumberLeadingZero: true},
		},
		{
			// Tasks merge by task_key: the target's policy_id replaces the root's.
			name:   "task field replaced by a target",
			yaml:   "resources:\n  jobs:\n    j:\n      tasks:\n        - task_key: main\n          new_cluster:\n            spark_version: x\n            policy_id: 007\ntargets:\n  dev:\n    resources:\n      jobs:\n        j:\n          tasks:\n            - task_key: main\n              new_cluster:\n                policy_id: abc\n",
			target: "dev",
			want:   bundle.Telemetry{},
		},
		{
			name:   "variable default replaced by a target",
			yaml:   "variables:\n  v:\n    default: 007\nresources:\n  jobs:\n    j:\n      description: ${var.v}\ntargets:\n  prod:\n    variables:\n      v: 42\n",
			target: "prod",
			want:   bundle.Telemetry{},
		},
		{
			name: "number in a variable description",
			yaml: "variables:\n  v:\n    description: 1.0\n    default: x\nresources:\n  jobs:\n    j:\n      description: ${var.v}\n",
			want: bundle.Telemetry{},
		},
		{
			name:   "path reference replaced by a target",
			yaml:   "variables:\n  v:\n    default: 007\nworkspace:\n  root_path: /Shared/${var.v}\ntargets:\n  prod:\n    workspace:\n      root_path: /Shared/fixed\n",
			target: "prod",
			want:   bundle.Telemetry{},
		},
		{
			// Sent as written in a string field; only interpolation formats it as 1e-05.
			name: "small float in a field",
			yaml: "resources:\n  jobs:\n    j:\n      description: 0.00001\n",
			want: bundle.Telemetry{},
		},
		{
			name:   "number replaced by a quoted string",
			yaml:   "resources:\n  secret_scopes:\n    s:\n      name: 007\ntargets:\n  prod:\n    resources:\n      secret_scopes:\n        s:\n          name: \"7\"\n",
			target: "prod",
			want:   bundle.Telemetry{},
		},
		{
			name: "other element of a variable",
			yaml: "variables:\n  versions:\n    type: complex\n    default: [007, stable]\nresources:\n  jobs:\n    j:\n      description: v-${var.versions[1]}\n",
			want: bundle.Telemetry{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, numberTextTelemetry(t, tc.yaml, tc.target))
		})
	}
}

// References of every form, and the numbers that are sent as written.
func TestRecordNumberTextTelemetryReferences(t *testing.T) {
	job := func(fields string) string { return "resources:\n  jobs:\n    j:\n" + fields }
	trigger := func(value string) string {
		return "resources:\n  job_runs:\n    r:\n      job_id: 1\n      lifecycle:\n        triggers:\n          - on_value_change: " + value + "\n"
	}
	for _, tc := range []struct {
		name string
		yaml string
		want bundle.Telemetry
	}{
		{
			name: "bundle name interpolated",
			yaml: "bundle:\n  name: 2024.10\n" + job("      description: x-${bundle.name}\n"),
			want: bundle.Telemetry{YAMLNumberInDeploymentPath: true, YAMLNumberInOtherString: true, YAMLNumberViaReference: true, YAMLNumberTrailingZero: true},
		},
		{
			name: "long-form value reference",
			yaml: "variables:\n  v:\n    default: 007\n" + job("      description: ${variables.v.value}\n"),
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberViaReference: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "long-form default reference",
			yaml: "variables:\n  v:\n    default: 007\n" + job("      description: ${variables.v.default}\n"),
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberViaReference: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "workspace path",
			yaml: "variables:\n  v:\n    default: 2.10\nworkspace:\n  root_path: /Shared/v${var.v}\n",
			want: bundle.Telemetry{YAMLNumberInDeploymentPath: true, YAMLNumberViaReference: true, YAMLNumberTrailingZero: true},
		},
		{
			name: "name prefix",
			yaml: "variables:\n  v:\n    default: 007\npresets:\n  name_prefix: ${var.v}_\n",
			want: bundle.Telemetry{YAMLNumberInResourceID: true, YAMLNumberViaReference: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "reference in a numeric field",
			yaml: "variables:\n  n:\n    default: 010\n" + job("      max_concurrent_runs: ${var.n}\n"),
			want: bundle.Telemetry{},
		},
		{
			name: "resource reference",
			yaml: "resources:\n  secret_scopes:\n    s:\n      name: 007\n  jobs:\n    j:\n      description: ${resources.secret_scopes.s.name}\n",
			want: bundle.Telemetry{YAMLNumberInResourceID: true, YAMLNumberInOtherString: true, YAMLNumberViaReference: true, YAMLNumberLeadingZero: true},
		},
		{
			// The numbers of a map variable land in the fields below the reference; num_workers is a number field.
			name: "whole map variable",
			yaml: "variables:\n  cluster:\n    type: complex\n    default:\n      spark_version: x\n      num_workers: 010\n      policy_id: 007\n" +
				job("      tasks:\n        - task_key: t\n          new_cluster: ${var.cluster}\n"),
			want: bundle.Telemetry{YAMLNumberInExternalID: true, YAMLNumberViaReference: true, YAMLNumberLeadingZero: true},
		},
		{
			name: "trigger reference",
			yaml: "variables:\n  ver:\n    default: 3.10\n" + trigger("${var.ver}"),
			want: bundle.Telemetry{YAMLNumberInJobRunTrigger: true, YAMLNumberViaReference: true, YAMLNumberTrailingZero: true},
		},
		{
			name: "trigger interpolating a tiny float",
			yaml: "variables:\n  rate:\n    default: 0.00001\n" + trigger("r${var.rate}"),
			want: bundle.Telemetry{YAMLNumberInJobRunTrigger: true, YAMLNumberViaReference: true, YAMLNumberOtherSpelling: true},
		},
		{
			// A map trigger value is stored as JSON, which writes 0.0000001 as 1e-07.
			name: "tiny float in a map trigger",
			yaml: trigger("{rate: 0.0000001}"),
			want: bundle.Telemetry{YAMLNumberInJobRunTrigger: true, YAMLNumberOtherSpelling: true},
		},
		// JSON writes 1e+21 as written, though a string field would write all 22 digits.
		{name: "large float in a map trigger", yaml: trigger("{big: 1e+21}"), want: bundle.Telemetry{}},
		{
			name: "interpolation in an any field",
			yaml: "variables:\n  v:\n    default: 3.10\nresources:\n  cluster_policies:\n    p:\n      name: p\n      definition:\n        spark_version:\n          type: fixed\n          value: v${var.v}\n",
			want: bundle.Telemetry{YAMLNumberInOtherString: true, YAMLNumberViaReference: true, YAMLNumberTrailingZero: true},
		},
		// A number in an any field stays a number, written or through a whole reference.
		{
			name: "whole reference in an any field",
			yaml: "variables:\n  n:\n    default: 010\nresources:\n  cluster_policies:\n    p:\n      name: p\n      definition:\n        num_workers:\n          type: fixed\n          value: ${var.n}\n",
			want: bundle.Telemetry{},
		},
		{
			// Resolves to the number the field is deployed with, not its text.
			name: "reference to a numeric resource field",
			yaml: "resources:\n  jobs:\n    k:\n      max_concurrent_runs: 010\n    j:\n      description: x${resources.jobs.k.max_concurrent_runs}\n",
			want: bundle.Telemetry{},
		},
		{
			// Each value of a whole map variable is formatted as a string field, which writes 0.00001 as written.
			name: "whole tags variable with a tiny float",
			yaml: "variables:\n  tags:\n    type: complex\n    default:\n      rate: 0.00001\n" + job("      tags: ${var.tags}\n"),
			want: bundle.Telemetry{},
		},
		// Sent as written: a tiny float as a trigger value or as a whole reference.
		{name: "tiny float trigger", yaml: trigger("0.00001"), want: bundle.Telemetry{}},
		{name: "tiny float whole trigger reference", yaml: "variables:\n  rate:\n    default: 0.00001\n" + trigger("${var.rate}"), want: bundle.Telemetry{}},
		{name: "tiny float whole field reference", yaml: "variables:\n  rate:\n    default: 0.00001\n" + job("      description: ${var.rate}\n"), want: bundle.Telemetry{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, numberTextTelemetry(t, tc.yaml, ""))
		})
	}
}

// Telemetry must not fail the command, even where the merge of keyed lists does.
func TestRecordNumberTextTelemetryMergeError(t *testing.T) {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
variables:
  task:
    type: complex
    default: {task_key: t}
resources:
  jobs:
    j:
      tags:
        v: 1.0
      tasks:
        - ${var.task}
`))
	require.NoError(t, diags.Error())
	b := &bundle.Bundle{Config: *root}
	_, err := MergeKeyedLists(b.Config.Value())
	require.Error(t, err, "the scenario needs a configuration the keyed merge rejects")
	require.NoError(t, bundle.ApplySeq(t.Context(), b, mutator.SetVariables(), RecordNumberTextTelemetry()).Error())
	assert.Equal(t, bundle.Telemetry{}, b.Telemetry)
}
