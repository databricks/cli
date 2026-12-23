package dresources

import (
	"reflect"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/calladapt"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func BenchmarkInitAll(b *testing.B) {
	var client *databricks.WorkspaceClient
	b.ReportAllocs()
	for b.Loop() {
		_, err := InitAll(client)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// TestAdapterBindsAllCallers checks that bind rebinds every BoundCaller field: a field missing
// from callers would keep the template's typed nil receiver.
func TestAdapterBindsAllCallers(t *testing.T) {
	var a Adapter
	fields := map[uintptr]string{}
	v := reflect.ValueOf(&a).Elem()
	for i := range v.NumField() {
		if v.Field(i).Type() == reflect.TypeFor[*calladapt.BoundCaller]() {
			fields[v.Field(i).Addr().Pointer()] = v.Type().Field(i).Name
		}
	}
	listed := map[uintptr]string{}
	for _, c := range a.callers() {
		p := reflect.ValueOf(c).Pointer()
		listed[p] = fields[p]
	}
	assert.Equal(t, fields, listed)

	// Every caller of an adapter must use that adapter's own instance, not the template's typed nil.
	adapters, err := InitAll(nil)
	require.NoError(t, err)
	for resourceType, adapter := range adapters {
		want := adapter.prepareState.Receiver.Pointer()
		assert.NotZero(t, want, resourceType)
		for _, c := range adapter.callers() {
			if *c != nil {
				assert.Equal(t, want, (*c).Receiver.Pointer(), "%s.%s", resourceType, (*c).Name)
			}
		}
	}
}

// TestAdapterCachedNormalizeResolvedState checks that the optional NormalizeResolvedState caller
// survives the per-process caching: the resources that implement it still report and run it from
// an adapter whose template an earlier NewAdapter call built.
func TestAdapterCachedNormalizeResolvedState(t *testing.T) {
	// Warm the cache for both types.
	_, err := InitAll(nil)
	require.NoError(t, err)

	adapter, err := NewAdapter(SupportedResources["jobs.permissions"], "jobs.permissions", nil)
	require.NoError(t, err)
	assert.True(t, adapter.HasNormalizeResolvedState())
	grants := []StatePermission{{Level: "CAN_MANAGE", ServicePrincipalName: "app-a"}}
	out, err := adapter.NormalizeResolvedState(&PermissionsState{EmbeddedSlice: grants}, nil)
	require.NoError(t, err)
	assert.Equal(t, grants, out.(*PermissionsState).EmbeddedSlice)

	adapter, err = NewAdapter(SupportedResources["service_principals.permissions"], "service_principals.permissions", nil)
	require.NoError(t, err)
	assert.True(t, adapter.HasNormalizeResolvedState())
	spg := []ServicePrincipalGrant{{Principal: "servicePrincipals/app-a", CanUse: true}}
	out, err = adapter.NormalizeResolvedState(&ServicePrincipalPermissionsState{EmbeddedSlice: spg}, nil)
	require.NoError(t, err)
	assert.Equal(t, spg, out.(*ServicePrincipalPermissionsState).EmbeddedSlice)
}

// TestAdapterOwnsResourceConfig checks that adapters don't share lifecycle configs through the
// cached template: callers such as bind tests modify the config of their adapter.
func TestAdapterOwnsResourceConfig(t *testing.T) {
	first, err := NewAdapter(SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)
	first.ResourceConfig().RequireEtag = true
	first.GeneratedResourceConfig().RequireEtag = true

	second, err := NewAdapter(SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)
	assert.False(t, second.ResourceConfig().RequireEtag)
	assert.False(t, second.GeneratedResourceConfig().RequireEtag)
}

// TestInitAllAllocs guards the per-process caching in NewAdapter: before it, InitAll redid the
// reflection for every resource type, about 95 allocations per type.
func TestInitAllAllocs(t *testing.T) {
	_, err := InitAll(nil)
	require.NoError(t, err)
	allocs := testing.AllocsPerRun(10, func() {
		_, _ = InitAll(nil)
	})
	// Loose enough for new optional methods or toolchain changes; far below the old ~95 per type.
	assert.Less(t, allocs, 40.0*float64(len(SupportedResources)))
}

// TestInitAllConcurrent starts from empty caches so that, under -race, the goroutines race on
// building the cache entries rather than only reading ones earlier tests built.
func TestInitAllConcurrent(t *testing.T) {
	newCalls.Clear()
	adapterTemplates.Clear()

	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			<-start
			_, err := InitAll(nil)
			assert.NoError(t, err)
		})
	}
	close(start)
	wg.Wait()
}
