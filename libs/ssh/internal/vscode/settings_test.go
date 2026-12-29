package vscode

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/ssh/internal/fileutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tailscale/hujson"
)

func parseTestValue(t *testing.T, jsonStr string) hujson.Value {
	t.Helper()
	v, err := hujson.Parse([]byte(jsonStr))
	require.NoError(t, err)
	return v
}

func findString(t *testing.T, v hujson.Value, ptr string) (string, bool) {
	t.Helper()
	found := v.Find(ptr)
	if found == nil {
		return "", false
	}
	var s string
	if err := json.Unmarshal(found.Pack(), &s); err != nil {
		return "", false
	}
	return s, true
}

func findStringSlice(t *testing.T, v hujson.Value, ptr string) []string {
	t.Helper()
	found := v.Find(ptr)
	if found == nil {
		return nil
	}
	var ss []string
	if err := json.Unmarshal(found.Pack(), &ss); err != nil {
		return nil
	}
	return ss
}

func TestGetDefaultSettingsPath_VSCode_Linux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Skipping Linux-specific test")
	}

	ctx := t.Context()
	ctx = env.Set(ctx, "HOME", "/home/testuser")

	path, err := getDefaultSettingsPath(ctx, VSCodeOption)
	require.NoError(t, err)
	assert.Equal(t, "/home/testuser/.config/Code/User/settings.json", path)
}

func TestGetDefaultSettingsPath_Cursor_Linux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Skipping Linux-specific test")
	}

	ctx := t.Context()
	ctx = env.Set(ctx, "HOME", "/home/testuser")

	path, err := getDefaultSettingsPath(ctx, CursorOption)
	require.NoError(t, err)
	assert.Equal(t, "/home/testuser/.config/Cursor/User/settings.json", path)
}

func TestGetDefaultSettingsPath_VSCode_Darwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Skipping Darwin-specific test")
	}

	ctx := t.Context()
	ctx = env.Set(ctx, "HOME", "/Users/testuser")

	path, err := getDefaultSettingsPath(ctx, VSCodeOption)
	require.NoError(t, err)
	assert.Equal(t, "/Users/testuser/Library/Application Support/Code/User/settings.json", path)
}

func TestGetDefaultSettingsPath_Cursor_Darwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Skipping Darwin-specific test")
	}

	ctx := t.Context()
	ctx = env.Set(ctx, "HOME", "/Users/testuser")

	path, err := getDefaultSettingsPath(ctx, CursorOption)
	require.NoError(t, err)
	assert.Equal(t, "/Users/testuser/Library/Application Support/Cursor/User/settings.json", path)
}

func TestGetDefaultSettingsPath_VSCode_Windows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Skipping Windows-specific test")
	}

	ctx := t.Context()
	ctx = env.Set(ctx, "APPDATA", `C:\Users\testuser\AppData\Roaming`)

	path, err := getDefaultSettingsPath(ctx, VSCodeOption)
	require.NoError(t, err)
	assert.Equal(t, `C:\Users\testuser\AppData\Roaming\Code\User\settings.json`, path)
}

func TestGetDefaultSettingsPath_Cursor_Windows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Skipping Windows-specific test")
	}

	ctx := t.Context()
	ctx = env.Set(ctx, "APPDATA", `C:\Users\testuser\AppData\Roaming`)

	path, err := getDefaultSettingsPath(ctx, CursorOption)
	require.NoError(t, err)
	assert.Equal(t, `C:\Users\testuser\AppData\Roaming\Cursor\User\settings.json`, path)
}

func TestLoadSettings_Valid(t *testing.T) {
	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "settings.json")

	settingsData := `{
		"editor.fontSize": 14,
		"remote.SSH.serverPickPortsFromRange": {
			"test-conn": "29500-29505"
		}
	}`
	err := os.WriteFile(settingsPath, []byte(settingsData), 0o600)
	require.NoError(t, err)

	settings, err := loadSettings(settingsPath)
	require.NoError(t, err)
	assert.NotNil(t, settings.Find("/editor.fontSize"))
	assert.NotNil(t, settings.Find("/remote.SSH.serverPickPortsFromRange"))
}

func TestLoadSettings_Invalid(t *testing.T) {
	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "settings.json")

	err := os.WriteFile(settingsPath, []byte("invalid json {"), 0o600)
	require.NoError(t, err)

	_, err = loadSettings(settingsPath)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse settings JSON")
}

