package plantext

import (
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
)

// FieldValues are the old and the new value of one changed field as "bundle plan"
// prints them, for a record of the plan that shows the same values, such as the
// deployment history. They never include the remote value.
type FieldValues struct {
	// Old is the value of the last deploy and New the value in the config, nil
	// when the field is not set on that side. Both are nil when Hidden.
	Old, New *string
	// Hidden is set when the plan prints "(value not shown)" for the field.
	Hidden bool
	// Unchanged is set when the old and the new value are the same: only the
	// workspace changed the field.
	Unchanged bool
}

// ChangeValues returns the values of the change at path in entry. Long values
// are cut around what differs between the old and the new value, as the plan
// cuts them when it does not show the remote value, and a reference that
// deploy resolves is printed as the reference.
func ChangeValues(entry *deployplan.PlanEntry, path string) (FieldValues, error) {
	change := entry.Changes[path]
	was, err := newValue(change.Old)
	if err != nil {
		return FieldValues{}, err
	}
	now, err := newValue(change.New)
	if err != nil {
		return FieldValues{}, err
	}
	ref := ""
	if entry.NewState != nil {
		ref = entry.NewState.Refs[path]
	}
	if ref != "" {
		now = value{raw: ref, present: true, text: quote(ref)}
	}
	// The remote value is read only for the planner's redaction, which can mark
	// it alone.
	remoteVal, err := newValue(change.Remote)
	if err != nil {
		return FieldValues{}, err
	}

	result := FieldValues{Unchanged: was.present == now.present && was.text == now.text}
	if deployplan.IsPlaintextCredential(path) || deployplan.IsRedacted(was.raw) || deployplan.IsRedacted(now.raw) || deployplan.IsRedacted(remoteVal.raw) {
		result.Hidden = true
		return result, nil
	}

	var oldSpans, newSpans line
	switch {
	case result.Unchanged:
		// The plan shows the value once; nothing changed in the config to record.
		return result, nil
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
		old := oldSpans.text()
		result.Old = &old
	}
	if now.present {
		changed := newSpans.text()
		result.New = &changed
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
