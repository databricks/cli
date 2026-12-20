package mutator

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/cache/v2"
	"github.com/databricks/cli/libs/diag"
)

type initializeCache struct{}

// InitializeCache initializes the bundle cache which can be used to cache API responses.
func InitializeCache() bundle.Mutator {
	return &initializeCache{}
}

func (m *initializeCache) Name() string {
	return "InitializeCache"
}

func (m *initializeCache) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	b.Cache = cache.Open(ctx, cache.WithObserver(recordBundleCacheMetrics(&b.Metrics)))
	return nil
}

func recordBundleCacheMetrics(m *bundle.Metrics) func(cache.Event) {
	return func(ev cache.Event) {
		m.SetBoolValue("local.cache.attempt", true)
		switch ev.Outcome {
		case cache.OutcomeHit:
			m.SetBoolValue("local.cache.hit", true)
		case cache.OutcomeMiss:
			m.SetBoolValue("local.cache.miss", true)
			m.AddDurationValue("local.cache.compute_duration", ev.ComputeDuration)
		case cache.OutcomeComputeError:
			m.SetBoolValue("local.cache.miss", true)
			m.SetBoolValue("local.cache.error", true)
		}
	}
}
