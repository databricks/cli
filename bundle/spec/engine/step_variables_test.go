package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loadWith loads a bundle text with inputs; files are extra files of the bundle root, by path.
func loadWith(t *testing.T, text string, in Inputs, files map[string]string) (*config.Root, Diagnostics) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(text), 0o644))
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	if in.Target == "" {
		in.Target = "default"
	}
	in.User = testUser
	cfg, _, ds := LoadAt(t.Context(), dir, StageInit, in)
	return cfg, ds
}

const lookupBundle = refBundleHead + `
variables:
  env:
    default: prod
  cluster:
    lookup:
      cluster: "shared-${var.env}"
  job_id:
    default: 7
    lookup:
      job: nightly
resources:
  jobs:
    j:
      name: ${var.cluster}
`

// A variable with a lookup is not a variable without a value: it gets the id the effect gives
// for its lookup, whose name is resolved first, and it does not take its default.
func TestLookupVariable(t *testing.T) {
	// the lookups run in parallel (effects.go): the fake is called from several goroutines
	var mu sync.Mutex
	var asked []variable.Lookup
	fake := func(_ context.Context, l *variable.Lookup) (string, error) {
		mu.Lock()
		asked = append(asked, *l)
		mu.Unlock()
		if l.Job != "" {
			return "", errors.New("no job named " + l.Job)
		}
		return "0123-abc", nil
	}
	cfg, ds := loadWith(t, lookupBundle, Inputs{Lookup: fake}, nil)
	assert.ElementsMatch(t, []variable.Lookup{{Cluster: "shared-prod"}, {Job: "nightly"}}, asked)
	assert.Equal(t, "0123-abc", cfg.Variables["cluster"].Value)
	assert.Equal(t, "0123-abc", cfg.Resources.Jobs["j"].Name)
	assert.Nil(t, cfg.Variables["job_id"].Value, "a failed lookup leaves no value, and the default is not used")
	assert.Equal(t, []string{"failed to resolve job: nightly, err: no job named nightly"}, summaries(ds, diag.Error))
}

// Without the effect a lookup gives no value and no error; a value from the command line or the
// environment wins over the lookup, which is then not asked.
func TestLookupVariableWithoutEffectAndWithAValue(t *testing.T) {
	cfg, ds := loadWith(t, lookupBundle, Inputs{}, nil)
	assert.Empty(t, summaries(ds, diag.Error))
	assert.Nil(t, cfg.Variables["cluster"].Value)

	fail := func(context.Context, *variable.Lookup) (string, error) { return "", errors.New("asked") }
	cfg, ds = loadWith(t, lookupBundle, Inputs{Lookup: fail, Vars: []string{"cluster=c1"}, Env: map[string]string{"BUNDLE_VAR_job_id": "9"}}, nil)
	assert.Empty(t, summaries(ds, diag.Error))
	assert.Equal(t, "c1", cfg.Variables["cluster"].Value)
	assert.Equal(t, "9", cfg.Variables["job_id"].Value)
}

func TestLookupVariableErrors(t *testing.T) {
	ok := func(context.Context, *variable.Lookup) (string, error) { return "id", nil }
	for _, c := range []struct{ lookup, err string }{
		{"      cluster: a\n      job: b\n", "failed to resolve , err: exactly one lookup field must be provided"},
		{"      cluster: ${var.other}\n", "lookup variables cannot contain references to another lookup variables"},
	} {
		_, ds := loadWith(t, refBundleHead+"variables:\n  other:\n    lookup:\n      job: x\n  v:\n    lookup:\n"+c.lookup, Inputs{Lookup: ok}, nil)
		assert.Equal(t, []string{c.err}, summaries(ds, diag.Error), c.lookup)
	}
}

// The target gives a variable its lookup or its default; each drops the other of the root.
func TestTargetVariableLookupAndDefault(t *testing.T) {
	text := refBundleHead + `
variables:
  a:
    default: root
  b:
    lookup:
      job: root-job
targets:
  default:
    variables:
      a:
        lookup:
          cluster: tc
      b: plain
  bad:
    variables:
      nope: 1
`
	ok := func(_ context.Context, l *variable.Lookup) (string, error) { return "id-of-" + l.Cluster, nil }
	cfg, ds := loadWith(t, text, Inputs{Lookup: ok}, nil)
	assert.Empty(t, summaries(ds, diag.Error))
	assert.Equal(t, "id-of-tc", cfg.Variables["a"].Value)
	assert.Nil(t, cfg.Variables["a"].Default)
	assert.Equal(t, "plain", cfg.Variables["b"].Value)
	assert.Nil(t, cfg.Variables["b"].Lookup)

	_, ds = loadWith(t, text, Inputs{Target: "bad"}, nil)
	assert.Equal(t, []string{"failed to perform target override for target=bad: variable nope is not defined but is assigned a value"}, summaries(ds, diag.Error))
}

