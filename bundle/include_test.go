package bundle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsFileIncluded(t *testing.T) {
	// Lay out a bundle root with a couple of resource files on disk, because
	// IsFileIncluded resolves the include patterns with filepath.Glob against
	// the files that actually exist.
	root := t.TempDir()
	included := filepath.Join(root, "resources", "my.job.yml")
	nested := filepath.Join(root, "resources", "sub", "other.job.yml")
	// job[1].yml matches nothing as a pattern; job[2].yml matches job2.yml.
	brackets := filepath.Join(root, "resources", "job[1].yml")
	shadowed := filepath.Join(root, "resources", "job[2].yml")
	shadowing := filepath.Join(root, "resources", "job2.yml")
	// job[.yml is a malformed pattern.
	badPattern := filepath.Join(root, "resources", "job[.yml")
	for _, f := range []string{included, nested, brackets, shadowed, shadowing, badPattern} {
		require.NoError(t, os.MkdirAll(filepath.Dir(f), 0o755))
		require.NoError(t, os.WriteFile(f, []byte("{}"), 0o644))
	}
	bracketsDir := filepath.Join(root, "dir[1]")
	require.NoError(t, os.MkdirAll(bracketsDir, 0o755))

	tests := []struct {
		name     string
		patterns []string
		filename string
		want     bool
	}{
		{
			name:     "matched by glob",
			patterns: []string{"resources/*.yml"},
			filename: included,
			want:     true,
		},
		{
			name:     "not matched, empty include",
			patterns: nil,
			filename: included,
			want:     false,
		},
		{
			name:     "glob is not recursive",
			patterns: []string{"resources/*.yml"},
			filename: nested,
			want:     false,
		},
		{
			name:     "matched by exact path",
			patterns: []string{"resources/my.job.yml"},
			filename: included,
			want:     true,
		},
		{
			name:     "literal file name with glob characters when the pattern matches nothing",
			patterns: []string{"resources/job[1].yml"},
			filename: brackets,
			want:     true,
		},
		{
			name:     "pattern that matches a file keeps its glob result",
			patterns: []string{"resources/job[2].yml"},
			filename: shadowing,
			want:     true,
		},
		{
			name:     "literal file is not used when the pattern matches another file",
			patterns: []string{"resources/job[2].yml"},
			filename: shadowed,
			want:     false,
		},
		{
			name:     "literal file name that is a malformed pattern",
			patterns: []string{"resources/job[.yml"},
			filename: badPattern,
			want:     true,
		},
		{
			name:     "directory with the literal name is not used",
			patterns: []string{"dir[1]"},
			filename: bracketsDir,
			want:     false,
		},
		{
			name:     "absolute include pattern is ignored",
			patterns: []string{included},
			filename: included,
			want:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &Bundle{BundleRootPath: root}
			b.SetIncludePatterns(tt.patterns)
			require.Equal(t, tt.want, b.IsFileIncluded(tt.filename))
		})
	}
}
