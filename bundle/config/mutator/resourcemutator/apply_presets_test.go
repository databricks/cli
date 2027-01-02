package resourcemutator

import (
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyPresetsSkipsNilQualityMonitors(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Presets: config.Presets{
				TriggerPauseStatus: config.Paused,
			},
			Resources: config.Resources{
				QualityMonitors: map[string]*resources.QualityMonitor{
					// Python-generated configs can contain null resource entries that
					// bypass AllResourcesHaveValues, so ApplyPresets must skip them.
					"nil_monitor": nil,
					"monitor": {
						TableName: "monitor",
						CreateMonitor: catalog.CreateMonitor{
							OutputSchemaName: "catalog.schema",
							Schedule:         &catalog.MonitorCronSchedule{},
						},
					},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())
	assert.Nil(t, b.Config.Resources.QualityMonitors["monitor"].Schedule)
}

func TestApplyPresetsZeroOpsAgentsUnpaused(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Presets: config.Presets{TriggerPauseStatus: config.Unpaused},
		Resources: config.Resources{
			ZeroOpsAgents: map[string]*resources.ZeroOpsAgent{
				"nil_agent": nil,
				"agent":     {DisplayName: "agent"},
			},
		},
	}}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())
	assert.Equal(t, zeroops.ZeroOpsAgentPauseStatusUnpaused, b.Config.Resources.ZeroOpsAgents["agent"].PauseStatus)
}

func TestApplyPresetsNamePrefixReferenceToName(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Presets: config.Presets{
				NamePrefix: "pre-",
			},
			Experimental: &config.Experimental{
				SkipNamePrefixForSchema: new(true),
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"base":      {JobSettings: jobs.JobSettings{Name: "base"}},
					"to_name":   {JobSettings: jobs.JobSettings{Name: "${resources.jobs.base.name}"}},
					"to_id":     {JobSettings: jobs.JobSettings{Name: "${resources.jobs.base.id}"}},
					"to_schema": {JobSettings: jobs.JobSettings{Name: "${resources.schemas.s.name}"}},
					"not_pure":  {JobSettings: jobs.JobSettings{Name: "${resources.jobs.base.name} copy"}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"to_job": {CreatePipeline: pipelines.CreatePipeline{Name: "${resources.jobs.base.name}"}},
				},
				Experiments: map[string]*resources.MlflowExperiment{
					"to_experiment": {CreateExperiment: ml.CreateExperiment{Name: "${resources.experiments.e.name}"}},
				},
				RegisteredModels: map[string]*resources.RegisteredModel{
					"to_model": {CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{Name: "${resources.registered_models.m.name}"}},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())

	r := b.Config.Resources
	assert.Equal(t, "pre-base", r.Jobs["base"].Name)
	assert.Equal(t, "${resources.jobs.base.name}", r.Jobs["to_name"].Name)
	assert.Equal(t, "pre-${resources.jobs.base.id}", r.Jobs["to_id"].Name)
	// Schemas are not prefixed with skip_name_prefix_for_schema, so the reference is.
	assert.Equal(t, "pre-${resources.schemas.s.name}", r.Jobs["to_schema"].Name)
	assert.Equal(t, "pre-${resources.jobs.base.name} copy", r.Jobs["not_pure"].Name)
	assert.Equal(t, "${resources.jobs.base.name}", r.Pipelines["to_job"].Name)
	assert.Equal(t, "${resources.experiments.e.name}", r.Experiments["to_experiment"].Name)
	assert.Equal(t, "${resources.registered_models.m.name}", r.RegisteredModels["to_model"].Name)
}

// A prefix without letters or digits normalizes to "", so schemas, registered models and serving
// endpoints get no prefix and a reference to their names must still get one.
func TestApplyPresetsNamePrefixReferenceToUnprefixedName(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Presets: config.Presets{
				NamePrefix: "_",
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"to_job":    {JobSettings: jobs.JobSettings{Name: "${resources.jobs.base.name}"}},
					"to_schema": {JobSettings: jobs.JobSettings{Name: "${resources.schemas.s.name}"}},
				},
				Models: map[string]*resources.MlflowModel{
					"to_endpoint": {CreateModelRequest: ml.CreateModelRequest{Name: "${resources.model_serving_endpoints.e.name}"}},
				},
				RegisteredModels: map[string]*resources.RegisteredModel{
					"to_model": {CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{Name: "${resources.registered_models.m.name}"}},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())

	r := b.Config.Resources
	assert.Equal(t, "${resources.jobs.base.name}", r.Jobs["to_job"].Name)
	assert.Equal(t, "_${resources.schemas.s.name}", r.Jobs["to_schema"].Name)
	assert.Equal(t, "_${resources.model_serving_endpoints.e.name}", r.Models["to_endpoint"].Name)
	assert.Equal(t, "${resources.registered_models.m.name}", r.RegisteredModels["to_model"].Name)
}

// TestPrefixedNameFieldsMatchApply checks that prefixedNameFields names exactly the field that Apply
// prefixes for every resource type, so a reference to that field is not prefixed twice.
func TestPrefixedNameFieldsMatchApply(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{Presets: config.Presets{NamePrefix: "p_"}}}
	resourcesValue := reflect.ValueOf(&b.Config.Resources).Elem()

	// One resource of each type, with every top-level string field set to "v_<field>".
	setFields := map[string][]string{}
	for i := range resourcesValue.NumField() {
		group, _, _ := strings.Cut(resourcesValue.Type().Field(i).Tag.Get("json"), ",")
		mapValue := resourcesValue.Field(i)
		if mapValue.Kind() != reflect.Map || group == "" {
			continue
		}
		elem := reflect.New(mapValue.Type().Elem().Elem())
		require.NoError(t, structwalk.WalkType(elem.Type().Elem(), func(path *structpath.PatternNode, typ reflect.Type, sf *reflect.StructField) bool {
			if path == nil {
				return true
			}
			field := strings.TrimPrefix(path.String(), ".")
			// Internal and read-only fields are not user config.
			userField := sf != nil && sf.Tag.Get("bundle") != "internal" && sf.Tag.Get("bundle") != "readonly"
			if userField && typ.Kind() == reflect.String && !strings.Contains(field, ".") {
				require.NoError(t, structaccess.SetByString(elem.Interface(), field, "v_"+field))
				setFields[group] = append(setFields[group], field)
			}
			return path.String() == ""
		}))
		mapValue.Set(reflect.MakeMap(mapValue.Type()))
		mapValue.SetMapIndex(reflect.ValueOf("r"), elem)
	}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())

	for group, fields := range setFields {
		elem := resourcesValue.FieldByIndex(fieldIndexByJSONName(t, resourcesValue.Type(), group)).MapIndex(reflect.ValueOf("r")).Interface()
		var prefixed []string
		for _, field := range fields {
			value, err := structaccess.GetByString(elem, field)
			require.NoError(t, err)
			// Other presets rewrite enums and defaults; only a value that kept the old one at its end
			// was prefixed.
			if str, _ := value.(string); str != "v_"+field && strings.HasSuffix(str, "v_"+field) {
				prefixed = append(prefixed, field)
			}
		}
		var want []string
		if field, ok := prefixedNameFields[group]; ok {
			want = []string{field}
		}
		assert.Equal(t, want, prefixed, "fields Apply prefixes for %s", group)
	}
}

