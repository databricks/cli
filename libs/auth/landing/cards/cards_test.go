package cards

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/auth/landing"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogEligibility(t *testing.T) {
	tests := []struct {
		name       string
		ctx        cardContext
		wantTitles []string
	}{
		{
			name:       "all eligible when workspace, agent enabled, no genie, outside bundle",
			ctx:        cardContext{goos: "darwin", workspace: true},
			wantTitles: []string{"Run Genie Code in your terminal", "Manage jobs and pipelines as code", "Build and preview apps locally"},
		},
		{
			name:       "non-workspace login excludes all cards",
			ctx:        cardContext{goos: "darwin", workspace: false},
			wantTitles: nil,
		},
		{
			name:       "inside bundle excludes Bundles",
			ctx:        cardContext{goos: "darwin", workspace: true, inBundle: true},
			wantTitles: []string{"Run Genie Code in your terminal", "Build and preview apps locally"},
		},
		{
			name:       "genie installed excludes Genie",
			ctx:        cardContext{goos: "darwin", workspace: true, hasGenie: true},
			wantTitles: []string{"Manage jobs and pipelines as code", "Build and preview apps locally"},
		},
		{
			name:       "genie installed and inside bundle leaves only Apps",
			ctx:        cardContext{goos: "darwin", workspace: true, hasGenie: true, inBundle: true},
			wantTitles: []string{"Build and preview apps locally"},
		},
		{
			name:       "agent disabled excludes Genie",
			ctx:        cardContext{goos: "darwin", workspace: true, agentDisabled: true},
			wantTitles: []string{"Manage jobs and pipelines as code", "Build and preview apps locally"},
		},
		{
			name:       "agent disabled and inside bundle leaves only Apps",
			ctx:        cardContext{goos: "darwin", workspace: true, agentDisabled: true, inBundle: true},
			wantTitles: []string{"Build and preview apps locally"},
		},
		{
			name:       "agent disabled and genie installed excludes Genie",
			ctx:        cardContext{goos: "darwin", workspace: true, agentDisabled: true, hasGenie: true},
			wantTitles: []string{"Manage jobs and pipelines as code", "Build and preview apps locally"},
		},
		{
			name:       "all constraints active leaves only Apps",
			ctx:        cardContext{goos: "darwin", workspace: true, agentDisabled: true, hasGenie: true, inBundle: true},
			wantTitles: []string{"Build and preview apps locally"},
		},
		{
			name:       "unquotable Windows profile excludes profile-bearing cards",
			ctx:        cardContext{goos: "windows", workspace: true, profile: "prod$eu"},
			wantTitles: []string{"Run Genie Code in your terminal"},
		},
		{
			name:       "unquotable Windows profile with genie installed leaves no eligible cards",
			ctx:        cardContext{goos: "windows", workspace: true, profile: "prod$eu", hasGenie: true},
			wantTitles: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.wantTitles) == 0 {
				assert.Nil(t, selectFrom(catalog, tc.ctx, func(int) int {
					t.Fatal("pick should not be called when no cards are eligible")
					return 0
				}))
				return
			}
			var gotTitles []string
			for i := range tc.wantTitles {
				card := selectFrom(catalog, tc.ctx, func(n int) int {
					require.Equal(t, len(tc.wantTitles), n)
					return i
				})
				require.NotNil(t, card)
				gotTitles = append(gotTitles, card.Title)
				assertCardAssetsValid(t, card)
			}
			assert.Equal(t, tc.wantTitles, gotTitles)
		})
	}
}

func TestSelect_NonWorkspaceReturnsNil(t *testing.T) {
	assert.Nil(t, Select(t.Context(), Options{Profile: "acct", Workspace: false}))
}

func TestSelect_RespectsAgentFeaturesDisabled(t *testing.T) {
	ctx := env.Set(t.Context(), skills.AgentFeaturesDisabledEnv, "1")
	c := probeContext(ctx, Options{Profile: "dev", Workspace: true})
	assert.True(t, c.agentDisabled)
	assert.False(t, genieCodeEntry.eligible(c))
}

func TestGenieCode_SelectsOSCommand(t *testing.T) {
	unixCard := genieCode(cardContext{goos: "linux", workspace: true})
	assert.Equal(t, "$", unixCard.Command.Prompt)
	assert.Contains(t, unixCard.Command.Text, "install.sh | bash")

	winCard := genieCode(cardContext{goos: "windows", workspace: true})
	assert.Equal(t, "PS>", winCard.Command.Prompt)
	assert.Contains(t, winCard.Command.Text, "install.ps1 | iex")
}

