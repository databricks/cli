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

	// Every caller of an adapter must use that adapter's own instance.
	first, err := InitAll(nil)
	require.NoError(t, err)
	second, err := InitAll(nil)
	require.NoError(t, err)
	for resourceType, adapter := range first {
		want := adapter.prepareState.Receiver.Pointer()
		assert.NotEqual(t, want, second[resourceType].prepareState.Receiver.Pointer(), resourceType)
		for _, c := range adapter.callers() {
			if *c != nil {
				assert.Equal(t, want, (*c).Receiver.Pointer(), "%s.%s", resourceType, (*c).Name)
			}
		}
	}
}

// TestInitAllAllocs guards the per-process caching in NewAdapter: before it, InitAll redid the
// reflection over every resource type and allocated about 7,000 objects per call.
func TestInitAllAllocs(t *testing.T) {
	_, err := InitAll(nil)
	require.NoError(t, err)
	allocs := testing.AllocsPerRun(10, func() {
		_, _ = InitAll(nil)
	})
	assert.Less(t, allocs, 2000.0)
}

func TestInitAllConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			_, err := InitAll(nil)
			assert.NoError(t, err)
		})
	}
	wg.Wait()
}
