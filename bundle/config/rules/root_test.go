package rules

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newCurrentUserTestClient builds a workspace client the way the bundle's
// workspace client is built, with the health-checked transport that repeats a
// failing read.
func newCurrentUserTestClient(t *testing.T, host string) *databricks.WorkspaceClient {
	cfg := &sdkconfig.Config{
		Host:  host,
		Token: testserver.UserNameTokenPrefix + "test",
	}
	cfg.HTTPTransport = httptransport.HealthChecked(cfg.InsecureSkipVerify)
	httptransport.RetryReads(cfg)

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)
	return w
}

// setupCurrentUserTest returns a bundle wired to a fresh test server and the
// server, with the user cache writing to a temporary directory.
func setupCurrentUserTest(t *testing.T) (*bundle.Bundle, *testserver.Server) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	server := testserver.New(t)
	w := newCurrentUserTestClient(t, server.URL)

	root := vfs.MustNew(t.TempDir())
	b := &bundle.Bundle{BundleRoot: root, SyncRoot: root}
	b.Config.Bundle = config.Bundle{Name: "test", Target: "dev"}
	b.Config.Workspace.Host = server.URL
	b.SetWorkpaceClient(w)
	return b, server
}

func TestCurrentUserRecordsScimRead(t *testing.T) {
	b, server := setupCurrentUserTest(t)
	testserver.AddDefaultHandlers(server)

	user, err := currentUser(t.Context(), b, b.WorkspaceClient(t.Context()))
	require.NoError(t, err)
	require.NotNil(t, user)

	// The read went to the service, so the deploy measuring it starts the
	// identity/me shadow call after the lineage is attached.
	assert.True(t, b.CurrentUserReadFromSCIM)
}

func TestCurrentUserCacheHitRecordsNothing(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_ENABLED", "true")
	b, server := setupCurrentUserTest(t)
	testserver.AddDefaultHandlers(server)

	_, err := currentUser(t.Context(), b, b.WorkspaceClient(t.Context()))
	require.NoError(t, err)
	assert.True(t, b.CurrentUserReadFromSCIM)

	// A second bundle with the same fingerprint hits the cache: it records no
	// read, so there is nothing for the deploy to measure.
	b2 := &bundle.Bundle{BundleRoot: b.BundleRoot, SyncRoot: b.SyncRoot}
	b2.Config.Bundle = config.Bundle{Name: "test", Target: "dev"}
	b2.Config.Workspace.Host = b.Config.Workspace.Host
	b2.SetWorkpaceClient(b.WorkspaceClient(t.Context()))

	user, err := currentUser(t.Context(), b2, b2.WorkspaceClient(t.Context()))
	require.NoError(t, err)
	require.NotNil(t, user)

	assert.False(t, b2.CurrentUserReadFromSCIM)
}

func TestSyncMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this test is not applicable on Windows because source-linked mode works only in the Databricks Workspace")
	}

	testContext := t.Context()
	enabled := true
	disabled := false
	workspacePath := "/Workspace/user.name@company.com"

	tests := []struct {
		name            string
		ctx             context.Context
		mutateBundle    func(b *bundle.Bundle)
		initialValue    config.SyncMode
		expectedValue   config.SyncMode
		expectedWarning string
		expectedError   string
	}{
		{
			name:          "in-place, bundle in Workspace, databricks runtime",
			ctx:           dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			initialValue:  config.SyncModeInPlace,
			expectedValue: config.SyncModeInPlace,
		},
		{
			name: "in-place, bundle not in Workspace, databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.SyncRootPath = "/Users/user.name@company.com"
			},
			initialValue:    config.SyncModeInPlace,
			expectedValue:   config.SyncModeOverwrite,
			expectedWarning: "source-linked deployment is available only in the Databricks Workspace",
		},
		{
			name:            "in-place, bundle in Workspace, not databricks runtime",
			ctx:             dbr.MockRuntime(testContext, dbr.Environment{}),
			initialValue:    config.SyncModeInPlace,
			expectedValue:   config.SyncModeOverwrite,
			expectedWarning: "source-linked deployment is available only in the Databricks Workspace",
		},
		{
			name:          "overwrite, bundle in Workspace, databricks runtime",
			ctx:           dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			initialValue:  config.SyncModeOverwrite,
			expectedValue: config.SyncModeOverwrite,
		},
		{
			name:          "unset, bundle in Workspace, databricks runtime",
			ctx:           dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			initialValue:  "",
			expectedValue: "",
		},
		{
			name: "unset, dev mode true, bundle in Workspace, databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Bundle.Mode = config.Development
			},
			initialValue:  "",
			expectedValue: config.SyncModeInPlace,
		},
		{
			name: "overwrite, dev mode true, bundle in Workspace, databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Bundle.Mode = config.Development
			},
			initialValue:  config.SyncModeOverwrite,
			expectedValue: config.SyncModeOverwrite,
		},
		{
			name: "immutable, dev mode true, bundle in Workspace, databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Bundle.Mode = config.Development
			},
			initialValue:  config.SyncModeImmutable,
			expectedValue: config.SyncModeImmutable,
		},
		{
			name: "in-place, workspace.file_path is defined by user",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Workspace.FilePath = "file_path"
				b.Config.Bundle.Mode = config.Development
			},
			initialValue:    config.SyncModeInPlace,
			expectedValue:   config.SyncModeInPlace,
			expectedWarning: "file_path setting will be ignored in source-linked deployment mode",
		},
		{
			name: "in-place, apps is defined by user",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Resources.Apps = map[string]*resources.App{
					"app": {},
				}
				b.Config.Bundle.Mode = config.Development
			},
			initialValue:  config.SyncModeInPlace,
			expectedValue: config.SyncModeInPlace,
		},
		{
			name: "in-place, production mode, bundle in Workspace, databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Bundle.Mode = config.Production
			},
			initialValue:    config.SyncModeInPlace,
			expectedValue:   config.SyncModeInPlace,
			expectedWarning: "source-linked deployment in non-development mode is deprecated and will not be supported in a future release",
		},
		{
			name:          "invalid value",
			ctx:           dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			initialValue:  "inplace",
			expectedValue: "inplace",
			expectedError: `invalid value "inplace" for sync_mode (expected one of [overwrite in-place immutable])`,
		},
		{
			name: "deprecated source_linked_deployment enabled, bundle in Workspace, databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Presets.SourceLinkedDeployment = &enabled
			},
			expectedValue:   config.SyncModeInPlace,
			expectedWarning: `source_linked_deployment is deprecated, please set workspace.sync_mode to "in-place" instead`,
		},
		{
			name: "deprecated source_linked_deployment enabled, not databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Presets.SourceLinkedDeployment = &enabled
			},
			expectedValue:   config.SyncModeOverwrite,
			expectedWarning: `source_linked_deployment is deprecated, please set workspace.sync_mode to "in-place" instead`,
		},
		{
			name: "deprecated source_linked_deployment disabled, dev mode true, bundle in Workspace, databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Presets.SourceLinkedDeployment = &disabled
				b.Config.Bundle.Mode = config.Development
			},
			expectedValue:   config.SyncModeOverwrite,
			expectedWarning: `source_linked_deployment is deprecated, please set workspace.sync_mode to "overwrite" instead`,
		},
		{
			name: "deprecated immutable_folder",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Experimental = &config.Experimental{ImmutableFolder: new(true)}
			},
			expectedValue:   config.SyncModeImmutable,
			expectedWarning: `immutable_folder is deprecated, please set workspace.sync_mode to "immutable" instead`,
		},
		{
			name: "deprecated immutable_folder, dev mode true, bundle in Workspace, databricks runtime",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Experimental = &config.Experimental{ImmutableFolder: new(true)}
				b.Config.Bundle.Mode = config.Development
			},
			expectedValue:   config.SyncModeImmutable,
			expectedWarning: `immutable_folder is deprecated, please set workspace.sync_mode to "immutable" instead`,
		},
		{
			name: "deprecated immutable_folder, deprecated source_linked_deployment disabled",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Experimental = &config.Experimental{ImmutableFolder: new(true)}
				b.Config.Presets.SourceLinkedDeployment = &disabled
			},
			expectedValue:   config.SyncModeImmutable,
			expectedWarning: "source_linked_deployment is deprecated and ignored because experimental.immutable_folder is set, please remove it",
		},
		{
			name: "deprecated immutable_folder, deprecated source_linked_deployment enabled",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Experimental = &config.Experimental{ImmutableFolder: new(true)}
				b.Config.Presets.SourceLinkedDeployment = &enabled
			},
			expectedValue:   config.SyncModeImmutable,
			expectedWarning: "source_linked_deployment is deprecated and ignored because experimental.immutable_folder is set, please remove it",
		},
		{
			name: "deprecated source_linked_deployment with sync_mode",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Presets.SourceLinkedDeployment = &enabled
			},
			initialValue:    config.SyncModeOverwrite,
			expectedValue:   config.SyncModeOverwrite,
			expectedWarning: "source_linked_deployment is deprecated and ignored because workspace.sync_mode is set, please remove it",
		},
		{
			name: "deprecated immutable_folder with sync_mode",
			ctx:  dbr.MockRuntime(testContext, dbr.Environment{IsDbr: true, Version: "15.4"}),
			mutateBundle: func(b *bundle.Bundle) {
				b.Config.Experimental = &config.Experimental{ImmutableFolder: new(true)}
			},
			initialValue:    config.SyncModeOverwrite,
			expectedValue:   config.SyncModeOverwrite,
			expectedWarning: "immutable_folder is deprecated and ignored because workspace.sync_mode is set, please remove it",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &bundle.Bundle{
				SyncRootPath: workspacePath,
				Config: config.Root{
					Workspace: config.Workspace{
						SyncMode: tt.initialValue,
					},
				},
			}

			if tt.mutateBundle != nil {
				tt.mutateBundle(b)
			}

			bundletest.SetLocation(b, "workspace.sync_mode", []diag.Location{{File: "databricks.yml"}})
			bundletest.SetLocation(b, "presets.source_linked_deployment", []diag.Location{{File: "databricks.yml"}})
			bundletest.SetLocation(b, "experimental.immutable_folder", []diag.Location{{File: "databricks.yml"}})
			bundletest.SetLocation(b, "workspace.file_path", []diag.Location{{File: "databricks.yml"}})

			diags := decide(tt.ctx, b)
			if diags.HasError() && tt.expectedError == "" {
				t.Fatalf("unexpected error: %v", diags)
			}

			if tt.expectedWarning != "" {
				requireDiagnosticWithLocation(t, diags, diag.Warning, tt.expectedWarning)
			}

			if tt.expectedError != "" {
				requireDiagnosticWithLocation(t, diags, diag.Error, tt.expectedError)
			}

			require.Equal(t, tt.expectedValue, b.SyncMode())
		})
	}
}