// TestPrefixedNameFieldsReferencesAreNotPrefixed checks that every loop in Apply goes through
// addPrefix, so a name that is a reference to a prefixed name is left as it is.
func TestPrefixedNameFieldsReferencesAreNotPrefixed(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{Presets: config.Presets{NamePrefix: "p_"}}}
	resourcesValue := reflect.ValueOf(&b.Config.Resources).Elem()

	references := map[string]string{}
	for group, field := range prefixedNameFields {
		mapValue := resourcesValue.FieldByIndex(fieldIndexByJSONName(t, resourcesValue.Type(), group))
		elem := reflect.New(mapValue.Type().Elem().Elem())
		references[group] = "${resources." + group + ".other." + field + "}"
		require.NoError(t, structaccess.SetByString(elem.Interface(), field, references[group]))
		mapValue.Set(reflect.MakeMap(mapValue.Type()))
		mapValue.SetMapIndex(reflect.ValueOf("r"), elem)
	}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())

	for group, field := range prefixedNameFields {
		elem := resourcesValue.FieldByIndex(fieldIndexByJSONName(t, resourcesValue.Type(), group)).MapIndex(reflect.ValueOf("r")).Interface()
		value, err := structaccess.GetByString(elem, field)
		require.NoError(t, err)
		assert.Equal(t, references[group], value, "reference in %s.%s", group, field)
	}
}

func fieldIndexByJSONName(t *testing.T, typ reflect.Type, name string) []int {
	for field := range typ.Fields() {
		if strings.Split(field.Tag.Get("json"), ",")[0] == name {
			return field.Index
		}
	}
	t.Fatalf("no field %s in %s", name, typ)
	return nil
}
