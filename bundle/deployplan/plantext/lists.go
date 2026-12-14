package plantext

import (
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
)

// collectionContext is the number of unchanged entries shown on each side of a
// change in a list or an object long enough to be cut.
const collectionContext = 1

// diffCollections renders two lists, or two objects, entry by entry: the items
// of a list, the keys of an object. Entries that did not change are matched
// first, so that an inserted or removed item is highlighted whole even when its
// neighbors share text with it, as addresses or scopes do. A list item that
// replaces a similar one, and the value of a key on both sides, is compared
// inside like any value; otherwise an entry is highlighted whole. When the
// values are long, the unchanged entries far from a change are replaced with
// an ellipsis. It reports false unless both values are lists or both objects.
func diffCollections(before, after value) (beforeSpans, afterSpans line, ok bool) {
	var steps []step
	var open, closing string
	switch a := before.raw.(type) {
	case []any:
		b, isList := after.raw.([]any)
		if !isList {
			return nil, nil, false
		}
		steps, open, closing = listSteps(a, b), "[", "]"
	case map[string]any:
		b, isObject := after.raw.(map[string]any)
		if !isObject {
			return nil, nil, false
		}
		steps, open, closing = objectSteps(a, b), "{", "}"
	default:
		return nil, nil, false
	}

	shared := false
	for _, s := range steps {
		shared = shared || s.unchanged || s.edited
	}
	if !shared {
		// Nothing in common: one value replaced by another.
		beforeSpans, afterSpans = wholeValues(before, after)
		return beforeSpans, afterSpans, true
	}
	if max(len([]rune(before.text)), len([]rune(after.text))) > elideOver {
		steps = elideSteps(steps)
	}
	return joinSide(steps, open, closing, func(s step) line { return s.before }),
		joinSide(steps, open, closing, func(s step) line { return s.after }), true
}

// step is one entry of the two values: on both sides (unchanged, or edited
// inside), or on one side only (before or after is nil). A step with neither
// stands for unchanged entries left out.
type step struct {
	before, after line
	unchanged     bool
	edited        bool
	elided        bool
}

// listSteps matches the items of two lists that did not change; between them,
// a removed and an added item that are similar make one edited item.
func listSteps(a, b []any) []step {
	aItems, bItems := flowValues(a), flowValues(b)
	aTexts, bTexts := texts(aItems), texts(bItems)
	blocks := appendMatches(nil, aTexts, bTexts, 0, len(aTexts), 0, len(bTexts), 1)

	var steps []step
	i, j := 0, 0
	for _, m := range append(blocks, match{len(aItems), len(bItems), 0}) {
		removed, added := aItems[i:m.i], bItems[j:m.j]
		for k := range max(len(removed), len(added)) {
			switch {
			case k < len(removed) && k < len(added) && similarValues(removed[k], added[k]):
				spansA, spansB := diffValues(removed[k], added[k])
				steps = append(steps, step{before: spansA, after: spansB, edited: true})
			default:
				if k < len(removed) {
					steps = append(steps, step{before: line{{removed[k].truncated(maxValueWidth), styleBoldRed}}})
				}
				if k < len(added) {
					steps = append(steps, step{after: line{{added[k].truncated(maxValueWidth), styleBoldGreen}}})
				}
			}
		}
		for k := range m.n {
			common := line{{aItems[m.i+k].truncated(maxValueWidth), styleNone}}
			steps = append(steps, step{before: common, after: common, unchanged: true})
		}
		i, j = m.i+m.n, m.j+m.n
	}
	return steps
}

