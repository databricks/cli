package mutator_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/cache/v2"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitializeCache(t *testing.T) {
	ctx := t.Context()
	b := &bundle.Bundle{}

	// Cache should be nil initially
	assert.Nil(t, b.Cache)

	// Apply the mutator
	diags := bundle.Apply(ctx, b, mutator.InitializeCache())
	require.NoError(t, diags.Error())

	// Cache should now be initialized
	assert.NotNil(t, b.Cache)
}

func TestInitializeCacheRecordsMetrics(t *testing.T) {
	ctx := env.Set(t.Context(), "DATABRICKS_CACHE_DIR", t.TempDir())
	ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "true")
	spec := cache.Spec{Component: "test", TTL: time.Hour}

	run := func(key string, err error) *bundle.Metrics {
		b := &bundle.Bundle{}
		require.NoError(t, bundle.Apply(ctx, b, mutator.InitializeCache()).Error())
		_, _ = cache.GetOrCompute(ctx, b.Cache, spec, cache.Key(key), func(context.Context) (int, error) { return 1, err })
		return &b.Metrics
	}
	durations := func(m *bundle.Metrics) []string {
		var keys []string
		for _, e := range m.LocalCacheMeasurementsMs {
			keys = append(keys, e.Key)
		}
		return keys
	}

	miss := run("k", nil)
	assert.Equal(t, []protos.BoolMapEntry{
		{Key: "local.cache.attempt", Value: true},
		{Key: "local.cache.miss", Value: true},
	}, miss.BoolValues)
	assert.Equal(t, []string{"local.cache.compute_duration"}, durations(miss))

	hit := run("k", nil)
	assert.Equal(t, []protos.BoolMapEntry{
		{Key: "local.cache.attempt", Value: true},
		{Key: "local.cache.hit", Value: true},
	}, hit.BoolValues)
	assert.Empty(t, durations(hit))

	failed := run("err", errors.New("boom"))
	assert.Equal(t, []protos.BoolMapEntry{
		{Key: "local.cache.attempt", Value: true},
		{Key: "local.cache.miss", Value: true},
		{Key: "local.cache.error", Value: true},
	}, failed.BoolValues)
	assert.Empty(t, durations(failed))
}