// requireDiagnosticWithLocation requires diags to contain a diagnostic with the given severity
// and summary that points at a location.
func requireDiagnosticWithLocation(t *testing.T, diags diag.Diagnostics, severity diag.Severity, summary string) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == severity && d.Summary == summary {
			require.NotEmpty(t, d.Locations)
			return
		}
	}
	t.Fatalf("expected diagnostic %q, got %v", summary, diags)
}

func TestSyncModeDeprecatedSourceLinkedDeploymentLocations(t *testing.T) {
	enabled := true
	b := &bundle.Bundle{
		SyncRootPath: "/Workspace/user.name@company.com",
		Config: config.Root{
			Presets: config.Presets{
				SourceLinkedDeployment: &enabled,
			},
		},
	}
	bundletest.SetLocation(b, "presets.source_linked_deployment", []diag.Location{{File: "databricks.yml", Line: 5}})

	diags := decide(dbr.MockRuntime(t.Context(), dbr.Environment{}), b)
	require.Len(t, diags, 2)

	// The in-place warning points at the deprecated setting that enabled it.
	assert.Equal(t, "source-linked deployment is available only in the Databricks Workspace", diags[1].Summary)
	assert.Equal(t, "presets.source_linked_deployment", diags[1].Paths[0].String())
	assert.Equal(t, []diag.Location{{File: "databricks.yml", Line: 5}}, diags[1].Locations)
}

