package streammerge

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/logdiag"
)

// corpusEnv gates the corpus oracles: they run the interpreter and the old pipeline on every pair of
// the acceptance corpus, which takes minutes.
const corpusEnv = "STREAMMERGE_CORPUS"

// Outcomes of a pair, against one oracle.
const (
	outMatch      = "match (raw merge)"
	outMatchNorm  = "match after normalization"
	outErrorPair  = "both report an error"
	outRuleOnly   = "match except rule-written fields"
	outDifference = "differ"
)

type pairResult struct {
	name    string
	outcome string
	// diffs are the differences left after normalization and the known rule fields.
	diffs []string
}

// TestOracles compares the merged stream with the reference interpreter and with the old pipeline at
// the load and target stages, on every pair of the corpus, and logs the outcomes and the classes of
// the differences.
func TestOracles(t *testing.T) {
	if os.Getenv(corpusEnv) == "" {
		t.Skip("set " + corpusEnv + "=1 to run the corpus oracles")
	}
	schema, spec := specSchema(t)
	pairs := corpusPairs(t)
	if f := os.Getenv("STREAMMERGE_FILTER"); f != "" {
		pairs = slices.DeleteFunc(pairs, func(p pair) bool { return !strings.Contains(p.name, f) })
	}
	t.Setenv("DATABRICKS_HOST", "https://offline.test")
	t.Setenv("DATABRICKS_TOKEN", "dapi-offline")
	for _, oracle := range []string{"interp", "old"} {
		for _, st := range []engine.Stage{engine.StageLoad, engine.StageTarget} {
			results := make([]pairResult, len(pairs))
			var wg sync.WaitGroup
			ch := make(chan int)
			for range 8 {
				wg.Go(func() {
					for i := range ch {
						results[i] = comparePair(pairs[i], oracle, st, schema, spec)
					}
				})
			}
			for i := range pairs {
				ch <- i
			}
			close(ch)
			wg.Wait()
			t.Log(summarizeResults(oracle+" "+stageName(st), results))
		}
	}
}

func stageName(st engine.Stage) string {
	if st == engine.StageLoad {
		return "load"
	}
	return "target"
}

func comparePair(p pair, oracle string, st engine.Stage, schema *Schema, spec string) (res pairResult) {
	res.name = p.name
	defer func() {
		if r := recover(); r != nil {
			res.outcome, res.diffs = outDifference, []string{fmt.Sprintf("panic %v", r)}
		}
	}()
	var want any
	var oracleErr bool
	switch oracle {
	case "interp":
		in := engine.Inputs{Command: "validate", Target: p.target, Env: p.env}
		if in.Env == nil {
			in.Env = map[string]string{}
		}
		it, err := interp.New(spec, p.dir, st, in)
		if err != nil {
			return pairResult{name: p.name, outcome: outDifference, diffs: []string{"interp " + err.Error()}}
		}
		tree, ds := it.Output()
		want = tree
		for _, d := range ds {
			oracleErr = oracleErr || d.Severity == diag.Error
		}
	case "old":
		want, oracleErr = runOld(context.Background(), p, st) //nolint:gocritic // a worker goroutine of the test, which has no test context of its own
	}
	got, err := Load(p.dir, schema, Options{SelectTarget: st == engine.StageTarget, Target: p.target})
	newErr := err != nil
	var gotTree any
	if err == nil {
		gotTree = toTree(got.Merged)
		for _, d := range got.Diags {
			newErr = newErr || d.Severity == diag.Error
		}
	}
	switch {
	case oracleErr && newErr:
		res.outcome = outErrorPair
		return res
	case oracleErr || newErr:
		res.outcome = outDifference
		msg := "error only in the oracle"
		if newErr {
			msg = "error only in the stream merge"
			if err != nil {
				msg += ": " + firstLine(err.Error())
			} else {
				msg += ": " + got.Diags[0].Summary
			}
		}
		res.diffs = []string{msg}
		return res
	}
	if len(treeDiff(want, gotTree)) == 0 {
		res.outcome = outMatch
		return res
	}
	diffs := treeDiff(want, normalizeTree(gotTree))
	if len(diffs) == 0 {
		res.outcome = outMatchNorm
		return res
	}
	res.diffs = slices.DeleteFunc(diffs, ruleWritten)
	res.outcome = outDifference
	if len(res.diffs) == 0 {
		res.outcome = outRuleOnly
	}
	return res
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// ruleWritten reports a difference in a field that a rule of the load or target-selection phase
// writes, which is outside the merge: the include list replaced by the files it named, the default
// target of a bundle without targets (DefineDefaultTarget), and the old names folded into new ones
// (environments, compute_id).
func ruleWritten(d string) bool {
	f := strings.Fields(d)
	p := f[1]
	switch {
	case p == "include" || strings.HasPrefix(p, "include."):
		return true
	case p == "targets" && f[0] == "only-oracle", strings.HasPrefix(p, "targets.*") && f[0] == "only-oracle":
		return true
	case p == "environments" || strings.HasPrefix(p, "environments."):
		return true
	case strings.HasSuffix(p, "compute_id") || strings.HasSuffix(p, "cluster_id"):
		return true
	}
	return false
}

// normalizeTree reads a tree against the config schema as the old pipeline reads each file
// (convert.Normalize into config.Root): wrong kinds and unknown keys dropped, scalars converted to
// their field's type. The old pipeline does it per file before the merge; here it is done once after,
// for the comparison only.
func normalizeTree(v any) any {
	n, _ := convert.Normalize(config.Root{}, toDyn(v))
	return fromDyn(n)
}

func toDyn(v any) dyn.Value {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]dyn.Value, len(x))
		for k, c := range x {
			m[k] = toDyn(c)
		}
		return dyn.V(m)
	case []any:
		s := make([]dyn.Value, len(x))
		for i, c := range x {
			s[i] = toDyn(c)
		}
		return dyn.V(s)
	case nil:
		return dyn.NilValue
	}
	return dyn.V(v)
}

