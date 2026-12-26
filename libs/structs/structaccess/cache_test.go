package structaccess

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

type cacheEmbeddedLeaf struct {
	Leaf            string   `json:"leaf,omitempty"`
	Shared          string   `json:"shared"`
	ForceSendFields []string `json:"-"`
}

type cacheEmbeddedMiddle struct {
	cacheEmbeddedLeaf
	Middle string `json:"middle"`
}

type cacheTagged struct {
	*cacheEmbeddedMiddle
	Shared        string   `json:"shared,omitempty"`
	Plain         string   `json:"plain"`
	Omit          int      `json:"omit,omitempty"`
	Skipped       string   `json:"-"`
	Readonly      string   `json:"readonly" bundle:"readonly"`
	Internal      string   `json:"internal" bundle:"internal"`
	NoTag         string   // not addressable by key
	EmbeddedSlice []string `json:"embedded_slice"`
}

// keysOf returns every JSON name and Go name in t and the structs it embeds, plus a key no
// field has, so a lookup is checked for hits and misses alike.
func keysOf(t reflect.Type) []string {
	keys := []string{"missing"}
	for sf := range t.Fields() {
		keys = append(keys, sf.Name)
		if name, _, _ := strings.Cut(sf.Tag.Get("json"), ","); name != "" {
			keys = append(keys, name)
		}
		ft := sf.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if sf.Anonymous && ft.Kind() == reflect.Struct {
			keys = append(keys, keysOf(ft)...)
		}
	}
	return keys
}

// structTypesOf returns t and every struct type it embeds.
func structTypesOf(t reflect.Type) []reflect.Type {
	types := []reflect.Type{t}
	for sf := range t.Fields() {
		ft := sf.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if sf.Anonymous && ft.Kind() == reflect.Struct {
			types = append(types, structTypesOf(ft)...)
		}
	}
	return types
}

func clearLookupCaches() {
	structMetaCache.Clear()
}

// uncachedForceSendFieldsIndex is the lookup forceSendFields did before the cache: the index
// of the ForceSendFields field t declares itself, or -1 when it declares none.
func uncachedForceSendFieldsIndex(t reflect.Type) int {
	for i := range t.NumField() {
		field := t.Field(i)
		if field.Name == "ForceSendFields" && !field.Anonymous {
			return i
		}
	}
	return -1
}

// uncachedStructField is the lookup of a struct's direct fields before the cache: a scan of
// t's fields for the first one key addresses.
func uncachedStructField(t reflect.Type, key string) (reflect.StructField, bool) {
	for sf := range t.Fields() {
		if sf.PkgPath != "" || sf.Anonymous || IsSkippedField(sf) || sf.Name == EmbeddedSliceFieldName {
			continue
		}
		name := structtag.JSONTag(sf.Tag.Get("json")).Name()
		if name != "" && name == key {
			btag := structtag.BundleTag(sf.Tag.Get("bundle"))
			if btag.Internal() || btag.ReadOnly() {
				continue
			}
			return sf, true
		}
	}
	return reflect.StructField{}, false
}

func TestCachedLookupsMatchUncached(t *testing.T) {
	clearLookupCaches()
	roots := []reflect.Type{
		reflect.TypeFor[cacheTagged](),
		reflect.TypeFor[outerWithFSF](),
		reflect.TypeFor[jobs.Task](),
		reflect.TypeFor[resources.Job](),
	}
	for _, root := range roots {
		for _, typ := range structTypesOf(root) {
			keys := keysOf(typ)
			// Twice: the first pass fills the cache, the second reads it.
			for pass := range 2 {
				meta := getStructMeta(typ)
				for _, key := range keys {
					wantField, wantFound := uncachedStructField(typ, key)
					got, gotFound := meta.direct[key]
					assert.Equal(t, wantFound, gotFound, "pass %d: %s.%q", pass, typ, key)
					assert.Equal(t, wantField, got.sf, "pass %d: %s.%q", pass, typ, key)
				}
				assert.Equal(t, uncachedForceSendFieldsIndex(typ), meta.forceSendIdx, "pass %d: %s", pass, typ)
			}
		}
	}
}

