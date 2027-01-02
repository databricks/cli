package dresources

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/calladapt"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func BenchmarkInitAll(b *testing.B) {
	var client *databricks.WorkspaceClient
	b.ReportAllocs()
	for b.Loop() {
		_, err := initAll(client)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkInitAllOffline(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_, err := InitAll(nil)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// TestInitAllOfflineIsACopy checks that the offline adapters are built once and that a caller
// gets its own map, so changing it doesn't reach the next caller.
func TestInitAllOfflineIsACopy(t *testing.T) {
	first, err := InitAll(nil)
	require.NoError(t, err)
	second, err := InitAll(nil)
	require.NoError(t, err)
	require.Len(t, first, len(SupportedResources))
	for resourceType, adapter := range first {
		assert.Same(t, adapter, second[resourceType], resourceType)
	}
	delete(first, "jobs")
	assert.Contains(t, second, "jobs")
	third, err := InitAll(nil)
	require.NoError(t, err)
	assert.Contains(t, third, "jobs")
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

// TestAdaptersShareResourceConfig checks that adapters of a type share the config loaded from
// configs/ instead of each carrying a copy. It checks the sharing only; that no one writes to the
// shared config is the documented contract of ResourceConfig.
func TestAdaptersShareResourceConfig(t *testing.T) {
	first, err := initAll(nil)
	require.NoError(t, err)
	second, err := initAll(nil)
	require.NoError(t, err)
	for resourceType, adapter := range first {
		other, ok := second[resourceType]
		require.True(t, ok, resourceType)
		assert.Same(t, adapter.ResourceConfig(), other.ResourceConfig(), resourceType)
		assert.Same(t, adapter.GeneratedResourceConfig(), other.GeneratedResourceConfig(), resourceType)
		assert.Equal(t, GetResourceConfig(resourceType), adapter.ResourceConfig(), resourceType)
		assert.Equal(t, GetGeneratedResourceConfig(resourceType), adapter.GeneratedResourceConfig(), resourceType)
	}
}

// TestWithResourceConfig checks that the copy is set up for its own config, as NewAdapter sets
// up an adapter for its type's, and that the shared config stays as it was.
func TestWithResourceConfig(t *testing.T) {
	adapter, err := NewAdapter(SupportedResources["dashboards"], "dashboards", nil)
	require.NoError(t, err)
	shared := adapter.ResourceConfig()
	require.True(t, shared.RequireEtag)
	require.NotNil(t, adapter.doReadEtag)

	cfg := *shared
	cfg.RequireEtag = false
	changed, err := adapter.WithResourceConfig(&cfg)
	require.NoError(t, err)
	assert.Same(t, &cfg, changed.ResourceConfig())
	assert.Nil(t, changed.doReadEtag)
	assert.Equal(t, adapter.prepareState.Receiver.Pointer(), changed.prepareState.Receiver.Pointer())
	assert.Same(t, shared, adapter.ResourceConfig())
	assert.True(t, shared.RequireEtag)
	assert.NotNil(t, adapter.doReadEtag)

	jobs, err := NewAdapter(SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)
	cfg = *jobs.ResourceConfig()
	cfg.ImportOnPlan = true
	_, err = jobs.WithResourceConfig(&cfg)
	assert.EqualError(t, err, "import_on_plan requires IDFromState")

	// Jobs have no Status, so there is nothing for a settle_timeout to bound.
	cfg = *jobs.ResourceConfig()
	cfg.SettleTimeout = time.Minute
	_, err = jobs.WithResourceConfig(&cfg)
	assert.EqualError(t, err, "settle_timeout requires Status")

	// A name_field needs no Status: a create that fails is read by it, and with no Status the
	// resource never counts as being deleted.
	cfg = *jobs.ResourceConfig()
	cfg.NameField = "name"
	_, err = jobs.WithResourceConfig(&cfg)
	assert.EqualError(t, err, "name_field name must be the one field in provided_id_fields or updatable_id_fields")
	namePattern, err := structpath.ParsePattern("name")
	require.NoError(t, err)
	cfg.ProvidedIDFields = []FieldRule{{Field: namePattern, Reason: "id_field"}}
	_, err = jobs.WithResourceConfig(&cfg)
	require.NoError(t, err)
	// With a parent, the name only composes the ID, and IDFromState composes it.
	cfg.ParentIDFields = []FieldRule{{Field: namePattern, Reason: "parent"}}
	_, err = jobs.WithResourceConfig(&cfg)
	assert.EqualError(t, err, "parent_id_fields requires IDFromState")

	catalogAdapter, err := NewAdapter(SupportedResources["catalogs"], "catalogs", nil)
	require.NoError(t, err)
	cfg = *catalogAdapter.ResourceConfig()
	cfg.NameField, cfg.CreateTimeField, cfg.CreatorField = "", "", ""
	_, err = catalogAdapter.WithResourceConfig(&cfg)
	require.NoError(t, err)
	cfg.CreateTimeField = "created_at"
	_, err = catalogAdapter.WithResourceConfig(&cfg)
	assert.EqualError(t, err, "create_time_field requires name_field")
	cfg.NameField = "name"
	cfg.CreateTimeField = "name"
	_, err = catalogAdapter.WithResourceConfig(&cfg)
	require.NoError(t, err, "a string create time is accepted")
	cfg.CreateTimeField = "created_at"
	cfg.CreatorField = "created_at"
	_, err = catalogAdapter.WithResourceConfig(&cfg)
	assert.ErrorContains(t, err, "creator_field must be a string")
	cfg.CreatorField = "created_by"
	_, err = catalogAdapter.WithResourceConfig(&cfg)
	require.NoError(t, err)
	cfg.CreateTimeField = ""
	_, err = catalogAdapter.WithResourceConfig(&cfg)
	assert.EqualError(t, err, "creator_field requires create_time_field")

	volumes, err := NewAdapter(SupportedResources["volumes"], "volumes", nil)
	require.NoError(t, err)
	volumeID := structpath.MustParsePath("volume_id")
	require.True(t, volumes.IsInternalIDField(volumeID))
	cfg = *volumes.ResourceConfig()
	cfg.InternalIDField = ""
	changed, err = volumes.WithResourceConfig(&cfg)
	require.NoError(t, err)
	assert.False(t, changed.IsInternalIDField(volumeID))
	assert.True(t, volumes.IsInternalIDField(volumeID))

	// Clearing name_field turns off the framework's repeat of a create whose name is taken.
	appsAdapter, err := NewAdapter(SupportedResources["apps"], "apps", nil)
	require.NoError(t, err)
	require.Equal(t, "my-app", appsAdapter.Name(&AppState{Name: "my-app"}))
	cfg = *appsAdapter.ResourceConfig()
	cfg.NameField = ""
	changed, err = appsAdapter.WithResourceConfig(&cfg)
	require.NoError(t, err)
	assert.Empty(t, changed.Name(&AppState{Name: "my-app"}))

	// Volumes have no DoReadEtag, which require_etag makes required.
	cfg = *volumes.ResourceConfig()
	cfg.RequireEtag = true
	_, err = volumes.WithResourceConfig(&cfg)
	assert.ErrorContains(t, err, "require_etag: ")
}

// TestInitAllAllocs guards the per-process caching in NewAdapter: before it, InitAll redid the
// reflection for every resource type, about 95 allocations per type.
func TestInitAllAllocs(t *testing.T) {
	_, err := initAll(nil)
	require.NoError(t, err)
	allocs := testing.AllocsPerRun(10, func() {
		_, _ = initAll(nil)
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
			_, err := initAll(nil)
			assert.NoError(t, err)
		})
	}
	close(start)
	wg.Wait()
}
