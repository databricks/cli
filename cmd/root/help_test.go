package root

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// helpHintOutput runs WriteSkillsHint on the command at path, with skill hints
// on and the libs/skills fixture catalog (alpha maps jobs), and returns its
// stdout and stderr. kv is the agent env (see testutil.SetAgentEnv).
func helpHintOutput(t *testing.T, path string, kv ...string) (string, string) {
	fixture, err := filepath.Abs("../../libs/skills/testdata/release")
	require.NoError(t, err)
	testutil.SetAgentEnv(t, kv...)
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	t.Setenv("DATABRICKS_SKILLS_DIR", fixture)
	t.Setenv("DATABRICKS_SKILLS_PREVIEW", "1")
	t.Setenv("DATABRICKS_SKILLS_HINTS", "1")

	root := &cobra.Command{Use: "databricks"}
	cmd := root
	for name := range strings.FieldsSeq(path) {
		child := &cobra.Command{Use: name}
		cmd.AddCommand(child)
		cmd = child
	}
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	cmd.SetContext(t.Context())
	WriteSkillsHint(cmd)
	return stdout.String(), stderr.String()
}

func TestWriteSkillsHintCopiesTheHintToStderrForAnAgent(t *testing.T) {
	const footer = "\nCoding agents: read the skills for this command group before you use it.\n" +
		"  databricks skills read alpha\n"
	for _, tc := range []struct {
		name       string
		path       string
		kv         []string
		wantStdout string
		wantStderr string
	}{
		{"agent on a mapped command", "jobs list", []string{"CLAUDECODE", "1"}, footer, footer},
		{"agent on the root", "", []string{"CLAUDECODE", "1"}, "\n" + rootSkillsHint + "\n", "\n" + rootSkillsHint + "\n"},
		{"agent on an unmapped command", "clusters list", []string{"CLAUDECODE", "1"}, "", ""},
		{"person", "jobs list", nil, footer, ""},
		{"agent that says it is not one", "jobs list", []string{"CLAUDECODE", "1", "DATABRICKS_NOT_AN_AGENT", "1"}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr := helpHintOutput(t, tc.path, tc.kv...)
			assert.Equal(t, tc.wantStdout, stdout)
			assert.Equal(t, tc.wantStderr, stderr)
		})
	}
}
