package engine

import (
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFromEnv(t *testing.T) {
	ctx := env.Set(t.Context(), EnvVar, "direct")
	e, err := FromEnv(ctx)
	require.NoError(t, err)
	assert.Equal(t, EngineDirect, e)
}

func TestFromEnvNotSet(t *testing.T) {
	e, err := FromEnv(t.Context())
	require.NoError(t, err)
	assert.Equal(t, EngineNotSet, e)
}

func TestFromEnvInvalid(t *testing.T) {
	ctx := env.Set(t.Context(), EnvVar, "invalid")
	_, err := FromEnv(ctx)
	assert.Error(t, err)
}

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		configured EngineType
		env, verb  string
		want       string
		atEngine   bool
	}{
		{configured: "direct", env: "bogus", verb: "deploy"},
		{configured: "bogus", verb: "run", want: `invalid value "bogus" for engine (expected "direct")`, atEngine: true},
		{configured: "terraform", verb: "deploy", want: TerraformRemovedSummary, atEngine: true},
		{configured: "terraform", verb: "summary"},
		{env: "bogus", verb: "deploy", want: `unexpected setting for DATABRICKS_BUNDLE_ENGINE="bogus" (expected 'direct')`},
		{env: "terraform", verb: "deploy", want: TerraformRemovedSummary},
		{env: "terraform", verb: "run"},
		{env: "bogus", verb: "summary"},
		{verb: "deploy"},
	} {
		diags := Check(tc.configured, tc.env, tc.verb)
		if tc.want == "" {
			assert.Empty(t, diags, "%+v", tc)
			continue
		}
		require.Len(t, diags, 1, "%+v", tc)
		assert.Equal(t, tc.want, diags[0].Summary, "%+v", tc)
		assert.Equal(t, tc.atEngine, len(diags[0].Paths) == 1, "%+v", tc)
	}
}
