package dseed

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckSeparate(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, ".databricks", "bundle", "default")
	fakeDir := filepath.Join(root, ".databricks", "fake-workspace", "internal", "host")
	require.NoError(t, os.MkdirAll(realDir, 0o700))
	require.NoError(t, os.MkdirAll(fakeDir, 0o700))

	assert.NoError(t, checkSeparate(realDir, fakeDir))
	assert.Error(t, checkSeparate(fakeDir, fakeDir))
	assert.Error(t, checkSeparate(filepath.Join(fakeDir), filepath.Dir(fakeDir)))

	// The real state reached through a symlink into the fake's directory.
	link := filepath.Join(root, "link")
	if err := os.Symlink(fakeDir, link); err != nil {
		t.Skipf("symlinks not available: %s", err)
	}
	assert.Error(t, checkSeparate(link, fakeDir))
}

func TestSeedLine(t *testing.T) {
	assert.Equal(t,
		`Seeded fake workspace "internal" from the local state of target "dev": 1 resource`,
		seedLine("internal", "dev", 1, nil, false, false, "https://host.test"))
	assert.Equal(t,
		`Seeded fake workspace "internal" from the local state of target "dev": 3 resources`,
		seedLine("internal", "dev", 3, nil, false, false, "https://host.test"))
	assert.Equal(t,
		`Seeded fake workspace "internal" from the local state of target "dev": 2 resources; not seeded, so plan shows them as new: apps.a, jobs.b; the state does not record its host, assumed to be https://host.test; no user name found in the state, so paths and development-mode names show as changed`,
		seedLine("internal", "dev", 2, []string{"apps.a", "jobs.b"}, true, true, "https://host.test"))
}