func TestProfileQuotingAndPrompt(t *testing.T) {
	tests := []struct {
		name           string
		goos           string
		profile        string
		wantPrompt     string
		wantBundleCmd  string
		wantBundleNote string
		wantAppsCmd    string
	}{
		{
			name:           "empty profile omits flag",
			goos:           "darwin",
			profile:        "",
			wantPrompt:     "$",
			wantBundleCmd:  "databricks bundle init",
			wantBundleNote: "Then run `databricks bundle deploy`.",
			wantAppsCmd:    "databricks apps init",
		},
		{
			name:           "DEFAULT profile omits flag",
			goos:           "darwin",
			profile:        "DEFAULT",
			wantPrompt:     "$",
			wantBundleCmd:  "databricks bundle init",
			wantBundleNote: "Then run `databricks bundle deploy`.",
			wantAppsCmd:    "databricks apps init",
		},
		{
			name:           "simple profile unquoted",
			goos:           "darwin",
			profile:        "dev",
			wantPrompt:     "$",
			wantBundleCmd:  "databricks bundle init -p dev",
			wantBundleNote: "Then run `databricks bundle deploy -p dev`.",
			wantAppsCmd:    "databricks apps init -p dev",
		},
		{
			name:           "profile with spaces quoted for POSIX shell",
			goos:           "darwin",
			profile:        "my profile",
			wantPrompt:     "$",
			wantBundleCmd:  "databricks bundle init -p 'my profile'",
			wantBundleNote: "Then run `databricks bundle deploy -p 'my profile'`.",
			wantAppsCmd:    "databricks apps init -p 'my profile'",
		},
		{
			name:           "profile with spaces quoted for Windows with PowerShell prompt",
			goos:           "windows",
			profile:        "my profile",
			wantPrompt:     "PS>",
			wantBundleCmd:  `databricks bundle init -p "my profile"`,
			wantBundleNote: `Then run ` + "`" + `databricks bundle deploy -p "my profile"` + "`" + `.`,
			wantAppsCmd:    `databricks apps init -p "my profile"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := cardContext{goos: tc.goos, workspace: true, profile: tc.profile}
			bundleCard := bundles(c)
			assert.Equal(t, tc.wantPrompt, bundleCard.Command.Prompt)
			assert.Equal(t, tc.wantBundleCmd, bundleCard.Command.Text)
			assert.Equal(t, tc.wantBundleNote, bundleCard.Note)

			appsCard := apps(c)
			assert.Equal(t, tc.wantPrompt, appsCard.Command.Prompt)
			assert.Equal(t, tc.wantAppsCmd, appsCard.Command.Text)
		})
	}
}

func TestInBundleDir_TraversesParentsAndRespectsBundleRoot(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "my-bundle")
	sub := filepath.Join(project, "src", "jobs")
	empty := filepath.Join(root, "not-a-bundle")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	require.NoError(t, os.MkdirAll(empty, 0o755))

	ctx := env.Set(t.Context(), "DATABRICKS_BUNDLE_ROOT", "")
	t.Chdir(sub)
	assert.False(t, inBundleDir(ctx))

	// A bundle file in a parent folder is detected from subfolders.
	require.NoError(t, os.WriteFile(filepath.Join(project, "databricks.yaml"), []byte("bundle:\n  name: demo\n"), 0o600))
	assert.True(t, inBundleDir(ctx))

	// Setting DATABRICKS_BUNDLE_ROOT to a non-bundle directory does not fall
	// back to walking from cwd.
	invalidRootCtx := env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", empty)
	assert.False(t, inBundleDir(invalidRootCtx))

	// DATABRICKS_BUNDLE_ROOT is also honored from an unrelated directory.
	t.Chdir(empty)
	assert.False(t, inBundleDir(ctx))
	rootCtx := env.Set(ctx, "DATABRICKS_BUNDLE_ROOT", project)
	assert.True(t, inBundleDir(rootCtx))
}

func assertCardAssetsValid(t *testing.T, card *landing.Card) {
	t.Helper()
	require.NotNil(t, card.Icon.FS)
	raw, err := fs.ReadFile(card.Icon.FS, card.Icon.Path)
	require.NoError(t, err)
	svg := strings.TrimSpace(string(raw))
	assert.True(t, strings.HasPrefix(svg, "<svg"))
	assert.True(t, strings.HasSuffix(svg, "</svg>"))
	assert.NotEmpty(t, card.Command.Text)
	require.NotEmpty(t, card.Links)
	for _, l := range card.Links {
		assert.True(t, strings.HasPrefix(l.URL, "https://docs.databricks.com/"), "unexpected docs URL %q", l.URL)
	}
}
