// Package plantext renders a deployment plan as text for "bundle plan": one line
// per resource that changes and, below it, the fields that change with their
// values.
package plantext

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/cmdio"
)

const (
	// A field is shown on one line, "name: old → new", only when each of its
	// values is at most maxInlineValue columns wide and the line at most
	// maxLineWidth. Longer values are easier to compare one below the other.
	// The limits do not depend on the terminal, so that a terminal, a pipe and
	// a CI log show the same plan.
	maxInlineValue = 30
	maxLineWidth   = 100

	// maxValueWidth limits a value that is shown whole, and maxChangedPart one
	// differing part of a value. They keep a large value (a dashboard, a query)
	// from flooding the plan; a path or a sentence fits.
	maxValueWidth  = 160
	maxChangedPart = 160

	// elideOver is the length above which the text that the old and the new
	// value share is cut down to elideContext characters around each difference.
	elideOver    = 60
	elideContext = 24

	ellipsis = "…"
	arrow    = "→"
)

// style says how a span is shown on a terminal with colors. The text of the plan
// is complete without them: nothing is told by color alone.
type style int

const (
	styleNone style = iota
	// styleFaint is for field names, which are read after the values.
	styleFaint
	// styleDim is for notes and elided text.
	styleDim
	styleBold
	styleGreen
	styleYellow
	styleRed
	// The bold colors mark the part of a value that differs, and the sign of a
	// field that forces a recreate (red).
	styleBoldGreen
	styleBoldRed
)

type span struct {
	text  string
	style style
}

type line []span

func (s span) width() int {
	return cmdio.Width(s.text)
}

func (l line) width() int {
	n := 0
	for _, s := range l {
		n += s.width()
	}
	return n
}

// Options say how Render lays out the plan.
type Options struct {
	Detail Detail
}

// Detail is how much of each changing resource Render shows.
type Detail int

const (
	// Fields shows each resource with the fields that change.
	Fields Detail = iota
	// Resources shows one line per resource that changes in the workspace.
	Resources
	// SkippedFields is Fields plus the changes the plan skips, with their
	// reason, also under resources that do not change.
	SkippedFields
)

// Render writes the resources of the plan that change to w, with their changed
// fields when opts.Detail is Fields. It reports whether it wrote anything.
func Render(ctx context.Context, w io.Writer, plan *deployplan.Plan, opts Options) (bool, error) {
	lines, err := planLines(plan, opts.Detail)
	if err != nil {
		return false, err
	}
	var out strings.Builder
	for _, l := range lines {
		// Spans of one style that follow one another are painted as one, which
		// keeps the escape codes few.
		run := span{}
		for _, s := range l {
			if s.style != run.style {
				out.WriteString(paint(ctx, run))
				run = span{style: s.style}
			}
			run.text += s.text
		}
		out.WriteString(paint(ctx, run))
		out.WriteString("\n")
	}
	_, err = io.WriteString(w, out.String())
	return len(lines) > 0, err
}

func paint(ctx context.Context, s span) string {
	switch s.style {
	case styleFaint:
		return cmdio.Faint(ctx, s.text)
	case styleDim:
		return cmdio.HiBlack(ctx, s.text)
	case styleBold:
		return cmdio.Bold(ctx, s.text)
	case styleGreen:
		return cmdio.Green(ctx, s.text)
	case styleYellow:
		return cmdio.Yellow(ctx, s.text)
	case styleRed:
		return cmdio.Red(ctx, s.text)
	// Each helper ends with a full reset, so two of them combine only around
	// the same text.
	case styleBoldGreen:
		return cmdio.Bold(ctx, cmdio.Green(ctx, s.text))
	case styleBoldRed:
		return cmdio.Bold(ctx, cmdio.Red(ctx, s.text))
	default:
		return s.text
	}
}

func planLines(plan *deployplan.Plan, detail Detail) ([]line, error) {
	var lines []line
	previousHadFields := false
	for _, action := range plan.GetActions() {
		entry := plan.Plan[action.ResourceKey]
		if !isShown(entry, detail) {
			continue
		}
		var fields []line
		if detail != Resources && (showsFields(entry.Action) || entry.Action == deployplan.Skip) {
			var err error
			fields, err = entryFieldLines(entry, detail == SkippedFields)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", action.ResourceKey, err)
			}
		}
		// An empty line sets a resource with fields apart from its neighbors.
		if len(lines) > 0 && (previousHadFields || len(fields) > 0) {
			lines = append(lines, nil)
		}
		lines = append(lines, headerLine(action.ResourceKey, entry))
		lines = append(lines, fields...)
		previousHadFields = len(fields) > 0
	}
	return lines, nil
}

