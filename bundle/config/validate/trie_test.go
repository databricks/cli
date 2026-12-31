package validate

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/require"
)

// The tries are built from generated tables; this fails if a generated pattern is invalid.
func TestValidationTries(t *testing.T) {
	_, err := enumTrie()
	require.NoError(t, err)
	_, err = requiredTrie()
	require.NoError(t, err)
}

func benchmarkBundle(b *testing.B) *bundle.Bundle {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
resources:
  jobs:
    my_job:
      name: my_job
      tasks:
        - task_key: main
          notebook_task:
            notebook_path: ./nb.py
            source: WORKSPACE
`))
	require.Empty(b, diags)
	return &bundle.Bundle{Config: *root}
}

func BenchmarkEnum(b *testing.B) {
	bb := benchmarkBundle(b)
	b.ReportAllocs()
	for b.Loop() {
		Enum().Apply(b.Context(), bb)
	}
}

func BenchmarkRequired(b *testing.B) {
	bb := benchmarkBundle(b)
	b.ReportAllocs()
	for b.Loop() {
		warnForMissingFields(b.Context(), bb)
	}
}
