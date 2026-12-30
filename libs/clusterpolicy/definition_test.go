package clusterpolicy

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDefinitionKeepsNumbers(t *testing.T) {
	definition, err := ParseDefinition(`{
		"autotermination_minutes": {"type": "fixed", "value": 60},
		"spark_conf.spark.sql.shuffle.partitions": {"type": "unlimited", "defaultValue": 7},
		"custom_tags.Team": {"type": "forbidden"}
	}`)
	require.NoError(t, err)
	assert.Equal(t, json.Number("60"), definition["autotermination_minutes"].EffectiveValue(false))
	assert.Nil(t, definition["spark_conf.spark.sql.shuffle.partitions"].EffectiveValue(false))
	assert.Equal(t, json.Number("7"), definition["spark_conf.spark.sql.shuffle.partitions"].EffectiveValue(true))
	assert.Nil(t, definition["custom_tags.Team"].EffectiveValue(true))
	assert.Nil(t, definition["missing"].EffectiveValue(true))

	_, err = ParseDefinition(`{"spark_version": `)
	assert.Error(t, err)
}

func TestValueEquals(t *testing.T) {
	for _, tt := range []struct {
		name         string
		policy, want any
		equal        bool
	}{
		{"int field", json.Number("60"), int64(60), true},
		{"float field", json.Number("1.5"), 1.5, true},
		{"string field holds number literal", json.Number("7"), "7", true},
		{"string field holds bool literal", true, "true", true},
		{"different number", json.Number("60"), int64(61), false},
		{"number against bool", json.Number("1"), true, false},
		{"strings", "dev", "dev", true},
		{"bools", false, false, true},
		{"nil policy value", nil, "dev", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.equal, ValueEquals(tt.policy, tt.want))
		})
	}
}

func TestDefinitionIsPolicyValue(t *testing.T) {
	definition, err := ParseDefinition(`{
		"spark_version": {"type": "fixed", "value": "15.4.x-scala2.12"},
		"autotermination_minutes": {"type": "range", "defaultValue": 60},
		"custom_tags.CostCenter": {"type": "fixed", "value": "dev-1234"},
		"spark_conf.spark.sql.shuffle.partitions": {"type": "unlimited", "defaultValue": 7},
		"spark_conf.*": {"type": "fixed", "value": "any"},
		"init_scripts.0.volumes.destination": {"type": "allowlist", "values": ["/Volumes/a"]},
		"init_scripts.*.volumes.destination": {"type": "fixed", "value": "/Volumes/shared"},
		"ssh_public_keys.*": {"type": "fixed", "value": "ssh-rsa key"},
		"cluster_log_conf.type": {"type": "fixed", "value": "DBFS"},
		"cluster_log_conf.path": {"type": "fixed", "value": "dbfs:/logs"},
		"cluster_log_conf.region": {"type": "fixed", "value": "us-west-2"}
	}`)
	require.NoError(t, err)

	for _, tt := range []struct {
		name          string
		path          string
		value         any
		applyDefaults bool
		want          bool
	}{
		{"fixed matches its value", "spark_version", "15.4.x-scala2.12", false, true},
		{"fixed matches a stale value", "spark_version", "14.3.x-scala2.12", false, true},
		{"default requires the flag", "autotermination_minutes", int64(60), false, false},
		{"default matches with the flag", "autotermination_minutes", int64(60), true, true},
		{"default requires equality", "autotermination_minutes", int64(30), true, false},
		{"unconstrained attribute", "node_type_id", "i3.xlarge", true, false},
		{"dotted map key is one attribute", "spark_conf['spark.sql.shuffle.partitions']", "7", true, true},
		{"map wildcard does not supply entries", "spark_conf['spark.other']", "any", true, false},
		{"map key in policy language", "custom_tags.CostCenter", "dev-1234", false, true},
		{"indexed rule masks the wildcard", "init_scripts[0].volumes.destination", "/Volumes/shared", false, false},
		{"wildcard applies to other indices", "init_scripts[1].volumes.destination", "/Volumes/other", false, true},
		{"wildcard array element", "ssh_public_keys[3]", "other", false, true},
		{"log destination matches type and path", "cluster_log_conf.dbfs.destination", "dbfs:/logs", false, true},
		{"log destination of another storage", "cluster_log_conf.s3.destination", "dbfs:/logs", false, false},
		{"log region alias", "cluster_log_conf.s3.region", "eu-west-1", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path, err := structpath.ParsePath(tt.path)
			require.NoError(t, err)
			assert.Equal(t, tt.want, definition.IsPolicyValue(path, tt.value, tt.applyDefaults))
		})
	}
}

// IsPolicyValue compares an auto: default literally; ResolvesSparkVersion reports it.
func TestDefinitionAutoSparkVersion(t *testing.T) {
	definition, err := ParseDefinition(`{
		"spark_version": {"type": "unlimited", "defaultValue": "auto:latest-lts"},
		"custom_tags.Version": {"type": "unlimited", "defaultValue": "auto:latest-lts"}
	}`)
	require.NoError(t, err)
	assert.False(t, definition.IsPolicyValue(structpath.MustParsePath("spark_version"), "18.x-scala2.13", true))
	valueType, ok := definition.ResolvesSparkVersion(true)
	assert.True(t, ok)
	assert.Equal(t, ValueTypeDefault, valueType)
	_, ok = definition.ResolvesSparkVersion(false)
	assert.False(t, ok)
	_, ok = Definition{"custom_tags.Version": definition["custom_tags.Version"]}.ResolvesSparkVersion(true)
	assert.False(t, ok)

	// A fixed auto: version is resolved too, with or without apply_policy_default_values.
	fixed, err := ParseDefinition(`{"spark_version": {"type": "fixed", "value": "auto:latest-lts"}}`)
	require.NoError(t, err)
	valueType, ok = fixed.ResolvesSparkVersion(false)
	assert.True(t, ok)
	assert.Equal(t, ValueTypeFixed, valueType)
}

