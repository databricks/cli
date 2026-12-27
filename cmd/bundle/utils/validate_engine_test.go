package utils

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
)

func TestValidateEngineEnvConfigTakesPriority(t *testing.T) {
	ctx := env.Set(t.Context(), engine.EnvVar, "terraform")
	b := &bundle.Bundle{Config: config.Root{Bundle: config.Bundle{Engine: engine.EngineDirect}}}
	assert.NoError(t, ValidateEngineEnv(ctx, b))
}

func TestValidateEngineEnvEnvVarDirect(t *testing.T) {
	ctx := env.Set(t.Context(), engine.EnvVar, "direct")
	b := &bundle.Bundle{Config: config.Root{}}
	assert.NoError(t, ValidateEngineEnv(ctx, b))
}

func TestValidateEngineEnvNothingSet(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{}}
	assert.NoError(t, ValidateEngineEnv(t.Context(), b))
}

func TestValidateEngineEnvInvalidEnvVar(t *testing.T) {
	ctx := env.Set(t.Context(), engine.EnvVar, "invalid")
	b := &bundle.Bundle{Config: config.Root{}}
	assert.Error(t, ValidateEngineEnv(ctx, b))
}

func TestValidateEngineEnvInvalidEnvVarIgnoredWhenConfigSet(t *testing.T) {
	ctx := env.Set(t.Context(), engine.EnvVar, "invalid")
	b := &bundle.Bundle{Config: config.Root{Bundle: config.Bundle{Engine: engine.EngineDirect}}}
	assert.NoError(t, ValidateEngineEnv(ctx, b))
}

func TestValidateEngineEnvTerraformEnvVar(t *testing.T) {
	ctx := env.Set(t.Context(), engine.EnvVar, "terraform")
	b := &bundle.Bundle{Config: config.Root{}}
	assert.EqualError(t, ValidateEngineEnv(ctx, b), engine.TerraformRemovedEnvMessage)
}

// A bundle.engine is the rules' to check: the env var is not read then.
func TestValidateEngineEnvTerraformEnvVarIgnoredWhenConfigSet(t *testing.T) {
	ctx := env.Set(t.Context(), engine.EnvVar, "terraform")
	b := &bundle.Bundle{Config: config.Root{Bundle: config.Bundle{Engine: engine.EngineTerraform}}}
	assert.NoError(t, ValidateEngineEnv(ctx, b))
}