func TestLoadSettings_WithComments(t *testing.T) {
	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "settings.json")

	// JSONC format with comments and trailing commas (typical VS Code settings)
	settingsData := `{
		// Editor settings
		"editor.fontSize": 14,
		/* Connection settings */
		"remote.SSH.serverPickPortsFromRange": {
			"test-conn": "29500-29505" // Port range for SSH
		},
		"remote.SSH.remotePlatform": {
			"test-conn": "linux", // trailing comma
		}
	}`
	err := os.WriteFile(settingsPath, []byte(settingsData), 0o600)
	require.NoError(t, err)

	settings, err := loadSettings(settingsPath)
	require.NoError(t, err)
	assert.NotNil(t, settings.Find("/editor.fontSize"))
	assert.NotNil(t, settings.Find("/remote.SSH.serverPickPortsFromRange"))

	val, ok := findString(t, settings, jsonPtr(serverPickPortsKey, "test-conn"))
	assert.True(t, ok)
	assert.Equal(t, "29500-29505", val)
}

func TestLoadSettings_NotExists(t *testing.T) {
	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "nonexistent.json")

	_, err := loadSettings(settingsPath)
	assert.Error(t, err)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestValidateSettings_Complete(t *testing.T) {
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"test-conn": "29500-29505"},
		"remote.SSH.remotePlatform": {"test-conn": "linux"},
		"remote.SSH.remoteServerListenOnSocket": true,
		"remote.SSH.defaultExtensions": ["ms-python.python", "ms-toolsai.jupyter", "databricks.databricks"]
	}`)

	missing := validateSettings(v, "test-conn", VSCodeOption)
	assert.True(t, missing.isEmpty())
}

func TestValidateSettings_Missing(t *testing.T) {
	v := parseTestValue(t, `{}`)

	missing := validateSettings(v, "test-conn", VSCodeOption)
	assert.False(t, missing.isEmpty())
	assert.True(t, missing.portRange)
	assert.True(t, missing.platform)
	assert.Equal(t, []string{"ms-python.python", "ms-toolsai.jupyter", "databricks.databricks"}, missing.extensions)
}

func TestValidateSettings_IncorrectValues(t *testing.T) {
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"test-conn": "5000-5005"},
		"remote.SSH.remotePlatform": {"test-conn": "windows"},
		"remote.SSH.defaultExtensions": ["ms-python.python"]
	}`)

	missing := validateSettings(v, "test-conn", VSCodeOption)
	assert.False(t, missing.isEmpty())
	assert.True(t, missing.portRange)
	assert.True(t, missing.platform)
	assert.Equal(t, []string{"ms-toolsai.jupyter", "databricks.databricks"}, missing.extensions)
}

func TestValidateSettings_DuplicateExtensionsNotReported(t *testing.T) {
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"test-conn": "29500-29505"},
		"remote.SSH.remotePlatform": {"test-conn": "linux"},
		"remote.SSH.remoteServerListenOnSocket": true,
		"remote.SSH.defaultExtensions": ["ms-python.python", "ms-python.python", "ms-toolsai.jupyter", "databricks.databricks"]
	}`)

	missing := validateSettings(v, "test-conn", VSCodeOption)
	assert.True(t, missing.isEmpty())
}

func TestValidateSettings_CursorExcludesRemappedExtensions(t *testing.T) {
	// Cursor's marketplace remaps ms-python.python -> anysphere.python, which hangs
	// the remote auto-install (DECO-27339). For Cursor we only seed the Databricks
	// extension, so an empty settings file should report just that as missing.
	v := parseTestValue(t, `{}`)

	missing := validateSettings(v, "test-conn", CursorOption)
	assert.Equal(t, []string{"databricks.databricks"}, missing.extensions)
}

func TestValidateSettings_CursorComplete(t *testing.T) {
	// For Cursor, having only the Databricks extension seeded is sufficient.
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"test-conn": "29500-29505"},
		"remote.SSH.remotePlatform": {"test-conn": "linux"},
		"remote.SSH.remoteServerListenOnSocket": true,
		"remote.SSH.defaultExtensions": ["databricks.databricks"]
	}`)

	missing := validateSettings(v, "test-conn", CursorOption)
	assert.True(t, missing.isEmpty())
}

