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
	outRuleError  = "oracle error from a rule check"
	outRuleOnly   = "match except rule-written fields"
	outDifference = "differ"
)

type pairResult struct {
	name    string
	outcome string
	// diffs are the differences left after normalization and the known rule fields; rules the rule
	// classes of the fields that differ only by a rule.
	diffs []string
	rules []string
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
	// oracleErr is the oracle's first error; ruleErr says every error of the interpreter is a check
	// of a spec rule, which the merge does not run.
	var oracleErr string
	ruleErr := true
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
			if d.Severity == diag.Error {
				if oracleErr == "" {
					oracleErr = d.Summary
				}
				ruleErr = ruleErr && d.Rule.Line > 0
			}
		}
	case "old":
		want, oracleErr = runOld(context.Background(), p, st) //nolint:gocritic // a worker goroutine of the test, which has no test context of its own
		ruleErr = false
	}
	got, err := Load(p.dir, schema, Options{SelectTarget: st == engine.StageTarget, Target: p.target})
	var newErr string
	var gotTree any
	if err != nil {
		newErr = firstLine(err.Error())
	} else {
		gotTree = toTree(got.Merged)
		for _, d := range got.Diags {
			if d.Severity == diag.Error && newErr == "" {
				newErr = d.Summary
			}
		}
	}
	switch {
	case oracleErr != "" && newErr != "":
		res.outcome = outErrorPair
		return res
	case oracleErr != "" && ruleErr:
		res.outcome = outRuleError
		res.diffs = []string{"rule check: " + oracleErr}
		return res
	case oracleErr != "":
		res.outcome = outDifference
		res.diffs = []string{"error only in the oracle: " + oracleErr}
		return res
	case newErr != "":
		res.outcome = outDifference
		res.diffs = []string{"error only in the stream merge: " + newErr}
		return res
	}
	if len(treeDiff(want, gotTree)) == 0 {
		res.outcome = outMatch
		return res
	}
	diffs := treeDiff(want, normalizeTree(gotTree))
	diffs = slices.DeleteFunc(diffs, normalizationLeft)
	if len(diffs) == 0 {
		res.outcome = outMatchNorm
		return res
	}
	for _, d := range diffs {
		if c := ruleWritten(d); c != "" {
			res.rules = append(res.rules, c)
		} else {
			res.diffs = append(res.diffs, d)
		}
	}
	res.outcome = outDifference
	if len(res.diffs) == 0 {
		res.outcome = outRuleOnly
	}
	return res
}

// normalizationLeft reports a difference that the per-file normalization makes and the comparison's
// one normalization after the merge does not: an explicit null that the oracle reads as absent (a
// top-level null) or as an empty struct (a variable or a script written with no value), and a zero
// value that the old pipeline's typed config drops.
func normalizationLeft(d string) bool {
	f := strings.Fields(d)
	switch {
	case f[0] == "only-new" && (strings.HasSuffix(d, "new=<nil>") || strings.HasSuffix(d, `new=""`) || strings.HasSuffix(d, "new=map[string]interface {}{}")):
		return true
	case f[0] == "value" && strings.HasSuffix(d, "oracle=map[string]interface {}{} new=<nil>"):
		return true
	}
	return false
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// ruleWritten is the rule of the load or target-selection phase that writes the field of a
// difference, "" for none: the include list replaced by the files it named, the default target of a
// bundle without targets (DefineDefaultTarget), and the old names folded into new ones (environments,
// compute_id).
func ruleWritten(d string) string {
	f := strings.Fields(d)
	p := f[1]
	switch {
	case p == "include" || strings.HasPrefix(p, "include."):
		return "include list replaced by the included files"
	case (p == "targets" || strings.HasPrefix(p, "targets.*")) && f[0] == "only-oracle":
		return "default target added"
	case p == "environments" || strings.HasPrefix(p, "environments."):
		return "environments folded into targets"
	case strings.HasSuffix(p, "compute_id") || strings.HasSuffix(p, "cluster_id"):
		return "compute_id folded into cluster_id"
	}
	return ""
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
func runOld(ctx context.Context, p pair, st engine.Stage) (any, string) {
	ctx = logdiag.InitContext(cmdio.MockDiscard(ctx))
	for k, v := range p.env {
		ctx = env.Set(ctx, k, v) //nolint:fatcontext // one value per variable, set once before the run
	}
	logdiag.SetCollect(ctx, true)
	b, err := bundle.Load(ctx, p.dir)
	if err != nil {
		return nil, err.Error()
	}
	switch {
	case st == engine.StageLoad:
		mutator.DefaultMutators(ctx, b)
	case !p.flagTarget:
		phases.LoadDefaultTarget(ctx, b)
	default:
		phases.LoadNamedTarget(ctx, b, p.target)
	}
	for _, d := range logdiag.FlushCollected(ctx) {
		if d.Severity == diag.Error {
			return nil, d.Summary
		}
	}
	return fromDyn(b.Config.Value()), ""
}

func summarizeResults(stage string, results []pairResult) string {
	outcomes := map[string]int{}
	rules := map[string]int{}
	classes := map[string]int{}
	examples := map[string]string{}
	for _, r := range results {
		outcomes[r.outcome]++
		seen := map[string]bool{}
		for _, c := range r.rules {
			if !seen["rule "+c] {
				seen["rule "+c] = true
				rules[c]++
			}
		}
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
	for _, o := range []string{outMatch, outMatchNorm, outRuleOnly, outErrorPair, outRuleError, outDifference} {
		fmt.Fprintf(&sb, "  %-36s %d\n", o, outcomes[o])
	}
	for _, c := range slices.Sorted(maps.Keys(rules)) {
		fmt.Fprintf(&sb, "    rule-written: %4d %s\n", rules[c], c)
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
