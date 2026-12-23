package mutator

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// Each on_value_change is stored in triggers_state under its unresolved expression,
// so the plan names the watch that changed. Variable resolution of resources runs
// once for YAML resources and again for resources a Python mutator added or
// changed, so the expressions are recorded around each run:
// SnapshotJobRunValueTriggers before it and RecordJobRunValueTriggers after it. The
// trigger index pairs an expression with its value only within one resolution;
// afterwards ResolveJobRunValueTriggers pairs them by value, so Python may add,
// remove and reorder triggers.

var jobRunsPattern = dyn.NewPattern(dyn.Key("resources"), dyn.Key("job_runs"), dyn.AnyKey())

// forEachValueTrigger calls fn with the on_value_change of every lifecycle.triggers
// entry that sets it. Missing keys are skipped per job_run and trigger, unlike in a
// pattern ending in on_value_change, where the first missing key stops the walk.
func forEachValueTrigger(b *bundle.Bundle, fn func(name string, index int, value dyn.Value) error) error {
	_, err := dyn.MapByPattern(b.Config.Value(), jobRunsPattern, func(p dyn.Path, jr dyn.Value) (dyn.Value, error) {
		triggers, ok := jr.Get("lifecycle").Get("triggers").AsSequence()
		if !ok {
			return jr, nil
		}
		for i, trigger := range triggers {
			value := trigger.Get("on_value_change")
			if value.Kind() == dyn.KindInvalid || value.Kind() == dyn.KindNil {
				continue
			}
			if err := fn(p[2].Key(), i, value); err != nil {
				return jr, fmt.Errorf("%s.lifecycle.triggers[%d].on_value_change: %w", p, i, err)
			}
		}
		return jr, nil
	})
	return err
}

// encodeTriggerValue renders a resolved on_value_change as the string stored in state.
// A scalar is rendered as normalization to a string would render it: a number keeps its
// source text, so 3.10 stays 3.10. A map or a list is stored as JSON with sorted keys,
// so reordering keys in YAML does not re-fire.
func encodeTriggerValue(v dyn.Value) (string, error) {
	if text, ok := v.SourceText(); ok {
		return text, nil
	}

	switch v.Kind() {
	case dyn.KindMap, dyn.KindSequence:
		out, err := json.Marshal(jsonValue(v))
		return string(out), err
	case dyn.KindString:
		return v.MustString(), nil
	case dyn.KindBool:
		return strconv.FormatBool(v.MustBool()), nil
	case dyn.KindInt:
		return strconv.FormatInt(v.MustInt(), 10), nil
	case dyn.KindFloat:
		return strconv.FormatFloat(v.MustFloat(), 'f', -1, 64), nil
	case dyn.KindTime:
		return v.MustTime().String(), nil
	default:
		return "", fmt.Errorf("unsupported value of kind %s", v.Kind())
	}
}

// legacyEncodeTriggerValue renders a resolved on_value_change as earlier CLI versions
// stored it: they formatted a number written unquoted instead of keeping its source text.
func legacyEncodeTriggerValue(v dyn.Value) (string, error) {
	if legacy, ok := v.LegacyText(); ok {
		return legacy, nil
	}
	if _, ok := v.SourceText(); ok {
		return encodeTriggerValue(v.WithSourceText(""))
	}
	return encodeTriggerValue(v)
}

// jsonValue converts v for json.Marshal, which sorts map keys. Times become strings:
// dyn.Time has no JSON encoding of its own.
func jsonValue(v dyn.Value) any {
	switch v.Kind() {
	case dyn.KindMap:
		m := v.MustMap()
		out := make(map[string]any, m.Len())
		for _, pair := range m.Pairs() {
			out[pair.Key.MustString()] = jsonValue(pair.Value)
		}
		return out
	case dyn.KindSequence:
		s := v.MustSequence()
		out := make([]any, len(s))
		for i, item := range s {
			out[i] = jsonValue(item)
		}
		return out
	case dyn.KindTime:
		return v.MustTime().String()
	default:
		return v.AsAny()
	}
}

type snapshotJobRunValueTriggers struct{}

// SnapshotJobRunValueTriggers records the unresolved on_value_change expressions.
// Must run right before variable resolution of resources, with
// RecordJobRunValueTriggers right after it.
func SnapshotJobRunValueTriggers() bundle.Mutator {
	return &snapshotJobRunValueTriggers{}
}

func (*snapshotJobRunValueTriggers) Name() string {
	return "SnapshotJobRunValueTriggers"
}

