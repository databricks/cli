package loader_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/loader"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessRootIncludesEmpty(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: ".",
	}
	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.NoError(t, diags.Error())
}

func TestProcessRootIncludesAbs(t *testing.T) {
	// remove this once equivalent tests for windows have been set up
	// or this test has been fixed for windows
	// date: 28 Nov 2022
	if runtime.GOOS == "windows" {
		t.Skip("skipping temperorilty to make windows unit tests green")
	}

	b := &bundle.Bundle{
		BundleRootPath: ".",
		Config: config.Root{
			Include: []string{
				"/tmp/*.yml",
			},
		},
	}
	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.True(t, diags.HasError())
	assert.ErrorContains(t, diags.Error(), "must be relative paths")
}

func TestProcessRootIncludesSingleGlob(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: t.TempDir(),
		Config: config.Root{
			Include: []string{
				"*.yml",
			},
		},
	}

	testutil.Touch(t, b.BundleRootPath, "databricks.yml")
	testutil.Touch(t, b.BundleRootPath, "a.yml")
	testutil.Touch(t, b.BundleRootPath, "b.yml")

	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.NoError(t, diags.Error())
	assert.Equal(t, []string{"a.yml", "b.yml"}, b.Config.Include)
}

func TestProcessRootIncludesMultiGlob(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: t.TempDir(),
		Config: config.Root{
			Include: []string{
				"a*.yml",
				"b*.yml",
			},
		},
	}

	testutil.Touch(t, b.BundleRootPath, "a1.yml")
	testutil.Touch(t, b.BundleRootPath, "b1.yml")

	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.NoError(t, diags.Error())
	assert.Equal(t, []string{"a1.yml", "b1.yml"}, b.Config.Include)
}

func TestProcessRootIncludesRemoveDups(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: t.TempDir(),
		Config: config.Root{
			Include: []string{
				"*.yml",
				"*.yml",
			},
		},
	}

	testutil.Touch(t, b.BundleRootPath, "a.yml")

	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.NoError(t, diags.Error())
	assert.Equal(t, []string{"a.yml"}, b.Config.Include)
}

// The expanded include list must be visible in both the typed and the dynamic
// configuration: merging the per-file includes reloads the typed configuration from the
// dynamic tree, so the expanded list must not be overwritten by the raw patterns.
func TestProcessRootIncludesUpdatesDynamicValue(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: t.TempDir(),
		Config: config.Root{
			Include: []string{
				"*.yml",
			},
		},
	}

	testutil.Touch(t, b.BundleRootPath, "databricks.yml")
	testutil.Touch(t, b.BundleRootPath, "a.yml")

	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.NoError(t, diags.Error())
	assert.Equal(t, []string{"a.yml"}, b.Config.Include)

	assert.Equal(t, []any{"a.yml"}, b.Config.View().Get("include").AsAny())
}

// An empty include list must stay absent from the dynamic tree: the typed field is
// omitempty, so writing [] would add an empty "include" to `bundle validate -o json`.
func TestProcessRootIncludesEmptyOmitsDynamicValue(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: t.TempDir(),
		Config: config.Root{
			Include: []string{
				"*.yml",
			},
		},
	}

	testutil.Touch(t, b.BundleRootPath, "databricks.yml")

	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.NoError(t, diags.Error())
	assert.Empty(t, b.Config.Include)
	assert.Equal(t, structvar.KindInvalid, b.Config.View().Get("include").Kind())
}

// Include sections of included files are not applied, but they are merged into the
// include list after the expanded globs.
func TestProcessRootIncludesKeepsIncludesOfIncludedFiles(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: t.TempDir(),
		Config: config.Root{
			Include: []string{
				"*.yml",
			},
		},
	}

	testutil.Touch(t, b.BundleRootPath, "databricks.yml")
	testutil.WriteFile(t, filepath.Join(b.BundleRootPath, "a.yml"), "include:\n  - c.yml\n")
	testutil.Touch(t, b.BundleRootPath, "b.yml")

	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.NoError(t, diags.Error())
	assert.Equal(t, []string{"a.yml", "b.yml", "c.yml"}, b.Config.Include)
}

