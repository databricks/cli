package installer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenieCodeCLISkillsVersion(t *testing.T) {
	tests := []struct {
		name  string
		dirs  []string
		files []string
		want  string
	}{
		{
			name: "no skills home",
		},
		{
			name: "empty skills home",
			dirs: []string{},
		},
		{
			name: "one release",
			dirs: []string{"0.2.75"},
			want: "0.2.75",
		},
		{
			// 0.2.100 sorts before 0.2.75 as a string, so this checks semver order.
			name: "newest release wins",
			dirs: []string{"0.2.75", "0.2.100", "0.1.9"},
			want: "0.2.100",
		},
		{
			name: "only exact X.Y.Z directories count",
			dirs: []string{"0.2.70", "0.3", "v0.4.0", "0.5.0-rc.1", "0.6.0+build", ".staging-0.7.0", "latest"},
			want: "0.2.70",
		},
		{
			name:  "files are not releases",
			dirs:  []string{"0.2.70"},
			files: []string{"0.9.0", "state.json"},
			want:  "0.2.70",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("GENIE_HOME", "")
			skillsHome := filepath.Join(home, ".genie", "databricks-skills")
			if tc.dirs != nil {
				require.NoError(t, os.MkdirAll(skillsHome, 0o755))
			}
			for _, d := range tc.dirs {
				require.NoError(t, os.Mkdir(filepath.Join(skillsHome, d), 0o755))
			}
			for _, f := range tc.files {
				require.NoError(t, os.WriteFile(filepath.Join(skillsHome, f), nil, 0o600))
			}

			assert.Equal(t, tc.want, GenieCodeCLISkillsVersion(t.Context()))
		})
	}
}

func TestGenieCodeCLISkillsVersionFollowsGenieHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	// A release under the default home must not be reported when GENIE_HOME moves it.
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".genie", "databricks-skills", "0.2.70"), 0o755))
	genieHome := t.TempDir()
	t.Setenv("GENIE_HOME", genieHome)
	require.NoError(t, os.MkdirAll(filepath.Join(genieHome, "databricks-skills", "0.2.75"), 0o755))

	assert.Equal(t, "0.2.75", GenieCodeCLISkillsVersion(t.Context()))
}