// The checks of the --var flag stop at the first assignment that fails, as Go does.
func TestVarFlagErrors(t *testing.T) {
	text := refBundleHead + "variables:\n  a:\n    default: x\n  c:\n    type: complex\n    default: {k: v}\n"
	for _, c := range []struct {
		vars []string
		err  string
	}{
		{[]string{"a"}, "unexpected flag value for variable assignment: a"},
		{[]string{"nope=1", "a"}, "variable nope has not been defined"},
		{[]string{"c=1"}, "setting variables of complex type via --var flag is not supported: c"},
		{[]string{"a=1", "a=2"}, "failed to assign 2 to a: variable has already been assigned value: 1"},
	} {
		_, ds := loadWith(t, text, Inputs{Vars: c.vars}, nil)
		assert.Equal(t, []string{c.err}, summaries(ds, diag.Error), c.vars)
	}
	cfg, ds := loadWith(t, text, Inputs{Vars: []string{"a=k=v"}}, nil)
	assert.Empty(t, summaries(ds, diag.Error))
	assert.Equal(t, "k=v", cfg.Variables["a"].Value)
}

// The overrides file must be a JSON object; a failure has the text of the JSON loader.
func TestOverridesFile(t *testing.T) {
	text := refBundleHead + "variables:\n  a:\n    default: x\n  n:\n    default: 1\n"
	const name = ".databricks/bundle/default/variable-overrides.json"
	cfg, ds := loadWith(t, text, Inputs{}, map[string]string{name: `{"a": "file", "n": 3, "other": 1}`})
	assert.Empty(t, summaries(ds, diag.Error))
	assert.Equal(t, "file", cfg.Variables["a"].Value)
	assert.Equal(t, int64(3), cfg.Variables["n"].Value)
	// Go reads the file by the names of the variables (set_variables.go:153): a key that names none
	// is not read, and gives no diagnostic.
	assert.Empty(t, summaries(ds, diag.Warning))

	_, ds = loadWith(t, text, Inputs{}, map[string]string{name: `["a"]`})
	require.Len(t, summaries(ds, diag.Error), 1)
	assert.Regexp(t, `^failed to parse variables file .*variable-overrides\.json: invalid format$`, summaries(ds, diag.Error)[0])

	_, ds = loadWith(t, text, Inputs{}, map[string]string{name: "{\n  \"a\": tru}"})
	require.Len(t, summaries(ds, diag.Error), 1)
	assert.Regexp(t, `^failed to parse variables file (.*variable-overrides\.json): error decoding JSON at .*variable-overrides\.json:2:6: invalid character '}' in literal true \(expecting 'e'\)$`, summaries(ds, diag.Error)[0])

	_, ds = loadWith(t, text, Inputs{}, map[string]string{name: `{} x`})
	require.Len(t, summaries(ds, diag.Error), 1)
	assert.Contains(t, summaries(ds, diag.Error)[0], ":1:4: unexpected additional content")
}

// A YAML merge key is applied when a mapping is read, as the old loader does: the merged maps in
// order, then the keys of the mapping itself.
func TestYAMLMergeKey(t *testing.T) {
	cfg, ds := loadWith(t, refBundleHead+`
definitions:
  a: &a
    x: from-a
  b: &b
    x: from-b
  c: &c
    x: from-c
    only_c: 1
variables:
  x:
  c:
    type: complex
    default:
      <<: [*c, *b]
      own: 1
targets:
  default:
    variables:
      <<: [*a, *b]
`, Inputs{}, nil)
	assert.Empty(t, summaries(ds, diag.Error))
	assert.Equal(t, "from-b", cfg.Variables["x"].Value)
	assert.Equal(t, map[string]any{"x": "from-b", "only_c": int64(1), "own": int64(1)}, cfg.Variables["c"].Value)
}