// objectSteps goes through the keys of two objects in order. A key on both
// sides with different values is edited: its value is compared inside when it
// can be, and highlighted whole otherwise, so that a number reads 600 → 3600,
// not with one digit highlighted.
func objectSteps(a, b map[string]any) []step {
	union := maps.Clone(a)
	maps.Copy(union, b)
	keys := slices.Sorted(maps.Keys(union))

	var steps []step
	for _, key := range keys {
		va, inA := a[key]
		vb, inB := b[key]
		keySpan := span{flowKey(key) + ": ", styleNone}
		var x, y value
		if inA {
			x = entryValue(key, va)
		}
		if inB {
			y = entryValue(key, vb)
		}
		switch {
		case inA && inB && x.text == y.text:
			common := line{keySpan, {x.truncated(maxValueWidth), styleNone}}
			steps = append(steps, step{before: common, after: common, unchanged: true})
		case inA && inB && similarValues(x, y):
			spansA, spansB := diffValues(x, y)
			steps = append(steps, step{before: append(line{keySpan}, spansA...), after: append(line{keySpan}, spansB...), edited: true})
		case inA && inB:
			steps = append(steps, step{
				before: line{keySpan, {x.truncated(maxValueWidth), styleBoldRed}},
				after:  line{keySpan, {y.truncated(maxValueWidth), styleBoldGreen}},
				edited: true,
			})
		case inA:
			steps = append(steps, step{before: line{{keySpan.text + x.truncated(maxValueWidth), styleBoldRed}}})
		default:
			steps = append(steps, step{after: line{{keySpan.text + y.truncated(maxValueWidth), styleBoldGreen}}})
		}
	}
	return steps
}

// flowKey prints a key of an object as writeFlow does.
func flowKey(key string) string {
	if isPlainKey(key) {
		return key
	}
	return quote(key)
}

// entryValue is the value of a key of an object as writeFlow prints it: the
// value of a key that holds a credential is not shown.
func entryValue(key string, raw any) value {
	if deployplan.IsPlaintextCredential(key) {
		return value{raw: hiddenText, present: true, text: hiddenText}
	}
	return flowValues([]any{raw})[0]
}

func flowValues(raw []any) []value {
	values := make([]value, len(raw))
	for k, item := range raw {
		var text strings.Builder
		writeFlow(&text, item)
		values[k] = value{raw: item, present: true, text: text.String()}
	}
	return values
}

func texts(values []value) []string {
	result := make([]string, len(values))
	for k, v := range values {
		result[k] = v.text
	}
	return result
}

// similarValues reports whether two values read as an edit of one value, like
// "team-security" and "team-secops", rather than one replaced by another.
// Numbers and booleans are never compared inside, as in diffValues.
func similarValues(a, b value) bool {
	if !isComparedInside(a.raw) || !isComparedInside(b.raw) {
		return false
	}
	ra, rb := []rune(a.text), []rune(b.text)
	return similar(matchingBlocks(ra, rb), ra, rb)
}

func isComparedInside(raw any) bool {
	_, isString := raw.(string)
	return isString || isComposite(raw)
}

// elideSteps replaces each run of unchanged entries with an ellipsis, except
// collectionContext entries next to each change. Both sides are printed from
// the same steps, so they are cut at the same entries.
func elideSteps(steps []step) []step {
	var result []step
	start := 0
	for start < len(steps) {
		if !steps[start].unchanged {
			result = append(result, steps[start])
			start++
			continue
		}
		end := start
		for end < len(steps) && steps[end].unchanged {
			end++
		}
		keepBefore, keepAfter := collectionContext, collectionContext
		if start == 0 {
			keepBefore = 0
		}
		if end == len(steps) {
			keepAfter = 0
		}
		if end-start <= keepBefore+keepAfter+1 {
			// Leaving out a single entry saves no space.
			result = append(result, steps[start:end]...)
		} else {
			result = append(result, steps[start:start+keepBefore]...)
			result = append(result, step{elided: true})
			result = append(result, steps[end-keepAfter:end]...)
		}
		start = end
	}
	return result
}

// joinSide prints one side of the steps in the flow style.
func joinSide(steps []step, open, closing string, side func(step) line) line {
	spans := line{{open, styleNone}}
	first := true
	for _, s := range steps {
		entry := side(s)
		if !s.elided && entry == nil {
			continue
		}
		if !first {
			spans = append(spans, span{", ", styleNone})
		}
		first = false
		if s.elided {
			spans = append(spans, span{ellipsis, styleDim})
			continue
		}
		spans = append(spans, entry...)
	}
	return append(spans, span{closing, styleNone})
}