// isShown reports whether the entry is part of the text plan. An entry that
// changes nothing in the workspace is shown only with -v: a skip that has
// changes, and a resource that moves to a new ID with its renamed parent, whose
// config the user did change.
func isShown(entry *deployplan.PlanEntry, detail Detail) bool {
	if entry.Action == deployplan.Skip {
		return detail == SkippedFields && len(entry.Changes) > 0
	}
	if entry.IsStateOnly() {
		return detail == SkippedFields && isRekey(entry)
	}
	return true
}

// entryFieldLines renders the changed fields of an entry, below its header.
// verbose adds the skipped changes and the planner's reasons.
func entryFieldLines(entry *deployplan.PlanEntry, verbose bool) ([]line, error) {
	tree, err := buildTree(entry.Changes, verbose)
	if err != nil {
		return nil, err
	}
	var refs map[string]string
	if entry.NewState != nil {
		refs = entry.NewState.Refs
	}
	var lines []line
	if tree.change != nil {
		lines, err = fieldLines("  ", "", tree.change, fieldOptions{ref: refs[tree.path], hasFieldsBelow: len(tree.children) > 0, verbose: verbose})
		if err != nil {
			return nil, err
		}
	}
	below, err := nodeLines(tree, 1, refs, verbose)
	if err != nil {
		return nil, err
	}
	return append(lines, below...), nil
}

func isRekey(entry *deployplan.PlanEntry) bool {
	return entry.StateOnly && entry.Action == deployplan.UpdateWithID
}

// showsFields reports whether the fields of a resource are listed. For a create
// or a delete every field would be, which hides the changes around it.
func showsFields(action deployplan.ActionType) bool {
	switch action {
	case deployplan.Update, deployplan.UpdateWithID, deployplan.Resize, deployplan.Recreate:
		return true
	default:
		return false
	}
}

func headerLine(resourceKey string, entry *deployplan.PlanEntry) line {
	verb := entry.Action.StringShort()
	key := strings.TrimPrefix(resourceKey, "resources.")
	if isRekey(entry) {
		return line{{verb + " " + key, styleFaint}, {" ", styleNone}, {"(state only)", styleDim}}
	}
	return line{{verb, verbStyle(entry.Action)}, {" ", styleNone}, {key, styleBold}}
}

// verbStyle shows every action in bold, and colors the ones that add or
// delete a resource, so that they stand out among the updates.
func verbStyle(action deployplan.ActionType) style {
	switch action {
	case deployplan.Create:
		return styleBoldGreen
	case deployplan.Delete, deployplan.Recreate:
		return styleBoldRed
	case deployplan.Update, deployplan.UpdateWithID, deployplan.Resize:
		return styleBold
	case deployplan.Skip:
		return styleFaint
	default:
		return styleNone
	}
}

// nodeLines renders the nodes below n. refs holds, by change path, the
// references in the new value that are resolved only during deploy.
func nodeLines(n *node, depth int, refs map[string]string, verbose bool) ([]line, error) {
	var lines []line
	indent := strings.Repeat("  ", depth)
	for _, c := range n.children {
		if c.change == nil {
			lines = append(lines, append(signSpans(indent, groupSign(c), false), span{c.label + ":", styleFaint}))
		} else {
			field, err := fieldLines(indent, c.label, c.change, fieldOptions{ref: refs[c.path], hasFieldsBelow: len(c.children) > 0, verbose: verbose})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", c.label, err)
			}
			lines = append(lines, field...)
		}
		below, err := nodeLines(c, depth+1, refs, verbose)
		if err != nil {
			return nil, err
		}
		lines = append(lines, below...)
	}
	return lines, nil
}

