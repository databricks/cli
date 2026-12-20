package decodebench

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/core"
	"github.com/databricks/cli/internal/decodebench/inputs"
	"go.yaml.in/yaml/v4"
)

func parse(t testing.TB, data []byte) *yaml.Node {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return &doc
}

func dumpAll(dec Decoder, doc *yaml.Node) string {
	var root config.Root
	res := dec.Decode("databricks.yml", doc, &root)
	return core.DumpValue(root) + "---\n" + res.Dump()
}

// TestEquivalence asserts that all decoders produce identical structs, side
// channels and diagnostics on the benchmark and malformed inputs.
func TestEquivalence(t *testing.T) {
	all := append(inputs.All(), inputs.Malformed()...)
	outDir := os.Getenv("DECODEBENCH_DUMP_DIR")
	for _, in := range all {
		t.Run(in.Name, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal(in.Data, &doc); err != nil {
				t.Skipf("does not parse: %v", err)
			}
			want := dumpAll(Decoders[0], &doc)
			if outDir != "" {
				os.WriteFile(filepath.Join(outDir, in.Name+".dump"), []byte(want), 0o644)
			}
			for _, dec := range Decoders[1:] {
				got := dumpAll(dec, &doc)
				if got != want {
					t.Errorf("%s differs from %s:\n%s", dec.Name, Decoders[0].Name, firstDiff(want, got))
				}
			}
		})
	}
}

func firstDiff(a, b string) string {
	la, lb := splitLines(a), splitLines(b)
	for i := 0; i < len(la) || i < len(lb); i++ {
		var x, y string
		if i < len(la) {
			x = la[i]
		}
		if i < len(lb) {
			y = lb[i]
		}
		if x != y {
			return "line " + itoa(i) + ":\n- " + x + "\n+ " + y
		}
	}
	return ""
}

func splitLines(s string) []string {
	var out []string
	for len(s) > 0 {
		i := 0
		for i < len(s) && s[i] != '\n' {
			i++
		}
		out = append(out, s[:i])
		if i < len(s) {
			i++
		}
		s = s[i:]
	}
	return out
}

func itoa(i int) string {
	return string(rune('0'+i/1000000%10)) + string(rune('0'+i/100000%10)) + string(rune('0'+i/10000%10)) + string(rune('0'+i/1000%10)) + string(rune('0'+i/100%10)) + string(rune('0'+i/10%10)) + string(rune('0'+i%10))
}

// TestDumpDetectsDifferences guards the equivalence test itself: the common
// dump must change when ForceSendFields, a flag, a reference or a location
// changes.
func TestDumpDetectsDifferences(t *testing.T) {
	doc := parse(t, inputs.Refs(10))
	var root config.Root
	res := Decoders[0].Decode("databricks.yml", doc, &root)
	base := core.DumpValue(root) + res.Dump()

	job := root.Resources.Jobs["job_0"]
	if len(job.Tasks[0].ForceSendFields) == 0 {
		t.Fatal("expected ForceSendFields on job_0.tasks[0]")
	}
	saved := job.Tasks[0].ForceSendFields
	job.Tasks[0].ForceSendFields = saved[1:]
	if core.DumpValue(root)+res.Dump() == base {
		t.Error("dump ignores ForceSendFields")
	}
	job.Tasks[0].ForceSendFields = saved

	for _, mutate := range []func(e *core.Entry){
		func(e *core.Entry) { e.Flags ^= core.FlagZero },
		func(e *core.Entry) { e.Ref += "x" },
		func(e *core.Entry) { e.Col++ },
	} {
		cp := append([]core.Entry(nil), res.Entries...)
		r2 := *res
		r2.Entries = cp
		for i := range cp {
			if cp[i].Flags&core.FlagRef != 0 {
				mutate(&cp[i])
				break
			}
		}
		if core.DumpValue(root)+r2.Dump() == base {
			t.Error("dump ignores an entry change")
		}
	}
}
