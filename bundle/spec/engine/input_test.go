package engine

import (
	"testing"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func summaries(ds Diagnostics, sev diag.Severity) []string {
	var out []string
	for _, d := range ds {
		if d.Severity == sev {
			out = append(out, d.Summary)
		}
	}
	return out
}

// The input of a field (F@userconfig) is what the files wrote. A rule that writes the field
// leaves the input as it was: the working value has the rule's text and no location.
func TestInputIsKeptWhenARuleWrites(t *testing.T) {
	cfg, meta, ds := loadText(t, `bundle:
  name: in
workspace:
  host: https://acme.test
  file_path: /Users/${bundle.name}/files
sync:
  include:
    - "*.py"
    - ${bundle.name}/**
resources:
  pipelines:
    p:
      name: p
      continuous: false
`)
	require.Empty(t, summaries(ds, diag.Error))
	s := &state{cfg: cfg, meta: meta, root: meta.Root}

	assert.Equal(t, "/Workspace/Users/in/files", cfg.Workspace.FilePath)
	assert.Equal(t, rt.Some("/Users/${bundle.name}/files"), s.getUserWorkspaceFilePath())
	assert.True(t, s.hasUserWorkspaceFilePath())
	fm := meta.Root.WorkspaceMeta.F[fWorkspace_FilePath]
	assert.Zero(t, fm.Pos.Line, "the value the xform wrote has no location")

	// a field no file wrote has no input, whatever a rule gives it
	assert.NotEmpty(t, cfg.Workspace.StatePath)
	assert.False(t, s.getUserWorkspaceStatePath().Ok)

	// a list keeps the list and the metas of its elements
	assert.Equal(t, []string{"*.py", "in/**"}, cfg.Sync.Include)
	assert.Equal(t, []string{"*.py", "${bundle.name}/**"}, inputTexts(s, s.listUserSyncInclude().V, s.metasUserSyncInclude()))

	// a bool: the input is the written false after a second write
	k := rt.Some("p")
	ck, mk := s.entryResourcesPipelines(k)
	require.NotNil(t, ck)
	s.setResourcesPipelinesContinuousIn3(ck, mk, rt.Some(true))
	assert.True(t, ck.Continuous)
	assert.Equal(t, rt.Some(false), s.getUserResourcesPipelinesContinuousIn3(ck, mk))
	s.setResourcesPipelinesContinuousIn3(ck, mk, rt.Opt[bool]{})
	assert.Equal(t, rt.Some(false), s.getUserResourcesPipelinesContinuousIn3(ck, mk), "a drop leaves the input")
}

// inputTexts are the elements of a list as the files wrote them.
func inputTexts(s *state, v []string, m []FieldMeta) []string {
	out := make([]string, len(v))
	for i := range v {
		out[i] = v[i]
		if i < len(m) && m[i].Ref != 0 {
			out[i] = s.meta.Refs[m[i].Ref]
		}
	}
	return out
}

// An input rule gives the value of the files after the target merge: a value it leaves alone
// keeps its location, another value is the input of a field the files wrote, and absent leaves
// the field without an input.
func TestInputRuleWrite(t *testing.T) {
	cfg, meta, _ := loadText(t, refBundleHead)
	s := &state{cfg: cfg, meta: meta, root: meta.Root}
	fm := &meta.Root.BundleMeta.F[fBundle_ClusterId]

	s.setInBundleClusterId(rt.Some("z"))
	assert.False(t, s.hasUserBundleClusterId(), "a field no file wrote has no input")

	*fm = FieldMeta{Pres: Set, Pos: Pos{File: 1, Line: 3, Col: 1}}
	cfg.Bundle.ClusterId = "a"
	s.setInBundleClusterId(rt.Some("a"))
	assert.Equal(t, int32(3), fm.Pos.Line, "the same value keeps its location")
	assert.True(t, s.hasUserBundleClusterId())

	s.setInBundleClusterId(rt.Some("b"))
	assert.Zero(t, fm.Pos.Line)
	assert.Equal(t, "b", meta.inputText(fm), "the value of the target is the input")
	assert.Equal(t, "b", cfg.Bundle.ClusterId)

	s.setInBundleClusterId(rt.Opt[string]{})
	assert.False(t, s.hasUserBundleClusterId())
	assert.Empty(t, cfg.Bundle.ClusterId)
}

// The checks of the two deprecated sync settings read the input of workspace.sync_mode, which the
// rules of that field write: the read waits for no rule, so there is no cycle between them.
func TestDeprecatedSyncSettings(t *testing.T) {
	head := "bundle:\n  name: in\nworkspace:\n  host: https://acme.test\n"
	for _, c := range []struct{ text, warning string }{
		{"experimental:\n  immutable_folder: true\n", `experimental.immutable_folder is deprecated, please set workspace.sync_mode to "immutable" instead`},
		{"experimental:\n  immutable_folder: true\nworkspace:\n  sync_mode: overwrite\n", "experimental.immutable_folder is deprecated and ignored because workspace.sync_mode is set, please remove it"},
		{"presets:\n  source_linked_deployment: false\n", `presets.source_linked_deployment is deprecated, please set workspace.sync_mode to "overwrite" instead`},
		{"presets:\n  source_linked_deployment: true\nworkspace:\n  sync_mode: overwrite\n", "presets.source_linked_deployment is deprecated and ignored because workspace.sync_mode is set, please remove it"},
		{"presets:\n  source_linked_deployment: true\nexperimental:\n  immutable_folder: true\n", "presets.source_linked_deployment is deprecated and ignored because experimental.immutable_folder is set, please remove it"},
	} {
		text := head + c.text
		if before, after, ok := cutWorkspace(c.text); ok {
			text = "bundle:\n  name: in\nworkspace:\n  host: https://acme.test\n" + after + before
		}
		_, _, ds := loadText(t, text)
		assert.Contains(t, summaries(ds, diag.Warning), c.warning, c.text)
	}
}

// cutWorkspace splits a test text at its workspace section, whose fields go under the head's.
func cutWorkspace(text string) (before, fields string, ok bool) {
	const mark = "workspace:\n"
	for i := 0; i+len(mark) <= len(text); i++ {
		if text[i:i+len(mark)] == mark {
			return text[:i], text[i+len(mark):], true
		}
	}
	return text, "", false
}
