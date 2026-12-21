package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/require"
)

// The tests that hold the engine to the old load and initialize pipeline read what that pipeline
// gave from OldPipelineFile, which it wrote when it still existed. A value of a run that differs from
// run to run is written as a name: the folder of the copied bundle as $DIR and the local workspace as
// $HOST, with forward slashes.

// OldPipelineFile is the record of the old pipeline's results, by test and case.
var OldPipelineFile = filepath.Join("..", "testdata", "old_pipeline.json")

// OldDiag is a diagnostic of the old pipeline as the tests compare it.
type OldDiag struct {
	Severity diag.Severity `json:"severity"`
	Summary  string        `json:"summary"`
	Paths    []string      `json:"paths,omitempty"`
}

// OldDiags is the record form of diagnostics.
func OldDiags(ds diag.Diagnostics, dir, host string) []OldDiag {
	var out []OldDiag
	for _, d := range ds {
		od := OldDiag{Severity: d.Severity, Summary: NameRun(d.Summary, dir, host)}
		for _, p := range d.Paths {
			od.Paths = append(od.Paths, p.String())
		}
		out = append(out, od)
	}
	return out
}

// NameRun writes the folder and the host of a run in s as their names.
func NameRun(s, dir, host string) string {
	r := strings.NewReplacer(dir, "$DIR", filepath.ToSlash(dir), "$DIR", host, "$HOST")
	return filepath.ToSlash(r.Replace(s))
}

// NameRunValue is NameRun on every string of a JSON value.
func NameRunValue(v any, dir, host string) any {
	switch x := v.(type) {
	case string:
		return NameRun(x, dir, host)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[NameRun(k, dir, host)] = NameRunValue(e, dir, host)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = NameRunValue(e, dir, host)
		}
		return out
	}
	return v
}

var oldPipeline = sync.OnceValues(func() (map[string]map[string]json.RawMessage, error) {
	buf, err := os.ReadFile(OldPipelineFile)
	if err != nil {
		return nil, err
	}
	var out map[string]map[string]json.RawMessage
	return out, json.Unmarshal(buf, &out)
})

// ReadOldPipeline reads the old pipeline's result of a case of a test into v.
func ReadOldPipeline(t *testing.T, test, name string, v any) {
	all, err := oldPipeline()
	require.NoError(t, err)
	raw, ok := all[test][name]
	require.True(t, ok, "%s has no result of %s %s", OldPipelineFile, test, name)
	require.NoError(t, json.Unmarshal(raw, v))
}

// RestoreDiags is the diagnostics of a record.
func RestoreDiags(t *testing.T, ods []OldDiag) diag.Diagnostics {
	var out diag.Diagnostics
	for _, od := range ods {
		d := diag.Diagnostic{Severity: od.Severity, Summary: od.Summary}
		for _, s := range od.Paths {
			p, err := structpath.ParsePath(s)
			require.NoError(t, err)
			d.Paths = append(d.Paths, p)
		}
		out = append(out, d)
	}
	return out
}

// RecordOldPipeline makes the tests run the old pipeline and write its results to OldPipelineFile
// instead of reading them.
var RecordOldPipeline = os.Getenv("SPEC_RECORD_OLD_PIPELINE") != ""

// WriteOldPipeline replaces the results of a test in OldPipelineFile.
func WriteOldPipeline(t *testing.T, test string, cases map[string]any) {
	all := map[string]map[string]any{}
	if buf, err := os.ReadFile(OldPipelineFile); err == nil {
		require.NoError(t, json.Unmarshal(buf, &all))
	}
	all[test] = cases
	buf, err := json.MarshalIndent(all, "", " ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(OldPipelineFile, append(buf, '\n'), 0o644))
}