// decide applies the sync mode rules to b in the order of the generated code: the checks of the
// deprecated settings and of the value, the decision, then the check of file_path, each check's
// diagnostics at its field.
func decide(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var immutableFolder *bool
	if b.Config.Experimental != nil {
		immutableFolder = b.Config.Experimental.ImmutableFolder
	}
	r, w, sourceLinked := &b.Config, b.Config.Workspace, b.Config.Presets.SourceLinkedDeployment
	at := func(path string, d diag.Diagnostics) diag.Diagnostics {
		return placeAt(r, structpath.MustParsePath(path), d)
	}
	// The checks run on a field that is set, as the generated code calls them.
	var diags diag.Diagnostics
	if immutableFolder != nil {
		diags = at("experimental.immutable_folder", checkImmutableFolderDeprecated(*immutableFolder, w.SyncMode, sourceLinked))
	}
	if sourceLinked != nil {
		diags = diags.Extend(at("presets.source_linked_deployment", checkSourceLinkedDeploymentDeprecated(sourceLinked, w.SyncMode, immutableFolder)))
	}
	diags = diags.Extend(at("workspace.sync_mode", checkSyncMode(w.SyncMode)))
	if diags.HasError() {
		return diags
	}
	d, choiceDiags := syncModeChoice(ctx, w.SyncMode, immutableFolder, sourceLinked, b.Config.Bundle.Mode, b.SyncRootPath)
	diags = diags.Extend(located(r, choiceDiags))
	if w.FilePath != "" {
		diags = diags.Extend(at("workspace.file_path", checkFilePathIgnored(w.FilePath, d, immutableFolder, sourceLinked)))
	}
	b.Config.Workspace.SyncMode = d.mode
	return diags
}

func TestWithWorkspacePrefix(t *testing.T) {
	for path, expected := range map[string]string{
		"/Users/test":                 "/Workspace/Users/test",
		"/Shared/test":                "/Workspace/Shared/test",
		"/Workspace/Users/test":       "/Workspace/Users/test",
		"/Volumes/Users/test":         "/Volumes/Users/test",
		"~/test":                      "~/test",
		"${workspace.file_path}/test": "${workspace.file_path}/test",
		// Only a path below /Workspace keeps its prefix.
		"/Workspace": "/Workspace/Workspace",
	} {
		assert.Equal(t, expected, withWorkspacePrefix(path), path)
	}
}

func TestRootPathIsNameTargetScoped(t *testing.T) {
	for root, scoped := range map[string]bool{
		"": true, // defaulted
		"~/.bundle/${bundle.name}/${bundle.target}":         true,
		"/Workspace/Shared/${bundle.name}/${bundle.target}": true,
		"~/.bundle/${bundle.name}/${bundle.target}/":        true,
		// Already-resolved segments are indistinguishable from a literal path that
		// happens to match, so they do not count.
		"~/.bundle/test/dev":                              false,
		"~/.bundle/${bundle.target}":                      false,
		"~/.bundle/${bundle.name}":                        false,
		"~/.bundle/${bundle.name}/${bundle.target}/inner": false,
		"/Workspace/Shared/some/path":                     false,
	} {
		assert.Equal(t, scoped, rootPathIsNameTargetScoped(root), root)
	}
}

// The sync patterns are relative to the bundle root, from the file each one is defined in.
// Acceptance tests cover the sync paths and the patterns of the bundle root only.
func TestSyncPatternsAreRelativeToTheFileTheyAreDefinedIn(t *testing.T) {
	// The locations are set on values the configuration has.
	b := &bundle.Bundle{Config: config.Root{Sync: config.Sync{
		Include: []string{"foo", "bar"},
		Exclude: []string{"baz", "qux"},
	}}}
	bundletest.SetLocation(b, "sync.include[0]", []diag.Location{{File: "./file.yml"}})
	bundletest.SetLocation(b, "sync.include[1]", []diag.Location{{File: "./a/file.yml"}})
	bundletest.SetLocation(b, "sync.exclude[0]", []diag.Location{{File: "./a/b/file.yml"}})
	bundletest.SetLocation(b, "sync.exclude[1]", []diag.Location{{File: "./a/b/c/file.yml"}})

	include, diags := bundleRelativeInclude([]string{"foo", "bar"}, b.Config, ".")
	require.Empty(t, diags)
	assert.Equal(t, []string{"foo", "a/bar"}, include)

	exclude, diags := bundleRelativeExclude([]string{"baz", "qux"}, b.Config, ".")
	require.Empty(t, diags)
	assert.Equal(t, []string{"a/b/baz", "a/b/c/qux"}, exclude)
}