func TestDefinitionSuppliesMLRuntime(t *testing.T) {
	tests := []struct {
		name          string
		element       Element
		applyDefaults bool
		want          string
		wantOK        bool
	}{
		{
			name:    "fixed ML version",
			element: Element{Type: "fixed", Value: "auto:latest-ml"},
			want:    ValueTypeFixed,
			wantOK:  true,
		},
		{
			name:          "ML default with apply_policy_default_values",
			element:       Element{Type: "unlimited", DefaultValue: "auto:latest-lts-ml"},
			applyDefaults: true,
			want:          ValueTypeDefault,
			wantOK:        true,
		},
		{
			name:    "ML default without apply_policy_default_values",
			element: Element{Type: "unlimited", DefaultValue: "auto:latest-lts-ml"},
		},
		{
			name:    "non-ML auto: version",
			element: Element{Type: "fixed", Value: "auto:latest-lts"},
		},
		// The backend is not known to rewrite a concrete ML version.
		{
			name:    "concrete ML version",
			element: Element{Type: "fixed", Value: "15.4.x-cpu-ml-scala2.12"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			valueType, ok := Definition{"spark_version": tt.element}.SuppliesMLRuntime(tt.applyDefaults)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, valueType)
		})
	}
	_, ok := Definition{}.SuppliesMLRuntime(true)
	assert.False(t, ok)
}

func TestDefinitionConflictsWithFixedValue(t *testing.T) {
	path := structpath.MustParsePath("custom_tags.Team")
	definition := Definition{"custom_tags.Team": {Type: "fixed", Value: "new"}}
	assert.True(t, definition.ConflictsWithFixedValue(path, "old", false))
	assert.False(t, definition.ConflictsWithFixedValue(path, "new", false))
	// Only a fixed element conflicts.
	assert.False(t, Definition{"custom_tags.Team": {Type: "unlimited", DefaultValue: "new"}}.ConflictsWithFixedValue(path, "old", true))
	assert.False(t, Definition{}.ConflictsWithFixedValue(path, "old", false))
}

func TestDefinitionElementChanged(t *testing.T) {
	path := structpath.MustParsePath("spark_version")
	definition := Definition{"spark_version": {Type: "fixed", Value: "auto:latest-lts"}}
	assert.True(t, definition.ElementChanged(path, false, Definition{}))
	assert.True(t, definition.ElementChanged(path, false, Definition{"spark_version": {Type: "fixed", Value: "15.4.x-scala2.12"}}))
	assert.False(t, definition.ElementChanged(path, false, definition))
}

// The policy may name a mode by the alias the cluster reports under another name.
func TestDefinitionDataSecurityModeAliases(t *testing.T) {
	path := structpath.MustParsePath("data_security_mode")
	fixed := Definition{"data_security_mode": {Type: "fixed", Value: "DATA_SECURITY_MODE_STANDARD"}}
	assert.False(t, fixed.ConflictsWithFixedValue(path, "USER_ISOLATION", false))
	assert.True(t, fixed.ConflictsWithFixedValue(path, "SINGLE_USER", false))
	auto := Definition{"data_security_mode": {Type: "fixed", Value: "DATA_SECURITY_MODE_AUTO"}}
	assert.False(t, auto.ConflictsWithFixedValue(path, "SINGLE_USER", false))
	assert.False(t, auto.ConflictsWithFixedValue(path, "USER_ISOLATION", false))

	defaulted := Definition{"data_security_mode": {Type: "allowlist", DefaultValue: "DATA_SECURITY_MODE_DEDICATED"}}
	valueType, ok := defaulted.PolicyValueType(path, "SINGLE_USER", true)
	assert.True(t, ok)
	assert.Equal(t, ValueTypeDefault, valueType)
	_, ok = defaulted.PolicyValueType(path, "USER_ISOLATION", true)
	assert.False(t, ok)
	// config-remote-sync drops a 1:1 alias of a default as the policy's value.
	assert.True(t, defaulted.IsPolicyValue(path, "SINGLE_USER", true))
	standard := Definition{"data_security_mode": {Type: "unlimited", DefaultValue: "DATA_SECURITY_MODE_STANDARD"}}
	assert.True(t, standard.IsPolicyValue(path, "USER_ISOLATION", true))
	assert.False(t, standard.IsPolicyValue(path, "SINGLE_USER", true))
	// config-remote-sync keeps the mode the backend picked for an AUTO default.
	autoDefault := Definition{"data_security_mode": {Type: "unlimited", DefaultValue: "DATA_SECURITY_MODE_AUTO"}}
	assert.False(t, autoDefault.IsPolicyValue(path, "USER_ISOLATION", true))
	_, ok = autoDefault.PolicyValueType(path, "USER_ISOLATION", true)
	assert.True(t, ok)
	// The alias is only for data_security_mode.
	assert.True(t, Definition{"custom_tags.Mode": {Type: "fixed", Value: "DATA_SECURITY_MODE_STANDARD"}}.ConflictsWithFixedValue(structpath.MustParsePath("custom_tags.Mode"), "USER_ISOLATION", false))
}