// The expected values are what Get returned before the cache. Comparing cold and warm calls
// alone would not catch a filtering bug, since both read the same per-type table.
func TestGetWithColdAndWarmCache(t *testing.T) {
	middle := &cacheEmbeddedMiddle{Middle: "m"}
	middle.Shared = "deep"
	middle.ForceSendFields = []string{"Leaf"}
	obj := cacheTagged{
		cacheEmbeddedMiddle: middle,
		Shared:              "shallow",
		Plain:               "p",
		Readonly:            "r",
		Internal:            "i",
	}
	tests := []struct {
		path    string
		want    any
		wantErr string
	}{
		{
			// Empty and omitempty, but forced by the declaring struct's ForceSendFields.
			path: "leaf",
			want: "",
		},
		{
			// The shallower of two fields with the same key wins.
			path: "shared",
			want: "shallow",
		},
		{
			path: "middle",
			want: "m",
		},
		{
			path: "plain",
			want: "p",
		},
		{
			// Empty and omitempty, and the owner has no ForceSendFields.
			path: "omit",
		},
		{
			path:    "-",
			wantErr: `-: field "-" not found in structaccess.cacheTagged`,
		},
		{
			path:    "readonly",
			wantErr: `readonly: field "readonly" not found in structaccess.cacheTagged`,
		},
		{
			path:    "internal",
			wantErr: `internal: field "internal" not found in structaccess.cacheTagged`,
		},
		{
			path:    "NoTag",
			wantErr: `NoTag: field "NoTag" not found in structaccess.cacheTagged`,
		},
		{
			path:    "embedded_slice",
			wantErr: `embedded_slice: field "embedded_slice" not found in structaccess.cacheTagged`,
		},
		{
			path:    "missing",
			wantErr: `missing: field "missing" not found in structaccess.cacheTagged`,
		},
	}
	for _, cache := range []string{"cold", "warm"} {
		for _, tt := range tests {
			t.Run(cache+"/"+tt.path, func(t *testing.T) {
				if cache == "cold" {
					clearLookupCaches()
				}
				got, err := GetByString(obj, tt.path)
				if tt.wantErr != "" {
					assert.EqualError(t, err, tt.wantErr)
					return
				}
				assert.NoError(t, err)
				assert.Equal(t, tt.want, got)
			})
		}
	}
}

// TestGetConcurrent releases all goroutines at once on an empty cache, many times over,
// so they race to fill it. A cache that isn't safe for concurrent use then fails with
// "concurrent map writes" even without -race.
func TestGetConcurrent(t *testing.T) {
	job := largeJob(50)
	path := structpath.MustParsePath("tasks[task_key='task_0049'].notebook_task.notebook_path")
	for range 200 {
		clearLookupCaches()
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				<-start
				got, err := Get(job, path)
				assert.NoError(t, err)
				assert.Equal(t, "/Shared/notebook_0049", got)
			})
		}
		close(start)
		wg.Wait()
	}
}

func largeJob(tasks int) *jobs.JobSettings {
	job := &jobs.JobSettings{Name: "large"}
	for i := range tasks {
		job.Tasks = append(job.Tasks, jobs.Task{
			TaskKey:       fmt.Sprintf("task_%04d", i),
			NotebookTask:  &jobs.NotebookTask{NotebookPath: fmt.Sprintf("/Shared/notebook_%04d", i)},
			JobClusterKey: "main_cluster",
		})
	}
	return job
}

// BenchmarkGetKeyValue1000Tasks reads a field of the last of 1000 tasks by task_key, the
// lookup a plan does for each field of each task of a large job.
func BenchmarkGetKeyValue1000Tasks(b *testing.B) {
	job := largeJob(1000)
	path := structpath.MustParsePath("tasks[task_key='task_0999'].notebook_task.notebook_path")
	for b.Loop() {
		if _, err := Get(job, path); err != nil {
			b.Fatal(err)
		}
	}
}
