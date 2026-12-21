package engine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The schema checks of the engine give what Go's validate.Required, validate.Enum and
// validate.LibraryType give on the config the engine leaves, on every test bundle and on the
// acceptance bundles of those checks.
func TestSchemaChecksMatchGo(t *testing.T) {
	var dirs []string
	entries, err := os.ReadDir(filepath.Join("..", "testdata"))
	require.NoError(t, err)
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join("..", "testdata", e.Name()))
		}
	}
	for _, d := range []string{"validate/required", "validate/enum", "paths/nominal", "apps/env_empty_value", "validate/empty_resources/empty_dict", "validate/library_required_type"} {
		dirs = append(dirs, filepath.Join("..", "..", "..", "acceptance", "bundle", filepath.FromSlash(d)))
	}
	user := &iam.User{UserName: "steve@example.com", DisplayName: "Steve", Id: "1"}
	checked := 0
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "databricks.yml")); err != nil {
			continue
		}
		t.Run(filepath.Base(dir), func(t *testing.T) {
			// the root of a command is absolute: the paths of the libraries are made relative to it
			dir, err := filepath.Abs(dir)
			require.NoError(t, err)
			se, _ := engine.Open(t.Context(), dir, engine.OpenInputs{})
			se.Select(engine.SelectInputs{})
			se.Init(engine.InitInputs{Command: "validate", Host: "https://acme.test", User: user})
			if se.Failed() {
				return
			}
			got := se.Check()
			res := se.Result()
			encoded, err := engine.AppendJSON(nil, res.Config, res.Meta, false)
			require.NoError(t, err)
			b := &bundle.Bundle{BundleRootPath: dir}
			require.NoError(t, b.Config.SetSpecEngineResult(encoded, res.Meta.Locate))
			// the errors of Required are other rules of the spec
			var want diag.Diagnostics
			for _, d := range bundle.Apply(t.Context(), b, validate.Required()) {
				if d.Severity == diag.Warning {
					want = append(want, d)
				}
			}
			want = append(want, bundle.Apply(t.Context(), b, validate.Enum())...)
			want = append(want, bundle.Apply(t.Context(), b, validate.LibraryType())...)
			var gotPlain diag.Diagnostics
			for _, d := range got {
				gotPlain = append(gotPlain, d.Diagnostic)
			}
			assert.Equal(t, plainDiags(want), plainDiags(gotPlain))
			checked++
		})
	}
	assert.Positive(t, checked)
}

func plainDiags(ds diag.Diagnostics) []string {
	var out []string
	for _, d := range ds {
		var sb strings.Builder
		sb.WriteString(d.Summary)
		for _, p := range d.Paths {
			sb.WriteString(" @ " + p.String())
		}
		for _, l := range d.Locations {
			fmt.Fprintf(&sb, " in %s:%d:%d", filepath.Base(l.File), l.Line, l.Column)
		}
		out = append(out, sb.String())
	}
	return out
}
