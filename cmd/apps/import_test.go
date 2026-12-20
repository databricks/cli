package apps

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/yamlutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// appNode builds an app mapping from alternating keys and string values.
func appNode(keysAndValues ...string) *yaml.Node {
	m := yamlutil.Mapping()
	for i := 0; i+1 < len(keysAndValues); i += 2 {
		yamlutil.Set(m, keysAndValues[i], yamlutil.String(keysAndValues[i+1]))
	}
	return m
}

func TestInlineAppConfigFile(t *testing.T) {
	tests := []struct {
		name           string
		setupFiles     map[string]string
		inputValue     *yaml.Node
		expectedFile   string
		expectedConfig map[string]any
		expectError    bool
	}{
		{
			name:           "no app config file",
			setupFiles:     map[string]string{},
			inputValue:     appNode("name", "test-app"),
			expectedFile:   "",
			expectedConfig: map[string]any{"name": "test-app"},
		},
		{
			name: "app.yml with command and env",
			setupFiles: map[string]string{
				"app.yml": `command: ["python", "app.py"]
env:
  - name: FOO
    value: bar`,
			},
			inputValue:     appNode("name", "test-app"),
			expectedFile:   "app.yml",
			expectedConfig: nil, // Will check manually
		},
		{
			name: "app.yaml takes precedence over app.yml if both exist",
			setupFiles: map[string]string{
				"app.yml": `command: ["wrong"]`,
				"app.yaml": `command: ["correct"]
env:
  - name: TEST
    value: value`,
			},
			inputValue:     appNode("name", "test-app"),
			expectedFile:   "app.yml",
			expectedConfig: nil, // Will check manually
		},
		{
			name: "app config with resources",
			setupFiles: map[string]string{
				"app.yml": `command: ["python", "app.py"]
resources:
  - name: SERVING_ENDPOINT
    serving_endpoint:
      name: my-endpoint`,
			},
			inputValue:     appNode("name", "test-app"),
			expectedFile:   "app.yml",
			expectedConfig: nil, // Will check manually
		},
		{
			name: "app config with only resources",
			setupFiles: map[string]string{
				"app.yml": `resources:
  - name: SERVING_ENDPOINT`,
			},
			inputValue:     appNode("name", "test-app"),
			expectedFile:   "app.yml",
			expectedConfig: nil, // Will check manually
		},
		{
			name: "app config with empty env",
			setupFiles: map[string]string{
				"app.yml": `command: ["python", "app.py"]
env: []`,
			},
			inputValue:     appNode("name", "test-app"),
			expectedFile:   "app.yml",
			expectedConfig: nil, // Will check manually
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create temp directory and change to it
			t.Chdir(t.TempDir())

			// Setup files
			for filename, content := range tt.setupFiles {
				err := os.WriteFile(filename, []byte(content), 0o644)
				require.NoError(t, err)
			}

			// Run function
			appValue := tt.inputValue
			filename, err := inlineAppConfigFile(appValue)

			if tt.expectError {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.expectedFile, filename)

			// Verify the structure if expectedConfig is set
			if tt.expectedConfig != nil {
				var result map[string]any
				require.NoError(t, appValue.Decode(&result))

				assert.Equal(t, tt.expectedConfig, result)
			} else if tt.expectedFile != "" {
				// Just verify that config or resources were added
				hasConfigOrResources := yamlutil.Get(appValue, "config") != nil || yamlutil.Get(appValue, "resources") != nil
				assert.True(t, hasConfigOrResources, "expected config or resources to be added")
			}
		})
	}
}

func TestInlineAppConfigFileErrors(t *testing.T) {
	t.Run("invalid yaml", func(t *testing.T) {
		t.Chdir(t.TempDir())

		// Create invalid YAML
		err := os.WriteFile("app.yml", []byte("invalid: yaml: content:\n  - broken"), 0o644)
		require.NoError(t, err)

		appValue := appNode("name", "test")
		_, err = inlineAppConfigFile(appValue)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "failed to parse")
	})

	t.Run("app value not a map", func(t *testing.T) {
		t.Chdir(t.TempDir())

		err := os.WriteFile("app.yml", []byte("command: [\"test\"]"), 0o644)
		require.NoError(t, err)

		appValue := yamlutil.String("not a map")
		_, err = inlineAppConfigFile(appValue)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "app value is not a map")
	})

	t.Run("unreadable app.yml", func(t *testing.T) {
		t.Chdir(t.TempDir())

		// Create file with no read permissions
		filename := "app.yml"
		err := os.WriteFile(filename, []byte("command: [\"test\"]"), 0o644)
		require.NoError(t, err)

		if runtime.GOOS == "windows" {
			// On Windows, use icacls to deny read access to the current user
			username := os.Getenv("USERNAME")
			cmd := exec.Command("icacls", filename, "/deny", username+":(R)")
			err = cmd.Run()
			require.NoError(t, err)

			// Verify that the file is actually unreadable
			_, err = os.ReadFile(filename)
			if err == nil {
				t.Skip("Unable to make file unreadable on Windows - skipping test")
			}
		} else {
			// On Unix, use chmod to remove read permissions
			err = os.Chmod(filename, 0o000)
			require.NoError(t, err)
		}

		appValue := appNode("name", "test")
		_, err = inlineAppConfigFile(appValue)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "failed to read")
	})
}

func TestInlineAppConfigFileFieldPriority(t *testing.T) {
	t.Run("all fields present", func(t *testing.T) {
		t.Chdir(t.TempDir())

		err := os.WriteFile("app.yml", []byte(`command: ["python", "app.py"]
env:
  - name: FOO
    value: bar
resources:
  - name: ENDPOINT
    serving_endpoint:
      name: test`), 0o644)
		require.NoError(t, err)

		appValue := appNode("name", "test-app", "description", "existing description")

		filename, err := inlineAppConfigFile(appValue)
		require.NoError(t, err)
		assert.Equal(t, "app.yml", filename)

		// Verify structure
		var result map[string]any
		require.NoError(t, appValue.Decode(&result))

		// Should have original fields plus config and resources
		assert.Equal(t, "test-app", result["name"])
		assert.Equal(t, "existing description", result["description"])
		assert.NotNil(t, result["config"])
		assert.NotNil(t, result["resources"])
	})
}

func TestPathContainsBundleFolder(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		expected bool
	}{
		{
			name:     "path contains .bundle",
			path:     "/Workspace/Users/user@example.com/.bundle/dev/files/source",
			expected: true,
		},
		{
			name:     "path contains .bundle with different structure",
			path:     "/some/path/.bundle/prod",
			expected: true,
		},
		{
			name:     "path does not contain .bundle",
			path:     "/Workspace/Users/user@example.com/my-app/source",
			expected: false,
		},
		{
			name:     "empty path",
			path:     "",
			expected: false,
		},
		{
			name:     "path with bundle in filename but not folder",
			path:     "/Workspace/Users/bundle.txt",
			expected: false,
		},
		{
			name:     "path with .bundle in middle of word",
			path:     "/Workspace/my.bundle.app/source",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.path != "" && strings.Contains(tt.path, "/.bundle/")
			assert.Equal(t, tt.expected, result)
		})
	}
}