func TestValidateSettings_MissingConnection(t *testing.T) {
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"other-conn": "29500-29505"},
		"remote.SSH.remotePlatform": {"other-conn": "linux"},
		"remote.SSH.defaultExtensions": ["ms-python.python", "ms-toolsai.jupyter", "databricks.databricks"]
	}`)

	// Validating for a different connection should show port and platform as missing
	missing := validateSettings(v, "test-conn", VSCodeOption)
	assert.False(t, missing.isEmpty())
	assert.True(t, missing.portRange)
	assert.True(t, missing.platform)
	assert.Empty(t, missing.extensions) // Extensions are global, so they're present
}

func TestUpdateSettings_PreserveExistingConnections(t *testing.T) {
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {
			"conn-a": "5000-5005",
			"conn-b": "6000-6005"
		},
		"remote.SSH.remotePlatform": {
			"conn-a": "linux",
			"conn-b": "darwin"
		},
		"remote.SSH.defaultExtensions": ["other.extension"]
	}`)

	missing := &missingSettings{
		portRange:  true,
		platform:   true,
		extensions: []string{"ms-python.python", "ms-toolsai.jupyter", "databricks.databricks"},
	}

	err := updateSettings(&v, "conn-c", missing)
	require.NoError(t, err)

	// Check that new connection was added
	val, ok := findString(t, v, jsonPtr(serverPickPortsKey, "conn-c"))
	assert.True(t, ok)
	assert.Equal(t, "29500-29505", val)

	val, ok = findString(t, v, jsonPtr(remotePlatformKey, "conn-c"))
	assert.True(t, ok)
	assert.Equal(t, "linux", val)

	// Check that existing connections were preserved
	val, ok = findString(t, v, jsonPtr(serverPickPortsKey, "conn-a"))
	assert.True(t, ok)
	assert.Equal(t, "5000-5005", val)

	val, ok = findString(t, v, jsonPtr(serverPickPortsKey, "conn-b"))
	assert.True(t, ok)
	assert.Equal(t, "6000-6005", val)

	val, ok = findString(t, v, jsonPtr(remotePlatformKey, "conn-a"))
	assert.True(t, ok)
	assert.Equal(t, "linux", val)

	val, ok = findString(t, v, jsonPtr(remotePlatformKey, "conn-b"))
	assert.True(t, ok)
	assert.Equal(t, "darwin", val)

	// Check that extensions were merged
	exts := findStringSlice(t, v, jsonPtr(defaultExtensionsKey))
	assert.Len(t, exts, 4)
	assert.Contains(t, exts, "other.extension")
	assert.Contains(t, exts, "ms-python.python")
	assert.Contains(t, exts, "ms-toolsai.jupyter")
	assert.Contains(t, exts, "databricks.databricks")
}

func TestUpdateSettings_NewConnection(t *testing.T) {
	v := parseTestValue(t, `{}`)

	missing := &missingSettings{
		portRange:  true,
		platform:   true,
		extensions: []string{"ms-python.python", "ms-toolsai.jupyter", "databricks.databricks"},
	}

	err := updateSettings(&v, "new-conn", missing)
	require.NoError(t, err)

	val, ok := findString(t, v, jsonPtr(serverPickPortsKey, "new-conn"))
	assert.True(t, ok)
	assert.Equal(t, "29500-29505", val)

	val, ok = findString(t, v, jsonPtr(remotePlatformKey, "new-conn"))
	assert.True(t, ok)
	assert.Equal(t, "linux", val)

	exts := findStringSlice(t, v, jsonPtr(defaultExtensionsKey))
	assert.Len(t, exts, 3)
	assert.Contains(t, exts, "ms-python.python")
	assert.Contains(t, exts, "ms-toolsai.jupyter")
	assert.Contains(t, exts, "databricks.databricks")
}

func TestUpdateSettings_GlobalExtensions(t *testing.T) {
	// Verify that extensions are global, not per-connection
	v := parseTestValue(t, `{
		"remote.SSH.defaultExtensions": ["ms-python.python"]
	}`)

	missing := &missingSettings{
		extensions: []string{"ms-toolsai.jupyter"},
	}

	err := updateSettings(&v, "conn-a", missing)
	require.NoError(t, err)

	exts := findStringSlice(t, v, jsonPtr(defaultExtensionsKey))
	assert.Len(t, exts, 2)
	assert.Contains(t, exts, "ms-python.python")
	assert.Contains(t, exts, "ms-toolsai.jupyter")

	// Update for another connection should use the same global array
	missing2 := &missingSettings{
		extensions: []string{"another.extension"},
	}

	err = updateSettings(&v, "conn-b", missing2)
	require.NoError(t, err)

	exts = findStringSlice(t, v, jsonPtr(defaultExtensionsKey))
	assert.Len(t, exts, 3)
	assert.Contains(t, exts, "ms-python.python")
	assert.Contains(t, exts, "ms-toolsai.jupyter")
	assert.Contains(t, exts, "another.extension")
}