// The sync root is the innermost common ancestor of all sync paths, so a higher one of several
// escaping paths wins. Acceptance tests have a single escaping path.
func TestSyncRootIsTheInnermostCommonAncestorOfAllSyncPaths(t *testing.T) {
	paths := []string{"foo", "../common", "bar", "../../baz"}
	root, diags := syncRootOf(paths, config.Root{}, "/tmp/some/bundle/root")
	require.Empty(t, diags)
	assert.Equal(t, filepath.FromSlash("/tmp/some"), root.path)

	relative := rewriteSyncPaths(paths, root)
	assert.Equal(t, []string{
		filepath.FromSlash("bundle/root/foo"),
		filepath.FromSlash("bundle/common"),
		filepath.FromSlash("bundle/root/bar"),
		filepath.FromSlash("baz"),
	}, relative)
}

func TestSyncRootEdgeCases(t *testing.T) {
	tcases := []struct {
		name string
		root string
		path string
		out  string
	}{
		{name: "cleaned", root: "/tmp/some/../dir", path: "sub", out: "/tmp/dir"},
		// Climbing past the top of the filesystem stops at its root.
		{name: "filesystem root", root: "/tmp", path: "../common", out: "/"},
		{name: "relative bundle root", root: "foo/bar", path: "../common", out: "foo"},
	}
	for _, tcase := range tcases {
		t.Run(tcase.name, func(t *testing.T) {
			root, diags := syncRootOf([]string{tcase.path}, config.Root{}, tcase.root)
			require.Empty(t, diags)
			assert.Equal(t, filepath.FromSlash(tcase.out), filepath.FromSlash(root.path))
		})
	}
}

// A sync path that climbs above the filesystem root is an error at the path's location.
func TestSyncPathOutsideTheFilesystemIsAnError(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{Sync: config.Sync{
		Paths: []string{"../../../../error", "../../../thisworks", "../../../../../error"},
	}}}
	file := "/tmp/some/dir/databricks.yml"
	bundletest.SetLocation(b, "sync.paths[0]", []diag.Location{{File: file}})
	bundletest.SetLocation(b, "sync.paths[1]", []diag.Location{{File: file}})
	bundletest.SetLocation(b, "sync.paths[2]", []diag.Location{{File: file}})

	_, diags := syncRootOf([]string{"../../../../error", "../../../thisworks", "../../../../../error"}, b.Config, "/tmp/some/dir")
	require.Len(t, diags, 2)
	assert.Equal(t, `invalid sync path "../../../../error"`, diags[0].Summary)
	assert.Equal(t, "/tmp/some/dir/databricks.yml:0:0", diags[0].Locations[0].String())
	assert.Equal(t, "sync.paths[0]", diags[0].Paths[0].String())
	assert.Equal(t, `invalid sync path "../../../../../error"`, diags[1].Summary)
	assert.Equal(t, "/tmp/some/dir/databricks.yml:0:0", diags[1].Locations[0].String())
	assert.Equal(t, "sync.paths[2]", diags[1].Paths[0].String())
}

// The diagnostics of a stage come in the order of their paths, then those at no path; those at the
// same path, or at none, keep their order.
func TestSortDiagnostics(t *testing.T) {
	at := func(key string) []*structpath.PathNode {
		return []*structpath.PathNode{structpath.NewPath(nil, "resources", "jobs", key)}
	}
	diags := diag.Diagnostics{
		{Summary: "b1", Paths: at("b")},
		{Summary: "none1"},
		{Summary: "a1", Paths: at("a")},
		{Summary: "b2", Paths: at("b")},
		{Summary: "none2"},
	}
	sortDiagnostics(diags)
	var got []string
	for _, d := range diags {
		got = append(got, d.Summary)
	}
	assert.Equal(t, []string{"a1", "b1", "b2", "none1", "none2"}, got)
}