// fieldLines renders one changed field. On one line, "~ name: old → new (notes)":
// the arrow goes from the value of the last deploy to the value in the config,
// and the remote value is the first note, shown when it differs from the last
// deploy. A field that does not fit on one line has a line for each value
// instead: "-" old, "+" new ("=" unchanged)
// and "@" remote. The last note says when the change does more than update the
// field, and the sign whether deploy sets, removes or changes it.
//
// An empty name is the whole value of the resource, shown without a name.
func fieldLines(indent, name string, change *deployplan.ChangeDesc, opts fieldOptions) ([]line, error) {
	was, err := newValue(change.Old)
	if err != nil {
		return nil, err
	}
	now, err := newValue(change.New)
	if err != nil {
		return nil, err
	}
	if opts.ref != "" {
		// The plan holds a placeholder for a value that deploy resolves; the
		// reference says what it will be.
		now = value{raw: opts.ref, present: true, text: quote(opts.ref)}
	}
	remoteVal, err := newValue(change.Remote)
	if err != nil {
		return nil, err
	}
	if isContentHash(remoteVal.raw) && !isContentHash(was.raw) {
		// The remote reports a digest of the content (hashed_fields) while the
		// state holds the content: they always differ, and the plan does not act
		// on the remote value.
		remoteVal = was
	}
	hasFieldsBelow := opts.hasFieldsBelow
	hidden := isHidden(name) || isRedacted(was.raw) || isRedacted(now.raw) || isRedacted(remoteVal.raw)

	// label says what the change does beyond updating the field; it is the
	// last note.
	label := ""
	var notes []line
	switch {
	case change.Action == deployplan.Recreate:
		label = "forces recreate"
	case change.Reason == deployplan.ReasonParentRenamed:
		// The backend moves the resource with its parent: this field changes
		// without a request of its own.
		notes = append(notes, line{{"parent renamed", styleDim}})
	case change.Action == deployplan.UpdateWithID:
		label = "changes ID"
	}

	// The remote value is compared with the value deploy sets: the parts deploy
	// removes from the workspace are marked on the remote value, and the parts it
	// adds on the config value. A long value is cut around what differs.
	remoteSpans := line{{remoteVal.truncated(maxValueWidth), styleNone}}
	configSpans := line{{now.truncated(maxValueWidth), styleNone}}
	if remoteVal.present && now.present && remoteVal.text != now.text {
		remoteSpans, configSpans = diffValues(remoteVal, now)
	}

	// When the config and the workspace both changed the value since the last
	// deploy, and it is long enough to be cut, the three values are cut at the
	// same places.
	var threeOld, threeNew line
	three := false
	// Lists are compared item by item, which lines them up already.
	_, isList := now.raw.([]any)
	if !isList && !hasFieldsBelow && opts.ref == "" && was.present && now.present && remoteVal.present &&
		was.text != now.text && remoteVal.text != now.text && remoteVal.text != was.text &&
		max(len([]rune(was.text)), len([]rune(now.text)), len([]rune(remoteVal.text))) > elideOver {
		var threeRemote line
		threeOld, threeNew, threeRemote, three = diffThree(was, now, remoteVal)
		if three {
			remoteSpans = threeRemote
		}
	}

	var oldSpans, newSpans line
	unchanged := was.present && now.present && was.text == now.text
	switch {
	case hasFieldsBelow:
	case unchanged:
		// Only the remote value differs: the config value is shown once.
		newSpans = configSpans
	case was.present && now.present && opts.ref != "":
		// The value is known only after deploy: there is no edit to point at.
		oldSpans, newSpans = wholeValues(was, now)
	case three:
		oldSpans, newSpans = threeOld, threeNew
	case was.present && now.present:
		oldSpans, newSpans = diffValues(was, now)
	case now.present:
		newSpans = line{{now.truncated(maxValueWidth), styleNone}}
	case was.present:
		oldSpans = line{{was.truncated(maxValueWidth), styleNone}}
	}

	// A field that the remote does not return (input-only) has no remote value
	// on any side, which is not a difference. When the config did not change,
	// though, the plan acts only because of the remote value, so its absence is
	// then the difference to show.
	// A workspace that already has the config value is left as it is: its
	// value would only repeat the config's.
	remoteHasConfig := remoteVal.present && now.present && remoteVal.text == now.text
	showRemote := !hidden && !remoteHasConfig && remoteVal.text != was.text && (remoteVal.present || was.text == now.text || hasFieldsBelow)
	var remote line
	if showRemote {
		remote = remoteSpans
		if !remoteVal.present {
			remote = line{{"not set", styleDim}}
		}
	}

	switch {
	case change.Action == deployplan.Skip:
		skipped := "skipped"
		if change.Reason != "" {
			skipped += ": " + change.Reason
		}
		notes = append(notes, line{{skipped, styleDim}})
	case opts.verbose && change.Reason != "" && change.Reason != deployplan.ReasonParentRenamed:
		// Why the planner chose the action, such as why a field forces a
		// recreate (immutable, id_field, parent). A renamed parent is noted already.
		notes = append(notes, line{{"reason: " + change.Reason, styleDim}})
	}
	if label != "" {
		notes = append(notes, line{{label, styleDim}})
	}

	sign := fieldSign(change, was, now, remoteVal, hasFieldsBelow, showRemote)
	head := append(signSpans(indent, sign, change.Action == deployplan.Recreate), span{name + ":", styleFaint})
	if name == "" {
		// The space that follows the sign comes with the value.
		head = head[:2]
	}
	if hidden {
		oldSpans, newSpans = nil, line{{hiddenText, styleDim}}
	}
	if change.Action == deployplan.Skip {
		// Deploy leaves the field as it is: the whole line is shown faint.
		head, oldSpans, newSpans, remote = head.restyled(styleFaint), oldSpans.restyled(styleFaint), newSpans.restyled(styleFaint), remote.restyled(styleFaint)
	}

	// On one line, the remote value is the first note.
	inlineNotes := notes
	if showRemote {
		inlineNotes = append([]line{append(line{{"remote: ", styleDim}}, remote...)}, notes...)
	}
	single := append(line{}, head...)
	switch {
	case len(oldSpans) > 0 && len(newSpans) > 0:
		single = append(single, span{" ", styleNone})
		single = append(append(append(single, oldSpans...), span{" " + arrow + " ", styleFaint}), newSpans...)
	case len(oldSpans) > 0 || len(newSpans) > 0:
		// Added, removed, unchanged or not shown: one value.
		single = append(append(single, span{" ", styleNone}), append(oldSpans, newSpans...)...)
	}
	single = appendNotes(single, inlineNotes)
	hasValues := len(oldSpans) > 0 || len(newSpans) > 0
	wide := oldSpans.width() > maxInlineValue || newSpans.width() > maxInlineValue || remote.width() > maxInlineValue
	// A skipped field is not changed: a value line would read as an edit.
	separate := change.Action != deployplan.Skip && (wide || single.width() > maxLineWidth)
	if !separate || (!hasValues && !showRemote) || hasFieldsBelow {
		return []line{single}, nil
	}

	// Separate lines: the name with the other notes, then one line for each
	// value, below the name: "-" the last deployed value, "+" the config value
	// ("=" when it did not change) and "@" the remote one. The whole value of a
	// resource has no name, and its values start after the indent.
	valueIndent := indent + "    "
	var lines []line
	if name != "" || len(notes) > 0 {
		lines = append(lines, appendNotes(head, notes))
	}
	if name == "" {
		valueIndent = indent
		if len(notes) > 0 {
			valueIndent = indent + "  "
		}
	}
	valueLine := func(sign string, signStyle style, value line) {
		if change.Action == deployplan.Skip {
			signStyle = styleFaint
		}
		lines = append(lines, append(line{{valueIndent, styleNone}, {sign, signStyle}, {" ", styleNone}}, value...))
	}
	switch {
	case unchanged && !hidden:
		valueLine("=", styleNone, newSpans)
	default:
		if len(oldSpans) > 0 {
			valueLine("-", styleRed, oldSpans)
		}
		if len(newSpans) > 0 {
			valueLine("+", styleGreen, newSpans)
		}
	}
	if showRemote {
		valueLine("@", styleDim, remote)
	}
	return lines, nil
}