func (*snapshotJobRunValueTriggers) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	exprs := make(map[string]map[int]string)
	err := forEachValueTrigger(b, func(name string, index int, value dyn.Value) error {
		// Only a string can hold a reference; any other value is its own key.
		if s, ok := value.AsString(); ok {
			if exprs[name] == nil {
				exprs[name] = make(map[int]string)
			}
			exprs[name][index] = s
		}
		return nil
	})
	b.JobRunValueTriggerExpressions = exprs
	return diag.FromErr(err)
}

type recordJobRunValueTriggers struct{}

// RecordJobRunValueTriggers pairs each expression SnapshotJobRunValueTriggers recorded
// with the value it resolved to, in b.JobRunValueTriggers.
func RecordJobRunValueTriggers() bundle.Mutator {
	return &recordJobRunValueTriggers{}
}

func (*recordJobRunValueTriggers) Name() string {
	return "RecordJobRunValueTriggers"
}

func (*recordJobRunValueTriggers) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	exprs := b.JobRunValueTriggerExpressions
	b.JobRunValueTriggerExpressions = nil

	err := forEachValueTrigger(b, func(name string, index int, value dyn.Value) error {
		expr, ok := exprs[name][index]
		if !ok {
			return nil
		}
		encoded, err := encodeTriggerValue(value)
		if err != nil {
			return err
		}
		// An unchanged value is a literal, a deploy-time ${resources.*} reference, or a
		// value resolved by an earlier run, which already recorded its expression.
		recorded := b.JobRunValueTriggers[name][encoded]
		if encoded == expr || slices.Contains(recorded, expr) {
			return nil
		}
		if b.JobRunValueTriggers == nil {
			b.JobRunValueTriggers = make(map[string]map[string][]string)
		}
		if b.JobRunValueTriggers[name] == nil {
			b.JobRunValueTriggers[name] = make(map[string][]string)
		}
		b.JobRunValueTriggers[name][encoded] = append(recorded, expr)
		return nil
	})
	return diag.FromErr(err)
}

type resolveJobRunValueTriggers struct{}

// ResolveJobRunValueTriggers stores each job_run's on_value_change values in
// lifecycle.triggers_state, keyed by the expressions that resolved to them, where the
// planner compares them with the values stored when the run last fired. Two
// expressions that resolve to the same value both get it. More triggers with a value
// than expressions recorded for it means the rest are literals (or came from a
// variable holding the whole trigger list), which are their own key.
func ResolveJobRunValueTriggers() bundle.Mutator {
	return &resolveJobRunValueTriggers{}
}

func (*resolveJobRunValueTriggers) Name() string {
	return "ResolveJobRunValueTriggers"
}

func (*resolveJobRunValueTriggers) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	counts := make(map[string]map[string]int)
	// legacyValues maps, per job_run, an encoded value to the one earlier CLI versions
	// stored for it, for the values where the two differ.
	legacyValues := make(map[string]map[string]string)
	err := forEachValueTrigger(b, func(name string, _ int, value dyn.Value) error {
		encoded, err := encodeTriggerValue(value)
		if err != nil {
			return err
		}
		if counts[name] == nil {
			counts[name] = make(map[string]int)
		}
		counts[name][encoded]++

		legacy, err := legacyEncodeTriggerValue(value)
		if err != nil {
			return err
		}
		if legacy != encoded {
			if legacyValues[name] == nil {
				legacyValues[name] = make(map[string]string)
			}
			legacyValues[name][encoded] = legacy
		}
		return nil
	})
	if err != nil {
		return diag.FromErr(err)
	}

	b.JobRunLegacyValueTriggers = nil
	for name, byValue := range counts {
		byExpr := make(map[string]string)
		legacyByExpr := make(map[string]string)
		for value, count := range byValue {
			legacy := cmp.Or(legacyValues[name][value], value)
			exprs := b.JobRunValueTriggers[name][value]
			for _, expr := range exprs {
				byExpr[expr] = value
				legacyByExpr[expr] = legacy
			}
			if count > len(exprs) {
				byExpr[value] = value
				legacyByExpr[legacy] = legacy
			}
		}
		if len(legacyValues[name]) > 0 {
			if b.JobRunLegacyValueTriggers == nil {
				b.JobRunLegacyValueTriggers = make(map[string]map[string]string)
			}
			b.JobRunLegacyValueTriggers[name] = legacyByExpr
		}

		jr := b.Config.Resources.JobRuns[name]
		if jr == nil || jr.Lifecycle == nil {
			continue
		}
		if jr.Lifecycle.TriggersState == nil {
			jr.Lifecycle.TriggersState = &resources.JobRunTriggersState{}
		}
		jr.Lifecycle.TriggersState.OnValueChange = byExpr
	}
	return nil
}