func TestProcessRootIncludesNotExists(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: t.TempDir(),
		Config: config.Root{
			Include: []string{
				"notexist.yml",
			},
		},
	}
	diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
	require.True(t, diags.HasError())
	assert.ErrorContains(t, diags.Error(), "notexist.yml defined in 'include' section does not match any files")
}

func TestProcessRootIncludesGlobInRootPath(t *testing.T) {
	tests := []struct {
		name string
		root string
		diag diag.Diagnostic
	}{
		{
			name: "star",
			root: "foo/a*",
			diag: diag.Diagnostic{
				Severity: diag.Error,
				Summary:  "Bundle root path contains glob pattern characters",
				Detail:   `The path to the bundle root foo/a* contains glob pattern character "*". Please remove the character from this path to use bundle commands.`,
			},
		},
		{
			name: "question mark",
			root: "bar/?b",
			diag: diag.Diagnostic{
				Severity: diag.Error,
				Summary:  "Bundle root path contains glob pattern characters",
				Detail:   `The path to the bundle root bar/?b contains glob pattern character "?". Please remove the character from this path to use bundle commands.`,
			},
		},
		{
			name: "left bracket",
			root: "[ab",
			diag: diag.Diagnostic{
				Severity: diag.Error,
				Summary:  "Bundle root path contains glob pattern characters",
				Detail:   `The path to the bundle root [ab contains glob pattern character "[". Please remove the character from this path to use bundle commands.`,
			},
		},
		{
			name: "right bracket",
			root: "ab]/bax",
			diag: diag.Diagnostic{
				Severity: diag.Error,
				Summary:  "Bundle root path contains glob pattern characters",
				Detail:   `The path to the bundle root ab]/bax contains glob pattern character "]". Please remove the character from this path to use bundle commands.`,
			},
		},
		{
			name: "hat",
			root: "ab^bax",
			diag: diag.Diagnostic{
				Severity: diag.Error,
				Summary:  "Bundle root path contains glob pattern characters",
				Detail:   `The path to the bundle root ab^bax contains glob pattern character "^". Please remove the character from this path to use bundle commands.`,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := &bundle.Bundle{
				BundleRootPath: test.root,
			}

			diags := bundle.Apply(t.Context(), b, loader.ProcessRootIncludes())
			require.True(t, diags.HasError())
			assert.Len(t, diags, 1)
			assert.Equal(t, test.diag, diags[0])
		})
	}
}

// TestLoadDropsLocationOfMergedOutNull expects a written null that merging leaves out (a
// nil pointer, map or slice: run_as, variables, permissions) to have no location, in the
// root file and in an included one.
func TestLoadDropsLocationOfMergedOutNull(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "databricks.yml"), "bundle:\n  name: x\ninclude:\n  - b.yml\nvariables:\npermissions:\ntargets:\n  dev:\n    run_as:\n    variables:\n    permissions:\n")
	testutil.WriteFile(t, filepath.Join(dir, "b.yml"), "targets:\n  prod:\n    run_as:\n    variables:\n    permissions:\n")
	b := &bundle.Bundle{BundleRootPath: dir}
	diags := bundle.ApplySeq(t.Context(), b, loader.EntryPoint(), loader.ProcessRootIncludes())
	require.NoError(t, diags.Error())
	var paths []*structpath.PathNode
	for _, field := range []string{"variables", "permissions"} {
		paths = append(paths, structpath.NewPath(nil, field))
	}
	for _, target := range []string{"dev", "prod"} {
		assert.NotEmpty(t, b.Config.GetLocationsOfExact(structpath.NewPath(nil, "targets", target)), target)
		for _, field := range []string{"run_as", "variables", "permissions"} {
			paths = append(paths, structpath.NewPath(nil, "targets", target, field))
		}
	}
	for _, p := range paths {
		assert.Empty(t, b.Config.GetLocationsOfExact(p), p.String())
	}
}