// appendNotes adds the notes to l, in parentheses after a space.
func appendNotes(l line, notes []line) line {
	if len(notes) == 0 {
		return l
	}
	l = append(append(line{}, l...), span{" ", styleNone}, span{"(", styleDim})
	for i, note := range notes {
		if i > 0 {
			l = append(l, span{", ", styleDim})
		}
		l = append(l, note...)
	}
	return append(l, span{")", styleDim})
}

// fieldSign says what deploy does to a field in the workspace: "+" sets a
// field that is not set, "-" removes one, "~" changes it. When the workspace
// value is shown, it is compared with the config value; otherwise the last
// deployed value is. A skipped field is not changed and has no sign.
func fieldSign(change *deployplan.ChangeDesc, was, now, remoteVal value, hasFieldsBelow, showRemote bool) string {
	before := was
	if showRemote {
		before = remoteVal
	}
	switch {
	case change.Action == deployplan.Skip:
		return " "
	case hasFieldsBelow || before.present && now.present:
		return "~"
	case now.present:
		return "+"
	case before.present || remoteVal.present:
		return "-"
	default:
		return "~"
	}
}

// groupSign is the sign of a group of fields: a change, unless deploy skips
// every field in it.
func groupSign(n *node) string {
	if n.change != nil && n.change.Action != deployplan.Skip {
		return "~"
	}
	for _, c := range n.children {
		if groupSign(c) == "~" {
			return "~"
		}
	}
	return " "
}

