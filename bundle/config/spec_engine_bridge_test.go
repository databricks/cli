package config_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// valueLocations are the locations of every value of v, by the text of its path.
func valueLocations(t *testing.T, v dyn.Value) (map[string][]diag.Location, map[string]*structpath.PathNode) {
	out := map[string][]diag.Location{}
	paths := map[string]*structpath.PathNode{}
	_, err := dyn.Walk(v, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		node := dyn.ToStructPath(p)
		out[node.String()] = v.Locations()
		paths[node.String()] = node
		return v, nil
	})
	require.NoError(t, err)
	return out, paths
}

// withoutNulls is the JSON value of text without the members that are null: the conversion to the
// typed configuration drops a scalar written as null, as it does for a file.
func withoutNulls(t *testing.T, text []byte) any {
	var v any
	require.NoError(t, json.Unmarshal(text, &v))
	return dropNulls(v)
}

func dropNulls(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			if e == nil {
				delete(v, k)
			} else {
				v[k] = dropNulls(e)
			}
		}
	case []any:
		for i, e := range v {
			v[i] = dropNulls(e)
		}
	}
	return v
}

// withoutZeroObjects is the JSON value of text without the objects that hold only zero values.
func withoutZeroObjects(t *testing.T, text []byte) any {
	var v any
	require.NoError(t, json.Unmarshal(text, &v))
	v, _ = dropZeroObjects(v)
	return v
}

// dropZeroObjects returns v without such objects and whether v itself is a zero value.
func dropZeroObjects(v any) (any, bool) {
	switch v := v.(type) {
	case map[string]any:
		zero := true
		for k, e := range v {
			e, z := dropZeroObjects(e)
			if _, isObject := e.(map[string]any); isObject && z {
				delete(v, k)
				continue
			}
			v[k] = e
			zero = zero && z
		}
		return v, zero
	case []any:
		for i, e := range v {
			v[i], _ = dropZeroObjects(e)
		}
		return v, len(v) == 0
	case string:
		return v, v == ""
	case float64:
		return v, v == 0
	case bool:
		return v, !v
	}
	return v, v == nil
}

// The bridge gives the code after the engine the dynamic value it reads: converted to the typed
// configuration it is the engine's tree, it prints as the engine's encoder does, and every value
// is at the places the engine's meta has for it.
func TestSetSpecEngineResultRoundTrip(t *testing.T) {
	testdata := filepath.Join("..", "spec", "testdata")
	user := &iam.User{UserName: "steve@example.test", DisplayName: "Steve", Id: "1"}
	entries, err := os.ReadDir(testdata)
	require.NoError(t, err)
	for _, e := range entries {
		dir := filepath.Join(testdata, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "databricks.yml")); err != nil {
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			ctx := logdiag.InitContext(cmdio.MockDiscard(t.Context()))
			logdiag.SetCollect(ctx, true)
			se, _ := engine.Open(ctx, dir, engine.OpenInputs{})
			se.Select(engine.SelectInputs{})
			se.Init(engine.InitInputs{Command: "validate", Host: "https://acme.test", User: user})

			res := se.Result()
			meta := res.Meta
			wantOutput, err := engine.AppendJSON(nil, res.Config, meta, false)
			require.NoError(t, err)
			b := &bundle.Bundle{BundleRootPath: dir}
			require.NoError(t, b.Config.SetSpecEngineResult(wantOutput, meta.Locate))

			gotOutput, err := json.Marshal(b.Config.Value().AsAny())
			require.NoError(t, err)
			assert.Equal(t, withoutNulls(t, wantOutput), withoutNulls(t, gotOutput))

			// A key written with a null is listed in ForceSendFields by the conversion from the
			// dynamic value (as the old loader does) and not by the engine, so the typed trees of
			// such a bundle print differently. A block that is one pending reference is a nil
			// pointer in the engine's tree and a pointer to an empty struct after the conversion.
			if !bytes.Contains(wantOutput, []byte(":null")) {
				wantTyped, err := json.Marshal(res.Config)
				require.NoError(t, err)
				gotTyped, err := json.Marshal(&b.Config)
				require.NoError(t, err)
				assert.Equal(t, withoutZeroObjects(t, wantTyped), withoutZeroObjects(t, gotTyped))
			}

			// A mutator converts the dynamic value to the typed tree and back: nothing is lost.
			before, paths := valueLocations(t, b.Config.Value())
			bundle.ApplyFuncContext(ctx, b, func(context.Context, *bundle.Bundle) {})
			after, err := json.Marshal(b.Config.Value().AsAny())
			require.NoError(t, err)
			assert.JSONEq(t, string(gotOutput), string(after))
			after2, _ := valueLocations(t, b.Config.Value())
			assert.Equal(t, before, after2)

			for path, locations := range before {
				assert.Equal(t, meta.Locate(paths[path]), locations, path)
				assert.Equal(t, locations, b.Config.GetLocationsOf(paths[path]), path)
			}
		})
	}
}

// The bridge keeps the file of a location as the engine gives it. The engine names a file as the
// old loader does, with the separators of the machine it runs on; the names below are those of a
// Windows and of a Unix machine, so the test does not depend on where it runs.
func TestSetSpecEngineResultKeepsFileNames(t *testing.T) {
	for _, file := range []string{
		`C:\Users\steve\bundle\databricks.yml`,
		`C:/Users/steve/bundle/databricks.yml`,
		`/home/steve/bundle/databricks.yml`,
		`resources\a.yml`,
	} {
		var b bundle.Bundle
		locate := func(path *structpath.PathNode) []diag.Location {
			if path.String() != "bundle.name" {
				return nil
			}
			return []diag.Location{{File: file, Line: 2, Column: 9}}
		}
		require.NoError(t, b.Config.SetSpecEngineResult([]byte(`{"bundle": {"name": "x"}}`), locate))
		assert.Equal(t, "x", b.Config.Bundle.Name)
		assert.Equal(t, []diag.Location{{File: file, Line: 2, Column: 9}}, b.Config.GetLocations("bundle.name"))
	}
}
