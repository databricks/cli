package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogCarriesProjectKind(t *testing.T) {
	catalog, err := mapSource(`{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "files": ["SKILL.md"], "project_files": ["databricks.yml"], "project_kind": "a bundle"},
		"beta": {"version": "1.0.0", "files": ["SKILL.md"], "project_files": ["app.yaml"]}}}`).Catalog(t.Context())
	require.NoError(t, err)
	require.Len(t, catalog.Skills, 2)
	assert.Equal(t, "a bundle", catalog.Skills[0].ProjectKind)
	assert.Empty(t, catalog.Skills[1].ProjectKind, "a release without project_kind declares none")
}

func TestSkillTeasersForCarriesProjectKind(t *testing.T) {
	dir := t.TempDir()
	const manifest = `{"version": "1.0.0", "skills": {
		"alpha": {"version": "1.0.0", "description": "Bundles.", "files": ["SKILL.md"], "project_files": ["databricks.yml"], "project_kind": "a bundle"},
		"beta": {"version": "1.0.0", "description": "Apps.", "files": ["SKILL.md"]}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)

	assert.Equal(t, []SkillTeaser{
		{Name: "alpha", Teaser: "Bundles.", Kind: "a bundle"},
		{Name: "beta", Teaser: "Apps."},
	}, SkillTeasersFor(ctx, []string{"alpha", "beta"}))
}