// signSpans starts a field line: the indent and the sign, which is bold red
// for a field that forces a recreate.
func signSpans(indent, sign string, recreate bool) line {
	signStyle := map[string]style{"+": styleGreen, "-": styleRed, "~": styleYellow}[sign]
	if recreate {
		signStyle = styleBoldRed
	}
	return line{{indent, styleNone}, {sign, signStyle}, {" ", styleNone}}
}

// fieldOptions is what fieldLines needs to know about a change besides its values.
type fieldOptions struct {
	// ref is the reference that deploy resolves into the new value, if any.
	ref string
	// hasFieldsBelow is set for a change that covers a whole block while other
	// changes cover fields inside it: the remote side lacks the block, or has one
	// the config does not. The block's own values are then left to those fields
	// and only its notes are shown.
	hasFieldsBelow bool
	// verbose adds the planner's reason for the action of a change.
	verbose bool
}

// isHidden reports whether the field holds a credential given in plain text,
// which the planner does not redact: the API key of an external model of a
// serving endpoint (openai_api_key_plaintext), the plaintext of a model
// provider service's key (api_key.plaintext), a Docker registry password, an
// Azure Log Analytics key. A field is hidden by its own name, and inside a
// block by its key; TestHiddenFieldsCoverSchema checks the rule against the
// bundle schema. Fields that hold a reference to a Databricks secret instead,
// such as openai_api_key, are shown.
func isHidden(name string) bool {
	last := name[strings.LastIndex(name, ".")+1:]
	return last == "plaintext" || strings.HasSuffix(last, "_plaintext") || hiddenFieldNames[last]
}

// hiddenFieldNames are the other fields that hold a credential in plain text.
var hiddenFieldNames = map[string]bool{
	"password":                  true,
	"log_analytics_primary_key": true,
}

// hiddenText is printed in place of a value that is not shown.
const hiddenText = "(value not shown)"

// isRedacted reports whether the planner replaced the value of a field the
// resource declares as sensitive. The state stores such a field as an empty
// string, so the old value says nothing either.
func isRedacted(raw any) bool {
	return raw == redactedValue
}

// redactedValue is what the planner (bundle/direct/redact.go) puts in place of
// a sensitive value.
const redactedValue = "[redacted]"

