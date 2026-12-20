package decodebench

import (
	"bytes"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/core"
	"github.com/databricks/cli/internal/decodebench/inputs"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/yamlloader"
)

// TestMatchesCLI checks the decoded struct (not the side channel, which the
// CLI keeps in dyn.Value) against today's yamlloader + convert.ToTyped on the
// benchmark inputs, so the benchmark compares like with like.
func TestMatchesCLI(t *testing.T) {
	for _, in := range inputs.All() {
		t.Run(in.Name, func(t *testing.T) {
			dv, _, err := yamlloader.LoadYAMLWithDiagnostics("databricks.yml", bytes.NewReader(in.Data))
			if err != nil {
				t.Fatal(err)
			}
			var cli config.Root
			if err := convert.ToTyped(&cli, dv); err != nil {
				t.Fatal(err)
			}
			var ours config.Root
			Decoders[0].Decode("databricks.yml", parse(t, in.Data), &ours)
			a, b := core.DumpValue(cli), core.DumpValue(ours)
			// Deliberate difference: for a ${...} reference in a pointer-to-
			// struct field (refs: email_notifications) convert.ToTyped
			// allocates an empty struct; these decoders leave the pointer nil,
			// so "the typed field stays zero" holds for every kind.
			if in.Name == "refs" {
				a = dropLines(a, "].JobSettings.EmailNotifications: &")
			}
			if a != b {
				t.Errorf("differs from convert.ToTyped:\n%s", firstDiff(a, b))
			}
		})
	}
}

func dropLines(s, substr string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if !strings.Contains(l, substr) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