func TestUpdateSettings_MergeExtensions(t *testing.T) {
	v := parseTestValue(t, `{
		"remote.SSH.defaultExtensions": ["existing.extension", "ms-python.python"]
	}`)

	missing := &missingSettings{
		extensions: []string{"ms-toolsai.jupyter"}, // ms-python.python already present
	}

	err := updateSettings(&v, "test-conn", missing)
	require.NoError(t, err)

	exts := findStringSlice(t, v, jsonPtr(defaultExtensionsKey))
	assert.Len(t, exts, 3)
	assert.Contains(t, exts, "existing.extension")
	assert.Contains(t, exts, "ms-python.python")
	assert.Contains(t, exts, "ms-toolsai.jupyter")
}

func TestValidateSettings_CursorStripsIncompatibleExtensions(t *testing.T) {
	// A user who ran an older CLI build still has the remapped extensions in their
	// Cursor settings; validateSettings must flag them for removal (DECO-27339).
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"test-conn": "29500-29505"},
		"remote.SSH.remotePlatform": {"test-conn": "linux"},
		"remote.SSH.remoteServerListenOnSocket": true,
		"remote.SSH.defaultExtensions": ["ms-python.python", "ms-toolsai.jupyter", "databricks.databricks"]
	}`)

	missing := validateSettings(v, "test-conn", CursorOption)
	assert.False(t, missing.isEmpty())
	assert.Empty(t, missing.extensions) // databricks.databricks already present
	assert.ElementsMatch(t, []string{"ms-python.python", "ms-toolsai.jupyter"}, missing.extensionsToRemove)
}

func TestValidateSettings_VSCodeKeepsAllExtensions(t *testing.T) {
	// VS Code handles these extensions fine, so nothing should be stripped.
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"test-conn": "29500-29505"},
		"remote.SSH.remotePlatform": {"test-conn": "linux"},
		"remote.SSH.remoteServerListenOnSocket": true,
		"remote.SSH.defaultExtensions": ["ms-python.python", "ms-toolsai.jupyter", "databricks.databricks"]
	}`)

	missing := validateSettings(v, "test-conn", VSCodeOption)
	assert.True(t, missing.isEmpty())
	assert.Empty(t, missing.extensionsToRemove)
}

func TestUpdateSettings_StripIncompatibleExtensions(t *testing.T) {
	v := parseTestValue(t, `{
		"remote.SSH.defaultExtensions": ["ms-python.python", "ms-toolsai.jupyter", "databricks.databricks", "other.extension"]
	}`)

	missing := &missingSettings{
		extensionsToRemove: []string{"ms-python.python", "ms-toolsai.jupyter"},
	}

	err := updateSettings(&v, "test-conn", missing)
	require.NoError(t, err)

	exts := findStringSlice(t, v, jsonPtr(defaultExtensionsKey))
	assert.ElementsMatch(t, []string{"databricks.databricks", "other.extension"}, exts)
	assert.NotContains(t, exts, "ms-python.python")
	assert.NotContains(t, exts, "ms-toolsai.jupyter")
}

func TestUpdateSettings_StripAndAddExtensions(t *testing.T) {
	// Strip the remapped entries and add the missing required one in one update.
	v := parseTestValue(t, `{
		"remote.SSH.defaultExtensions": ["ms-python.python", "ms-toolsai.jupyter"]
	}`)

	missing := &missingSettings{
		extensions:         []string{"databricks.databricks"},
		extensionsToRemove: []string{"ms-python.python", "ms-toolsai.jupyter"},
	}

	err := updateSettings(&v, "test-conn", missing)
	require.NoError(t, err)

	exts := findStringSlice(t, v, jsonPtr(defaultExtensionsKey))
	assert.Equal(t, []string{"databricks.databricks"}, exts)
}

