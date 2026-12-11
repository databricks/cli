package agents

import (
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pointerManifest gives alpha a bundle kind and beta an app kind. gamma declares no
// kind, so the read pointer never names it.
const pointerManifest = `{"version": "1.0.0", "skills": {
	"alpha": {"version": "1.0.0", "description": "Skill alpha.", "files": ["SKILL.md"], "commands": ["jobs"], "project_files": ["databricks.yml", "resources/*.yml"], "project_kind": "a bundle"},
	"beta": {"version": "1.0.0", "description": "Skill beta.", "files": ["SKILL.md"], "commands": ["pipelines"], "project_files": ["app.yaml", "*/app.yaml"], "project_kind": "an app"},
	"gamma": {"version": "1.0.0", "description": "Skill gamma.", "files": ["SKILL.md"], "commands": ["secrets"], "project_files": ["*.sql", "*/*.sql"]}}}`

// alphaPointer is the read pointer that names alpha for a bundle file.
const alphaPointer = "This folder is a bundle (databricks.yml). You MUST also read and follow: databricks skills read alpha — it covers Skill alpha."

// contextAlpha is the read pointer that names alpha as the session's MUST skill.
const contextAlpha = "Your task context points to alpha. You MUST also read and follow: databricks skills read alpha."

// The pointer names a project skill the session has not read, by the kind the
// manifest gives it. A folder that is no Databricks project names no skill.
func TestSkillsReadPointer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		read  string
		want  string
	}{
		{
			name:  "a bundle file points to its skill",
			files: []string{"databricks.yml"},
			read:  "gamma",
			want:  alphaPointer,
		},
		{
			name:  "the pointed skill itself gets no pointer",
			files: []string{"databricks.yml"},
			read:  "alpha",
		},
		{
			name:  "a skill with no kind is never pointed to",
			files: []string{"databricks.yml", "models/orders.sql"},
			read:  "alpha",
		},
		{
			name:  "a bundle beside an app points to the bundle",
			files: []string{"app.yaml", "databricks.yml"},
			read:  "gamma",
			want:  alphaPointer,
		},
		{
			name:  "an app.yaml beside no bundle points to nothing",
			files: []string{"app.yaml"},
			read:  "gamma",
		},
		{
			name:  "a SQL file beside no bundle points to nothing",
			files: []string{"models/orders.sql"},
			read:  "alpha",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _, project := projectFilesCtx(t, pointerManifest)
			writeProjectFiles(t, project, tc.files...)
			assert.Equal(t, tc.want, SkillsReadPointer(ctx, tc.read))
		})
	}
}

// A recorded read stops the pointer to that skill. The pointer lookup alone records
// nothing, so a read whose output is rejected leaves the pointer in place.
func TestSkillsReadPointerStopsOnceTheSkillIsRead(t *testing.T) {
	ctx, _, project := projectFilesCtx(t, pointerManifest)
	writeProjectFiles(t, project, "databricks.yml")
	assert.Equal(t, alphaPointer, SkillsReadPointer(ctx, "gamma"))
	assert.Equal(t, alphaPointer, SkillsReadPointer(ctx, "gamma"), "a lookup records nothing")
	RecordSkillRead(ctx, "alpha")
	assert.Empty(t, SkillsReadPointer(ctx, "gamma"), "alpha is read now")
}

// With no project file to point to, the read names the session's latest MUST skill,
// until the session reads it.
func TestSkillsReadPointerNamesTheSessionsMustSkill(t *testing.T) {
	ctx, stderr, _ := projectFilesCtx(t, pointerManifest)
	hintAfter(ctx, commandAt("jobs list"), false)
	require.Contains(t, stderr.String(), "databricks skills read alpha")
	assert.Equal(t, contextAlpha, SkillsReadPointer(ctx, "gamma"))
	assert.Empty(t, SkillsReadPointer(ctx, "alpha"))
}

// A help page sets the session's MUST skill too, as the first hint does.
func TestSkillsReadPointerAfterAHelpPage(t *testing.T) {
	ctx, _, _ := projectFilesCtx(t, pointerManifest)
	_, _, ok := SkillsHelp(ctx, commandAt("jobs list"))
	require.True(t, ok)
	assert.Equal(t, contextAlpha, SkillsReadPointer(ctx, "gamma"))
}

// The pointer is for a coding agent with the smart hint on. A person and the control
// arm get none, even with a bundle file in the folder.
func TestSkillsReadPointerOnlyForAnAgentWithTheSmartHint(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   string
		value string
	}{
		{
			name:  "a person",
			key:   "DATABRICKS_NOT_AN_AGENT",
			value: "1",
		},
		{
			name:  "the control arm",
			key:   "DATABRICKS_SKILLS_HINTS_CONTEXTUAL",
			value: "0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _, project := projectFilesCtx(t, pointerManifest)
			writeProjectFiles(t, project, "databricks.yml")
			ctx = env.Set(ctx, tc.key, tc.value)
			assert.Empty(t, SkillsReadPointer(ctx, "gamma"))
		})
	}
}

// The pointer names the kind, the project file and the skill's teaser. A teaser
// that ends without a period gets one.
func TestProjectPointerWording(t *testing.T) {
	const head = "This folder is a bundle (databricks.yml). You MUST also read and follow: databricks skills read databricks-dabs"
	for _, tc := range []struct {
		name   string
		teaser string
		want   string
	}{
		{
			name:   "a teaser that ends with a period",
			teaser: "Bundles.",
			want:   head + " — it covers Bundles.",
		},
		{
			name:   "a teaser without a period",
			teaser: "Bundle guidance",
			want:   head + " — it covers Bundle guidance.",
		},
		{
			name: "no teaser",
			want: head + ".",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := projectPointer(skills.SkillTeaser{Name: "databricks-dabs", Teaser: tc.teaser, Kind: "a bundle"}, "databricks.yml")
			assert.Equal(t, tc.want, got)
		})
	}
}
