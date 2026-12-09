package resourcemutator

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/serving"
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

func TestApplyPresetsNormalizedPrefix(t *testing.T) {
	tests := []struct {
		name                string
		prefix              string
		preserveUnderscores bool
		explicitFalse       bool
		generated           bool
		wantPrefix          string
	}{
		{name: "default trailing underscore", prefix: "my_user_", wantPrefix: "my_user"},
		{name: "default repeated underscores", prefix: "my__user__", wantPrefix: "my_user"},
		{name: "explicit false", prefix: "my_user_", explicitFalse: true, wantPrefix: "my_user"},
		{name: "opt-in trailing underscore", prefix: "my_user_", preserveUnderscores: true, wantPrefix: "my_user_"},
		{name: "opt-in repeated underscores", prefix: "my__user__", preserveUnderscores: true, wantPrefix: "my__user__"},
		{name: "opt-in bracketed underscores", prefix: "[qa__team] ", preserveUnderscores: true, wantPrefix: "qa__team_"},
		{name: "opt-in bracketed trailing underscore", prefix: "[qa_] ", preserveUnderscores: true, wantPrefix: "qa_"},
		{name: "opt-in bracketed repeated trailing underscores", prefix: "[qa__] ", preserveUnderscores: true, wantPrefix: "qa__"},
		{name: "generated development prefix", prefix: "[dev qa__team] ", preserveUnderscores: true, generated: true, wantPrefix: "dev_qa_team_"},
		{name: "bracketed prefix", prefix: "[prod] ", wantPrefix: "prod_"},
		{name: "other separators", prefix: "a-b", preserveUnderscores: true, wantPrefix: "a_b"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var experimental *config.Experimental
			if test.preserveUnderscores || test.explicitFalse {
				preserve := test.preserveUnderscores
				experimental = &config.Experimental{PreserveNamePrefixUnderscores: &preserve}
			}
			b := &bundle.Bundle{
				GeneratedNamePrefix: test.generated,
				Config: config.Root{
					Presets:      config.Presets{NamePrefix: test.prefix},
					Experimental: experimental,
					Resources: config.Resources{
						Schemas: map[string]*resources.Schema{
							"qc": {CreateSchema: catalog.CreateSchema{CatalogName: "my_catalog", Name: "qc"}},
						},
						RegisteredModels: map[string]*resources.RegisteredModel{
							"model": {CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{Name: "model"}},
						},
						ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
							"endpoint": {CreateServingEndpoint: serving.CreateServingEndpoint{Name: "endpoint"}},
						},
					},
				},
			}

			diags := bundle.Apply(t.Context(), b, ApplyPresets())
			require.NoError(t, diags.Error())
			assert.Equal(t, test.wantPrefix+"qc", b.Config.Resources.Schemas["qc"].Name)
			assert.Equal(t, test.wantPrefix+"model", b.Config.Resources.RegisteredModels["model"].Name)
			assert.Equal(t, test.wantPrefix+"endpoint", b.Config.Resources.ModelServingEndpoints["endpoint"].Name)
		})
	}
}