func TestUpdateSettings_PartialUpdate(t *testing.T) {
	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"test-conn": "29500-29505"},
		"remote.SSH.remotePlatform": {"other-conn": "linux"},
		"remote.SSH.defaultExtensions": ["ms-python.python", "ms-toolsai.jupyter"]
	}`)

	missing := &missingSettings{
		portRange:  false, // Already set
		platform:   true,  // Needs update
		extensions: nil,   // Already present
	}

	err := updateSettings(&v, "test-conn", missing)
	require.NoError(t, err)

	// Port range should not be modified
	val, ok := findString(t, v, jsonPtr(serverPickPortsKey, "test-conn"))
	assert.True(t, ok)
	assert.Equal(t, "29500-29505", val)

	// Platform should be added for test-conn
	val, ok = findString(t, v, jsonPtr(remotePlatformKey, "test-conn"))
	assert.True(t, ok)
	assert.Equal(t, "linux", val)

	val, ok = findString(t, v, jsonPtr(remotePlatformKey, "other-conn"))
	assert.True(t, ok)
	assert.Equal(t, "linux", val) // Preserve other connection

	// Extensions should not be modified
	exts := findStringSlice(t, v, jsonPtr(defaultExtensionsKey))
	assert.Len(t, exts, 2)
}

func TestCheckAndUpdateSettings_CreatesBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("path setup differs on windows")
	}

	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	ctx, tst := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	defer tst.Done()

	settingsPath, err := getDefaultSettingsPath(ctx, "cursor")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(settingsPath), 0o755))

	// Settings file with no Databricks-required keys → triggers an update prompt.
	originalContent := []byte(`{}`)
	require.NoError(t, os.WriteFile(settingsPath, originalContent, 0o600))

	// Drain stderr (where the prompt is written) and feed "y" to stdin.
	go func() { _, _ = io.Copy(io.Discard, tst.Stderr) }()
	go func() {
		_, _ = tst.Stdin.WriteString("y\n")
		_ = tst.Stdin.Flush()
	}()

	err = CheckAndUpdateSettings(ctx, "cursor", "my-host", false)
	require.NoError(t, err)

	originalBakContent, err := os.ReadFile(settingsPath + fileutil.SuffixOriginalBak)
	require.NoError(t, err)
	assert.Equal(t, originalContent, originalBakContent)

	// Second update for a new connection triggers another backup into .latest.bak.
	postFirstContent, err := os.ReadFile(settingsPath)
	require.NoError(t, err)

	go func() {
		_, _ = tst.Stdin.WriteString("y\n")
		_ = tst.Stdin.Flush()
	}()

	err = CheckAndUpdateSettings(ctx, "cursor", "my-host-2", false)
	require.NoError(t, err)

	latestBakContent, err := os.ReadFile(settingsPath + fileutil.SuffixLatestBak)
	require.NoError(t, err)
	assert.Equal(t, postFirstContent, latestBakContent)

	// .original.bak must still hold the very first snapshot.
	originalBakContent2, err := os.ReadFile(settingsPath + fileutil.SuffixOriginalBak)
	require.NoError(t, err)
	assert.Equal(t, originalContent, originalBakContent2)
}

func TestCheckAndUpdateSettings_AutoApproveWithoutPromptSupport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("path setup differs on windows")
	}

	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	// Default test context has PromptSupported=false; --auto-approve must still apply updates.
	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())

	settingsPath, err := getDefaultSettingsPath(ctx, "cursor")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(settingsPath), 0o755))
	require.NoError(t, os.WriteFile(settingsPath, []byte(`{}`), 0o600))

	err = CheckAndUpdateSettings(ctx, "cursor", "my-host", true)
	require.NoError(t, err)

	updated, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	assert.Contains(t, string(updated), "my-host")
	assert.Contains(t, string(updated), "29500-29505")
}

func TestCheckAndUpdateSettings_AutoApproveCreatesMissingFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("path setup differs on windows")
	}

	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())

	settingsPath, err := getDefaultSettingsPath(ctx, "cursor")
	require.NoError(t, err)

	err = CheckAndUpdateSettings(ctx, "cursor", "my-host", true)
	require.NoError(t, err)

	created, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	assert.Contains(t, string(created), "my-host")
}

func TestSaveSettings_Formatting(t *testing.T) {
	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "settings.json")

	v := parseTestValue(t, `{
		"remote.SSH.serverPickPortsFromRange": {"test-conn": "29500-29505"},
		"editor.fontSize": 14
	}`)

	err := saveSettings(settingsPath, &v)
	require.NoError(t, err)

	content, err := os.ReadFile(settingsPath)
	require.NoError(t, err)

	// Verify it's valid JSON after standardizing
	standardized, err := hujson.Standardize(content)
	require.NoError(t, err)
	var parsed map[string]any
	err = json.Unmarshal(standardized, &parsed)
	require.NoError(t, err)

	// Verify permissions
	info, err := os.Stat(settingsPath)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestSaveSettings_PreservesComments(t *testing.T) {
	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "settings.json")

	original := `{
	// This is a comment
	"editor.fontSize": 14
}`
	err := os.WriteFile(settingsPath, []byte(original), 0o600)
	require.NoError(t, err)

	v, err := loadSettings(settingsPath)
	require.NoError(t, err)

	// Add a new setting
	missing := &missingSettings{listenOnSocket: true}
	err = updateSettings(&v, "test-conn", missing)
	require.NoError(t, err)

	err = saveSettings(settingsPath, &v)
	require.NoError(t, err)

	content, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "// This is a comment")
}

func TestMissingSettings_IsEmpty(t *testing.T) {
	empty := &missingSettings{}
	assert.True(t, empty.isEmpty())

	notEmpty := &missingSettings{portRange: true}
	assert.False(t, notEmpty.isEmpty())

	notEmpty2 := &missingSettings{extensions: []string{"ext"}}
	assert.False(t, notEmpty2.isEmpty())
}

func TestGetManualInstructions_VSCode(t *testing.T) {
	instructions := GetManualInstructions(VSCodeOption, "test-conn")

	assert.Contains(t, instructions, "VS Code")
	assert.Contains(t, instructions, "test-conn")
	assert.Contains(t, instructions, "29500-29505")
	assert.Contains(t, instructions, "linux")
	assert.Contains(t, instructions, "ms-python.python")
	assert.Contains(t, instructions, "ms-toolsai.jupyter")
	assert.Contains(t, instructions, "databricks.databricks")
	assert.Contains(t, instructions, "remote.SSH.serverPickPortsFromRange")
	assert.Contains(t, instructions, "remote.SSH.remotePlatform")
	assert.Contains(t, instructions, "remote.SSH.defaultExtensions")
}

func TestGetManualInstructions_Cursor(t *testing.T) {
	instructions := GetManualInstructions("cursor", "my-connection")

	assert.Contains(t, instructions, "Cursor")
	assert.Contains(t, instructions, "my-connection")
	assert.Contains(t, instructions, "29500-29505")
	assert.Contains(t, instructions, "linux")
	assert.Contains(t, instructions, "databricks.databricks")
	// Cursor remaps ms-python.python -> anysphere.python and hangs the remote
	// auto-install (DECO-27339), so we must NOT seed these for Cursor.
	assert.NotContains(t, instructions, "ms-python.python")
	assert.NotContains(t, instructions, "ms-toolsai.jupyter")
}

// An ended session's per-host settings go, and the rest of the file stays as the user wrote it.
func TestRemoveConnectionSettings(t *testing.T) {
	ctx := env.Set(t.Context(), env.HomeEnvVar(), t.TempDir())
	ctx = env.Set(ctx, "APPDATA", "")
	path, err := getDefaultSettingsPath(ctx, VSCodeOption)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	before := `{
  // kept
  "editor.fontSize": 14,
  "remote.SSH.serverPickPortsFromRange": {"air-ssh-ended": "29500-29505", "other": "29500-29505"},
  "remote.SSH.remotePlatform": {"air-ssh-ended": "linux"}
}`
	require.NoError(t, os.WriteFile(path, []byte(before), 0o600))

	RemoveConnectionSettings(ctx, "air-ssh-ended")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(after), "air-ssh-ended")
	assert.Contains(t, string(after), "// kept")
	assert.Contains(t, string(after), `"other": "29500-29505"`)
}

// A key whose only host was the session's goes entirely instead of staying as an empty object.
func TestRemoveConnectionSettingsDropsAnEmptiedKey(t *testing.T) {
	ctx := env.Set(t.Context(), env.HomeEnvVar(), t.TempDir())
	ctx = env.Set(ctx, "APPDATA", "")
	path, err := getDefaultSettingsPath(ctx, VSCodeOption)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(`{"remote.SSH.remotePlatform": {"air-ssh-ended": "linux"}, "editor.fontSize": 14}`), 0o600))

	RemoveConnectionSettings(ctx, "air-ssh-ended")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(after), "remote.SSH.remotePlatform")
	assert.Contains(t, string(after), `"editor.fontSize": 14`)
}
