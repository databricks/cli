package streammerge

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
)

func TestDebugPair(t *testing.T) {
	name := os.Getenv("STREAMMERGE_DEBUG")
	if name == "" {
		t.Skip()
	}
	schema, spec := specSchema(t)
	for _, p := range corpusPairs(t) {
		if !strings.Contains(p.name, name) {
			continue
		}
		for _, st := range []engine.Stage{engine.StageLoad, engine.StageTarget} {
			it, _ := interp.New(spec, p.dir, st, engine.Inputs{Command: "validate", Target: p.target, Env: map[string]string{}})
			tree, ds := it.Output()
			a, _ := json.MarshalIndent(tree, "", " ")
			got, err := Load(p.dir, schema, Options{SelectTarget: st == engine.StageTarget, Target: p.target})
			t.Logf("%s %s\noracle %s\ndiags %v", p.name, stageName(st), a, ds)
			if err != nil {
				t.Logf("err %v", err)
				continue
			}
			b, _ := json.MarshalIndent(toTree(got.Merged), "", " ")
			old, oerr := runOld(t.Context(), p, st)
			c, _ := json.MarshalIndent(old, "", " ")
			t.Logf("new %s\ndiags %v\nold %s %v", b, got.Diags, c, oerr)
		}
	}
}