func fromDyn(v dyn.Value) any {
	switch v.Kind() {
	case dyn.KindMap:
		out := map[string]any{}
		for _, p := range v.MustMap().Pairs() {
			out[p.Key.MustString()] = fromDyn(p.Value)
		}
		return out
	case dyn.KindSequence:
		var out []any
		for _, c := range v.MustSequence() {
			out = append(out, fromDyn(c))
		}
		return out
	case dyn.KindInt:
		return v.MustInt()
	case dyn.KindNil, dyn.KindInvalid:
		return nil
	default:
	}
	return v.AsAny()
}

// runOld runs the old pipeline to the stage, as the corpus tool does (corpus main.go runOld): load,
// DefaultMutators, and at the target stage the selection of the target. The config is returned as
// its dynamic value, the tree the typed config is read from.
func runOld(ctx context.Context, p pair, st engine.Stage) (any, bool) {
	ctx = logdiag.InitContext(cmdio.MockDiscard(ctx))
	for k, v := range p.env {
		ctx = env.Set(ctx, k, v) //nolint:fatcontext // one value per variable, set once before the run
	}
	logdiag.SetCollect(ctx, true)
	b, err := bundle.Load(ctx, p.dir)
	if err != nil {
		return nil, true
	}
	switch {
	case st == engine.StageLoad:
		mutator.DefaultMutators(ctx, b)
	case !p.flagTarget:
		phases.LoadDefaultTarget(ctx, b)
	default:
		phases.LoadNamedTarget(ctx, b, p.target)
	}
	if logdiag.HasError(ctx) {
		return nil, true
	}
	return fromDyn(b.Config.Value()), false
}

func summarizeResults(stage string, results []pairResult) string {
	outcomes := map[string]int{}
	classes := map[string]int{}
	examples := map[string]string{}
	for _, r := range results {
		outcomes[r.outcome]++
		seen := map[string]bool{}
		for _, d := range r.diffs {
			c := diffClass(d)
			if !seen[c] {
				seen[c] = true
				classes[c]++
				if _, ok := examples[c]; !ok {
					examples[c] = r.name + ": " + d
				}
			}
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s: %d pairs\n", stage, len(results))
	for _, o := range []string{outMatch, outMatchNorm, outRuleOnly, outErrorPair, outDifference} {
		fmt.Fprintf(&sb, "  %-36s %d\n", o, outcomes[o])
	}
	keys := slices.Collect(maps.Keys(classes))
	slices.SortFunc(keys, func(a, b string) int {
		if classes[a] != classes[b] {
			return classes[b] - classes[a]
		}
		return strings.Compare(a, b)
	})
	for _, k := range keys {
		fmt.Fprintf(&sb, "  %4d %s\n       e.g. %s\n", classes[k], k, examples[k])
	}
	return sb.String()
}

// diffClass is a difference without its values, cut to a length that groups like differences.
func diffClass(d string) string {
	if i := strings.Index(d, " oracle="); i >= 0 {
		d = d[:i]
	}
	if i := strings.Index(d, " new="); i >= 0 {
		d = d[:i]
	}
	return d[:min(len(d), 140)]
}
