package mutator

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// Each on_value_change is stored in triggers_state under its unresolved expression,
// so the plan names the watch that changed. Variable resolution of resources runs
// once for YAML resources and again for resources a Python mutator added or
// changed, so the expressions are recorded around each run:
// SnapshotJobRunValueTriggers before it and RecordJobRunValueTriggers after it. The
// trigger index pairs an expression with its value only within one resolution;
// afterwards ResolveJobRunValueTriggers pairs them by value, so Python may add,
// remove and reorder triggers.

// forEachValueTrigger calls fn with the on_value_change of every lifecycle.triggers
// entry that sets it, per job_run in name order.
func forEachValueTrigger(b *bundle.Bundle, fn func(name string, index int, value structvar.View) error) error {
	view := b.Config.View()
	for _, name := range slices.Sorted(maps.Keys(b.Config.Resources.JobRuns)) {
		p := structpath.NewPath(nil, "resources", "job_runs", name)
		triggers := view.Lookup(structpath.NewPath(p, "lifecycle", "triggers"))
		if triggers.Kind() != structvar.KindSequence {
			continue
		}
		for i, trigger := range triggers.Sequence() {
			value := trigger.Get("on_value_change")
			if !value.IsValid() || value.Kind() == structvar.KindNil {
				continue
			}
			if err := fn(name, i, value); err != nil {
				return fmt.Errorf("%s.lifecycle.triggers[%d].on_value_change: %w", p.KeyString(), i, err)
			}
		}
	}
	return nil
}

// encodeTriggerValue renders a resolved on_value_change as the string stored in state.
// A scalar is rendered as conversion to a string would render it. A map or a list is
// stored as JSON with sorted keys, so reordering keys in YAML does not re-fire.
func encodeTriggerValue(v structvar.View) (string, error) {
	switch v.Kind() {
	case structvar.KindMap, structvar.KindSequence:
		out, err := json.Marshal(v.AsAny())
		return string(out), err
	case structvar.KindString, structvar.KindTime:
		s, _ := v.AsString()
		return s, nil
	case structvar.KindBool:
		b, _ := v.AsBool()
		return strconv.FormatBool(b), nil
	case structvar.KindInt:
		n, _ := v.AsInt()
		return strconv.FormatInt(n, 10), nil
	case structvar.KindFloat:
		f, _ := v.AsFloat()
		return strconv.FormatFloat(f, 'f', -1, 64), nil
	default:
		return "", fmt.Errorf("unsupported value of kind %s", v.Kind())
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
	err := forEachValueTrigger(b, func(name string, index int, value structvar.View) error {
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

	err := forEachValueTrigger(b, func(name string, index int, value structvar.View) error {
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
	err := forEachValueTrigger(b, func(name string, _ int, value structvar.View) error {
		encoded, err := encodeTriggerValue(value)
		if err != nil {
			return err
		}
		if counts[name] == nil {
			counts[name] = make(map[string]int)
		}
		counts[name][encoded]++
		return nil
	})
	if err != nil {
		return diag.FromErr(err)
	}

	for name, byValue := range counts {
		byExpr := make(map[string]string)
		for value, count := range byValue {
			exprs := b.JobRunValueTriggers[name][value]
			for _, expr := range exprs {
				byExpr[expr] = value
			}
			if count > len(exprs) {
				byExpr[value] = value
			}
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
