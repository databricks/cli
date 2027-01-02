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
	// Path is the path of the field in the resource.
	Path string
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

// EntryValues returns the values of each change of entry that deploy applies, the
// changes the plan lists without -v, in the order the plan lists them. Long values
// are cut around what differs between the old and the new value, as the plan cuts
// them when it does not show the remote value, and a reference that deploy
// resolves is printed as the reference.
func EntryValues(entry *deployplan.PlanEntry) ([]FieldValues, error) {
	tree, err := buildTree(entry.Changes, false)
	if err != nil {
		return nil, err
	}
	var refs map[string]string
	if entry.NewState != nil {
		refs = entry.NewState.Refs
	}
	var values []FieldValues
	return values, tree.collectValues(refs, &values)
}

func (n *node) collectValues(refs map[string]string, values *[]FieldValues) error {
	if n.change != nil {
		v, err := fieldValues(n.path, n.change, refs[n.path], len(n.children) > 0)
		if err != nil {
			return fmt.Errorf("%s: %w", n.path, err)
		}
		*values = append(*values, v)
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
	values, err := readChange(path, change, ref)
	if err != nil {
		return FieldValues{}, err
	}
	was, now := values.was, values.now
	result := FieldValues{
		Path:      path,
		Unchanged: was.present == now.present && was.text == now.text,
		Hidden:    values.hidden,
	}
	if result.Hidden || result.Unchanged || hasFieldsBelow {
		return result, nil
	}

	oldSpans, newSpans := oldNewSpans(was, now, ref)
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
