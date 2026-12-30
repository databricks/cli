package plantext

import (
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
)

// FieldValues are the old and the new value of one changed field as "bundle plan"
// prints them, for a record of the plan that shows the same values, such as the
// deployment history. They never include the remote value.
type FieldValues struct {
	// Old is the value of the last deploy and New the value in the config, nil
	// when the field is not set on that side. Both are nil when Hidden, and for a
	// field the plan prints as a group of the changed fields below it.
	Old, New *string
	// Hidden is set when the plan prints "(value not shown)" for the field.
	Hidden bool
	// Unchanged is set when the old and the new value are the same: only the
	// workspace changed the field.
	Unchanged bool
}

// EntryValues returns, by path, the values of each change of entry that deploy
// applies, the changes the plan lists without -v. Long values are cut around what
// differs between the old and the new value, as the plan cuts them when it does
// not show the remote value, and a reference that deploy resolves is printed as
// the reference.
func EntryValues(entry *deployplan.PlanEntry) (map[string]FieldValues, error) {
	tree, err := buildTree(entry.Changes, false)
	if err != nil {
		return nil, err
	}
	var refs map[string]string
	if entry.NewState != nil {
		refs = entry.NewState.Refs
	}
	values := map[string]FieldValues{}
	return values, tree.collectValues(refs, values)
}

func (n *node) collectValues(refs map[string]string, values map[string]FieldValues) error {
	if n.change != nil {
		v, err := fieldValues(n.path, n.change, refs[n.path], len(n.children) > 0)
		if err != nil {
			return fmt.Errorf("%s: %w", n.path, err)
		}
		values[n.path] = v
	}
	for _, c := range n.children {
		if err := c.collectValues(refs, values); err != nil {
			return err
		}
	}
	return nil
}

// fieldValues is the values of one change, as fieldLines prints them.
func fieldValues(path string, change *deployplan.ChangeDesc, ref string, hasFieldsBelow bool) (FieldValues, error) {
	was, err := newValue(change.Old)
	if err != nil {
		return FieldValues{}, err
	}
	now, err := newValue(change.New)
	if err != nil {
		return FieldValues{}, err
	}
	if ref != "" {
		now = value{raw: ref, present: true, text: quote(ref)}
	}
	result := FieldValues{
		Unchanged: was.present == now.present && was.text == now.text,
		// The planner can redact the remote value alone.
		Hidden: deployplan.IsPlaintextCredential(path) || deployplan.IsRedacted(was.raw) || deployplan.IsRedacted(now.raw) || deployplan.IsRedacted(change.Remote),
	}
	if result.Hidden || result.Unchanged || hasFieldsBelow {
		return result, nil
	}

	var oldSpans, newSpans line
	switch {
	case was.present && now.present && ref != "":
		oldSpans, newSpans = wholeValues(was, now)
	case was.present && now.present:
		oldSpans, newSpans = diffValues(was, now)
	case now.present:
		newSpans = line{{now.truncated(maxValueWidth), styleNone}}
	case was.present:
		oldSpans = line{{was.truncated(maxValueWidth), styleNone}}
	}
	if was.present {
		result.Old = new(oldSpans.text())
	}
	if now.present {
		result.New = new(newSpans.text())
	}
	return result, nil
}

// text returns l as printed without colors.
func (l line) text() string {
	var text strings.Builder
	for _, s := range l {
		text.WriteString(s.text)
	}
	return text.String()
}