// isContentHash reports whether raw is a digest as hashed_fields store it.
func isContentHash(raw any) bool {
	s, ok := raw.(string)
	digest, found := strings.CutPrefix(s, "sha256:")
	if !ok || !found || len(digest) != 64 {
		return false
	}
	for _, c := range digest {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// restyled returns the spans in one style, keeping the text and what was elided.
func (l line) restyled(s style) line {
	result := make(line, len(l))
	for i, sp := range l {
		result[i] = span{sp.text, s}
		if sp.text == ellipsis {
			result[i].style = styleDim
		}
	}
	return result
}

// diffValues renders two values that differ. When they have enough text in
// common, only the parts that differ are colored, and for long values the common
// text far from a difference is replaced with an ellipsis. Otherwise each is
// shown whole and not colored: the sign and the arrow say that it changed.
func diffValues(before, after value) (beforeSpans, afterSpans line) {
	if beforeSpans, afterSpans, ok := diffCollections(before, after); ok {
		return beforeSpans, afterSpans
	}
	// Two lists, or two objects, are compared entry by entry. Strings are
	// compared as they are and escaped part by part, so that a part never ends
	// inside an escape sequence. A list and an object are compared as printed.
	// Numbers and booleans are not compared: 1000 and 10000 are two values, not
	// an edit.
	var a, b []rune
	quoted := false
	beforeString, isString := before.raw.(string)
	afterString, isAlsoString := after.raw.(string)
	switch {
	case isString && isAlsoString:
		a, b = []rune(beforeString), []rune(afterString)
		quoted = true
	case isComposite(before.raw) && isComposite(after.raw):
		a, b = []rune(before.text), []rune(after.text)
	default:
		return wholeValues(before, after)
	}

	blocks := matchingBlocks(a, b)
	// A value too large to search whole is cut around the start and the end it
	// shares with the other one. Shown whole, both would be cut to the same
	// text whenever they differ past the cut.
	large := len(a)*len(b) > maxMatchArea && len(blocks) > 0
	if !similar(blocks, a, b) && !large {
		return wholeValues(before, after)
	}

	elide := max(len(a), len(b)) > elideOver
	if quoted {
		beforeSpans, afterSpans = line{{`"`, styleNone}}, line{{`"`, styleNone}}
	}
	i, j := 0, 0
	for _, m := range append(blocks, match{len(a), len(b), 0}) {
		if m.i > i {
			beforeSpans = append(beforeSpans, span{partText(limitPart(a[i:m.i]), quoted), styleBoldRed})
		}
		if m.j > j {
			afterSpans = append(afterSpans, span{partText(limitPart(b[j:m.j]), quoted), styleBoldGreen})
		}
		if m.n > 0 {
			atStart := m.i == 0 && m.j == 0
			atEnd := m.i+m.n == len(a) && m.j+m.n == len(b)
			for _, part := range commonParts(a[m.i:m.i+m.n], elide, atStart, atEnd) {
				common := span{partText(part, quoted), styleNone}
				if part == nil {
					common = span{ellipsis, styleDim}
				}
				beforeSpans = append(beforeSpans, common)
				afterSpans = append(afterSpans, common)
			}
		}
		i, j = m.i+m.n, m.j+m.n
	}
	if quoted {
		beforeSpans, afterSpans = append(beforeSpans, span{`"`, styleNone}), append(afterSpans, span{`"`, styleNone})
	}
	return beforeSpans, afterSpans
}

// wholeValues renders two values as one replaced by the other.
func wholeValues(before, after value) (beforeSpans, afterSpans line) {
	return line{{before.truncated(maxValueWidth), styleNone}}, line{{after.truncated(maxValueWidth), styleNone}}
}

// partText returns a part of a value as it is printed: a part of a string is
// escaped like the string itself.
func partText(part []rune, quoted bool) string {
	if quoted {
		return escape(string(part))
	}
	return string(part)
}

func isComposite(raw any) bool {
	switch raw.(type) {
	case map[string]any, []any:
		return true
	default:
		return false
	}
}

// limitPart cuts a differing part to maxChangedPart characters.
func limitPart(text []rune) []rune {
	if len(text) > maxChangedPart {
		return append(text[:maxChangedPart-1:maxChangedPart-1], []rune(ellipsis)...)
	}
	return text
}

// commonParts returns the pieces of a text that both values share. With elide, it
// keeps only the text next to a difference: the end of it when it starts the
// values, the start when it ends them, and both otherwise. A nil piece stands for
// the text left out.
func commonParts(text []rune, elide, atStart, atEnd bool) [][]rune {
	switch {
	case !elide:
	case atStart:
		if len(text) > elideContext+1 {
			return [][]rune{nil, tailWords(text)}
		}
	case atEnd:
		if len(text) > elideContext+1 {
			return [][]rune{headWords(text), nil}
		}
	case len(text) > 2*elideContext+1:
		return [][]rune{headWords(text), nil, tailWords(text)}
	}
	return [][]rune{text}
}

// headWords returns the first elideContext characters of text, cut back to the
// end of a word when there is one.
func headWords(text []rune) []rune {
	head := text[:elideContext]
	for k := len(head) - 1; k > 0; k-- {
		if head[k] == ' ' {
			return head[:k+1]
		}
	}
	return head
}

// tailWords returns the last elideContext characters of text, starting at the
// beginning of a word when there is one.
func tailWords(text []rune) []rune {
	tail := text[len(text)-elideContext:]
	for k := range len(tail) - 1 {
		if tail[k] == ' ' {
			return tail[k:]
		}
	}
	return tail
}
