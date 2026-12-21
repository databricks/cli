package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/bundle/spec/yamlevent"
	"github.com/databricks/cli/libs/diag"
)

// The engine's side of the reference kernel (spec §5). The grammar is in the rt package and the
// walkers and the lookup of the typed tree are generated (gen/refs.go); this file resolves one
// reference, one string, and runs the rounds over the whole config.
//
// It follows libs/dyn/dynvar (resolve.go) and the mutator that drives it
// (resolve_variable_references.go): a round reads the values of its start and applies its updates at
// its end; the value a reference names is looked up in the tree with unset fields at their zero
// value; a looked up string that holds references is resolved in turn, with the chain of keys kept to
// find a cycle; one reference alone in a field gives the field the typed value it names.

// refStatus is the outcome of a lookup.
type refStatus uint8

const (
	// refSkip is a reference that is not resolved now: it stays as written (a deploy-time value of
	// resources, a prefix that is not resolved at all).
	refSkip refStatus = iota
	// refOK is a value.
	refOK
	// refFail is an error, recorded in state.refFailure.
	refFail
	// refUnknown is a path the generated lookup has no case for: refMissing decides what it is.
	refUnknown
)

// refError is an error of a reference of one field. path is the path of the field.
type refError struct {
	path    string
	summary string
	detail  string
}

// refSelf stands for the path of the field being resolved in a chain of keys: the path is built
// only when an error names it.
const refSelf = "\x00self"

// fail records the error of the lookup in progress.
func (s *state) fail(summary, detail string) refStatus {
	s.refFailure = refError{summary: summary, detail: detail}
	return refFail
}

// refPush, refIndex and refPop keep the path of the value the walkers are at, for errors.
func (s *state) refPush(key string) { s.refPath = append(s.refPath, pathPart{key: key}) }

func (s *state) refIndex(i int) { s.refPath = append(s.refPath, pathPart{index: i, isIndex: true}) }
func (s *state) refPop()        { s.refPath = s.refPath[:len(s.refPath)-1] }

// refPathText is the path of the value the walkers are at, as Go writes a path ("a.b[0].c").
func (s *state) refPathText() string {
	var sb strings.Builder
	for i, p := range s.refPath {
		switch {
		case p.isIndex:
			sb.WriteString("[" + strconv.Itoa(p.index) + "]")
		case i > 0:
			sb.WriteString("." + p.key)
		default:
			sb.WriteString(p.key)
		}
	}
	return sb.String()
}

// refPathIs reports whether key is the path of the value the walkers are at, without building it.
func (s *state) refPathIs(key string) bool {
	for i, p := range s.refPath {
		switch {
		case p.isIndex:
			rest, ok := strings.CutPrefix(key, "["+strconv.Itoa(p.index)+"]")
			if !ok {
				return false
			}
			key = rest
		default:
			if i > 0 {
				if !strings.HasPrefix(key, ".") {
					return false
				}
				key = key[1:]
			}
			rest, ok := strings.CutPrefix(key, p.key)
			if !ok {
				return false
			}
			key = rest
		}
	}
	return key == "" && len(s.refPath) > 0
}

// inChain reports whether key is already in the chain of keys being resolved.
func (s *state) inChain(seen []string, key string) bool {
	for _, k := range seen {
		if k == key || k == refSelf && s.refPathIs(key) {
			return true
		}
	}
	return false
}

// chainText is the chain of keys of a cycle, as Go names it.
func (s *state) chainText(seen []string, key string) string {
	parts := make([]string, 0, len(seen)+1)
	for _, k := range seen {
		if k == refSelf {
			k = s.refPathText()
		}
		parts = append(parts, k)
	}
	return strings.Join(append(parts, key), " -> ")
}

// refString resolves the references of text (Go resolveRef). The result is the typed value of the
// reference when text is one reference and nothing else, and the text with its resolved references
// replaced otherwise; text itself when none resolves. seen is the chain of keys that led here.
func (s *state) refString(text string, seen []string) (any, refStatus) {
	ms := rt.RefMatches(text)
	if len(ms) == 0 {
		return text, refOK
	}
	vals := make([]any, len(ms))
	done := make([]bool, len(ms))
	complete := true
	for j, m := range ms {
		if s.inChain(seen, m.Path) {
			return nil, s.fail("cycle detected in field resolution: "+s.chainText(seen, m.Path), "")
		}
		v, st := s.refKey(m.Path, append(seen, m.Path))
		switch st {
		case refFail:
			return nil, refFail
		case refOK:
			vals[j], done[j] = v, true
		default:
			complete = false
		}
	}
	if complete && len(ms) == 1 && ms[0].Start == 0 && ms[0].End == len(text) {
		return vals[0], refOK
	}
	var sb strings.Builder
	pos := 0
	for j, m := range ms {
		if !done[j] {
			continue
		}
		if vals[j] == nil {
			s.facts.EmbeddedReferenceToNull = true
		}
		t, ok := scalarRefText(vals[j])
		if !ok {
			return nil, s.fail(fmt.Sprintf("cannot interpolate non-primitive value of type %s into string", refKind(vals[j])), "")
		}
		sb.WriteString(text[pos:m.Start])
		sb.WriteString(t)
		pos = m.End
	}
	if pos == 0 {
		return text, refOK
	}
	sb.WriteString(text[pos:])
	return sb.String(), refOK
}

// refKey is the value a reference names (Go resolveKey): the lookup, and when the value is a string
// with references, that string resolved.
func (s *state) refKey(key string, seen []string) (any, refStatus) {
	v, st := s.refGet(key)
	if st != refOK {
		return nil, st
	}
	if str, ok := v.(string); ok && rt.HasRefText(str) {
		return s.refString(str, seen)
	}
	return v, refOK
}

// refGet is the lookup of a reference path in the tree (Go's lookup over the normalized root).
// ${var.X} is ${variables.X.value} (X2). Only bundle, workspace and variables are resolved
// (ref_policy, Go defaultPrefixes); any other reference stays as written.
func (s *state) refGet(key string) (any, refStatus) {
	if s.refVolumes {
		return s.refVolumePath(key)
	}
	root := key
	if i := strings.IndexAny(key, ".["); i >= 0 {
		root = key[:i]
	}
	if root == "artifacts" {
		// Go counts every reference to an artifact its resolution visits, though it leaves it as written
		s.facts.ArtifactsReferenceUsed = true
	}
	switch root {
	case "bundle", "workspace":
		// the value must be final: the node that makes it runs now if it has not run yet
		s.ensureRef(key)
		v, st := s.refTyped(key)
		if st == refUnknown {
			return s.refMissing(key)
		}
		return v, st
	case "var":
		if name := key[len("var."):]; !strings.ContainsAny(name, ".[") {
			return s.refVariable(key, name, "value", nil)
		}
		segs := rt.RefSegs(key)
		if len(segs) < 2 || segs[1].IsIndex {
			return nil, refSkip
		}
		return s.refVariable(key, segs[1].Key, "value", segs[2:])
	case "variables":
		segs := rt.RefSegs(key)
		if len(segs) < 3 || segs[1].IsIndex || segs[2].IsIndex {
			// the variables map or one definition: not a value this engine substitutes
			return nil, refSkip
		}
		return s.refVariable(key, segs[1].Key, segs[2].Key, segs[3:])
	}
	return nil, refSkip
}

// refVariable is the lookup of a field of variable name, and of the path rest below its value.
// key is the reference as written, for the error.
func (s *state) refVariable(key, name, field string, rest []rt.RefSeg) (any, refStatus) {
	var v rt.Opt[any]
	switch field {
	case "value":
		v = s.refVarValue(name)
	case "default":
		v = s.refVarDefault(name)
	}
	if !v.Ok {
		// the names are listed only for the error: a lookup that succeeds does not build the list
		if names := s.refVarNames(); !slices.Contains(names, name) {
			return nil, s.failMissing(key, name, names)
		}
		if !slices.Contains(refVariableFields, field) {
			return nil, s.failMissing(key, field, refVariableFields)
		}
		if field != "value" && field != "default" {
			// description, type and lookup are not values a config refers to: left as written
			return nil, refSkip
		}
		return nil, s.failMissing(key, field, nil)
	}
	// Below the value Go reports a key that a map does not have, and a value of the wrong kind. An
	// index past the end of a list and a path through a null are not errors there: the lookup fails
	// with an error that dyn.MapByPattern takes as "nothing to do" (libs/dyn/visit_map.go), so the
	// reference stays as written.
	at := []rt.RefSeg{{Key: "variables"}, {Key: name}, {Key: field}}
	cur := v.V
	for _, seg := range rest {
		at = append(at, seg)
		if seg.IsIndex {
			list, ok := cur.([]any)
			if cur == nil || ok && seg.Index >= len(list) {
				return nil, refSkip
			}
			if !ok {
				return nil, s.fail(fmt.Sprintf("expected a sequence to index %q, found %s", rt.RefPath(at), refKind(cur)), "")
			}
			cur = list[seg.Index]
			continue
		}
		m, ok := cur.(map[string]any)
		if cur == nil {
			return nil, refSkip
		}
		if !ok {
			return nil, s.fail(fmt.Sprintf("expected a map to index %q, found %s", rt.RefPath(at), refKind(cur)), "")
		}
		next, ok := m[seg.Key]
		if !ok {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			return nil, s.failMissing(key, seg.Key, keys)
		}
		cur = next
	}
	return cur, refOK
}

// refMissing decides what a bundle or workspace path without a lookup case is. A key that its
// object does not have is an error (X7); a path below a scalar is one too; any other path (below a
// list, a map or an object the lookup does not descend into) stays as written.
func (s *state) refMissing(key string) (any, refStatus) {
	segs := rt.RefSegs(key)
	for i := 1; i < len(segs); i++ {
		parent := rt.RefPath(segs[:i])
		names := refFieldNames(parent)
		if names == nil {
			if v, st := s.refTyped(parent); st == refOK {
				what := "map"
				if segs[i].IsIndex {
					what = "sequence"
				}
				return nil, s.fail(fmt.Sprintf("expected a %s to index %q, found %s", what, rt.RefPath(segs[:i+1]), refKind(v)), "")
			}
			return nil, refSkip
		}
		if segs[i].IsIndex {
			return nil, s.fail(fmt.Sprintf("expected a sequence to index %q, found map", rt.RefPath(segs[:i+1])), "")
		}
		if !slices.Contains(names, segs[i].Key) {
			return nil, s.failMissing(key, segs[i].Key, names)
		}
	}
	return nil, refSkip
}

// failMissing is the error of a reference to a key that does not exist (X7): Go's message, and the
// references it suggests, made by putting each near key in place of the missing one.
func (s *state) failMissing(key, missing string, keys []string) refStatus {
	near := rt.Suggest(keys, missing)
	if len(near) == 0 {
		return s.fail("reference does not exist: ${"+key+"}", "")
	}
	header := "did you mean:"
	if len(near) > 1 {
		header = "did you mean one of:"
	}
	var detail strings.Builder
	detail.WriteString(header)
	segs := rt.RefSegs(key)
	for _, n := range near {
		// Go replaces the first segment equal to the missing key (libs/dyn/suggest.go replaceKey)
		out := slices.Clone(segs)
		for i := range out {
			if !out[i].IsIndex && out[i].Key == missing {
				out[i].Key = n
				break
			}
		}
		detail.WriteString("\n  ${" + rt.RefPath(out) + "}")
	}
	return s.fail("reference does not exist: ${"+key+"}", detail.String())
}

// refScalar is the value of a scalar field for a reference: an unset field is its zero value (X7).
func refScalar[T any](x rt.Opt[T]) (any, refStatus) {
	return any(x.V), refOK
}

// refKind names the kind of a value as Go's dyn.Kind does.
func refKind(v any) string {
	switch v.(type) {
	case nil:
		return "nil"
	case string:
		return "string"
	case bool:
		return "bool"
	case int64, int:
		return "int"
	case float64:
		return "float"
	case json.Number:
		return "int"
	case map[string]any:
		return "map"
	case []any:
		return "sequence"
	}
	return "invalid"
}

// scalarRefText is the text a scalar takes inside a string (Go resolveRef formats it with fmt). A
// null is the text "<nil>", as fmt writes it. A map or a list has no text.
func scalarRefText(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "<nil>", true
	case string:
		return x, true
	case bool, int64, int, float64, json.Number:
		return fmt.Sprint(x), true
	}
	return "", false
}

// fieldText is the text a string field takes from the value of a whole-value reference: a scalar
// as Go's normalizer writes it into a string field (a float in plain decimal form, where a float
// inside a string is formatted by fmt, see scalarRefText). A null, a map or a list is not a text.
func fieldText(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case int:
		return strconv.Itoa(x), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case json.Number:
		return x.String(), true
	}
	return "", false
}

// reportRef records the error of the lookup in progress for the field name of the value the walkers
// are at ("" when the value itself is the field).
func (s *state) reportRef(name string) {
	if name != "" {
		s.refPush(name)
		defer s.refPop()
	}
	e := s.refFailure
	e.path = s.refPathText()
	s.refErrs = append(s.refErrs, e)
}

// refText is the text of a string field after one round. name is the field's key in the object the
// walkers are at, or "" for an element. A reference to a map or a list cannot be the text of a
// string, so it stays as written.
func (s *state) refText(v, name string) string {
	if !rt.HasRefText(v) {
		return v
	}
	if name != "" {
		s.refPush(name)
		defer s.refPop()
	}
	if s.refSite != nil {
		s.refSite(v)
		return v
	}
	nv, st := s.refString(v, s.refSeen[:1])
	if st == refFail {
		s.reportRef("")
		return v
	}
	if t, ok := fieldText(nv); ok {
		return t
	}
	if nv == nil && s.failed() {
		// a variable without a value after an error (a lookup that failed): Go has stopped before
		// its references are resolved
		return v
	}
	// A null, a map or a list is not the value of a string: Go's normalizer warns and drops the
	// value (X8), at the place of the reference. It names an element of a list by its index among the
	// elements it kept, so the elements dropped before it in the same list are not counted.
	summary := "expected string, found " + refKind(nv)
	if nv == nil {
		summary = "expected a string value, found null"
	}
	w := diag.Diagnostic{Severity: diag.Warning, Summary: summary, Locations: s.meta.Locate(structPaths(s.refPath)[0])}
	path := s.refPath
	if last := len(path) - 1; last >= 0 && path[last].isIndex {
		list := structPaths(path[:last])[0].String()
		if list != s.refDropList {
			s.refDropList, s.refDrops = list, 0
		}
		path = slices.Clone(path)
		path[last].index -= s.refDrops
		s.refDrops++
	}
	w.Paths = structPaths(path)
	s.refWarns = append(s.refWarns, Diagnostic{Diagnostic: w, Rule: Rule{Line: refRuleNormalize}})
	return refDropped
}

// refResolved is text with its references resolved now, outside the rounds: the names of a lookup
// are read before the rounds run. A reference that does not resolve is reported and stays.
func (s *state) refResolved(text string) string {
	if len(s.refSeen) == 0 {
		s.refSeen = []string{refSelf}
	}
	v, st := s.refString(text, s.refSeen[:1])
	if st == refFail {
		s.reportRef("")
		return text
	}
	if t, ok := fieldText(v); ok {
		return t
	}
	return text
}

// refDropped is the text refText gives a string whose reference names a map or a list: the update
// of the round removes the value (refKept for a field, refCompact for the elements of a list, and
// the generated write-back of a map entry).
const refDropped = "\x00dropped"

// refKept is the text a string field takes from refText: empty when the value is dropped.
func refKept(nv string) string {
	if nv == refDropped {
		return ""
	}
	return nv
}

// refCompact removes the dropped elements of a list of strings, and their metas when the list has
// them.
func refCompact[T ~string](xs []T, metas *[]FieldMeta) []T {
	out := xs[:0]
	var keep []FieldMeta
	for i, x := range xs {
		if string(x) == refDropped {
			continue
		}
		out = append(out, x)
		if metas != nil && i < len(*metas) {
			keep = append(keep, (*metas)[i])
		}
	}
	if metas != nil {
		*metas = keep
	}
	return out
}

// refAny is one round over a free-form value: the strings inside its maps and lists are resolved, and
// a string that is one reference takes the value it names. A container is copied only when one of
// its values changes, so a value shared with the variable it came from is not modified.
func (s *state) refAny(v any, name string) (any, bool) {
	if name != "" {
		s.refPush(name)
		defer s.refPop()
	}
	switch x := v.(type) {
	case string:
		if !rt.HasRefText(x) {
			return v, false
		}
		if s.refSite != nil {
			s.refSite(x)
			return v, false
		}
		nv, st := s.refString(x, s.refSeen[:1])
		if st == refFail {
			s.reportRef("")
			return v, false
		}
		if t, ok := nv.(string); ok && t == x {
			return v, false
		}
		return nv, true
	case map[string]any:
		var out map[string]any
		for k, e := range x {
			ne, changed := s.refAny(e, k)
			if changed {
				if out == nil {
					out = make(map[string]any, len(x))
					maps.Copy(out, x)
				}
				out[k] = ne
			}
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []any:
		var out []any
		for i, e := range x {
			s.refIndex(i)
			ne, changed := s.refAny(e, "")
			s.refPop()
			if changed {
				if out == nil {
					out = slices.Clone(x)
				}
				out[i] = ne
			}
		}
		if out == nil {
			return v, false
		}
		return out, true
	}
	return v, false
}

// refPending resolves the pending reference of a field that is not a string: a number, a bool, an
// object, a list or a map written as one reference. It returns the decoder of the value as the
// one-entry mapping {name: value}, which is event 0 of its stream, for the field's generated
// decoder, or nil when the reference does not resolve now. The decoder applies the same coercions
// and warnings as for a value of a file (X8), at the location of the reference, as Go does.
func (s *state) refPending(fm *FieldMeta, name string) *sdec {
	text := s.meta.Refs[fm.Ref(s.meta)]
	s.refPush(name)
	defer s.refPop()
	if s.refSite != nil {
		s.refSite(text)
		return nil
	}
	v, st := s.refString(text, s.refSeen[:1])
	if st == refFail {
		s.reportRef("")
		return nil
	}
	if t, ok := v.(string); ok && t == text {
		return nil
	}
	// the decoder pushes the field's key itself
	d := &sdec{meta: s.meta, file: fm.Pos(s.meta).File, path: slices.Clone(s.refPath[:len(s.refPath)-1])}
	e := yamlevent.Event{Line: fm.Pos(s.meta).Line, Col: fm.Pos(s.meta).Col}
	d.open(e, yamlevent.KindMapStart)
	d.scalar(e, yamlevent.KindKey, yamlevent.TagStr, name)
	d.anyEvents(v, e)
	d.closeAt(0, e, yamlevent.KindMapEnd)
	return d
}

// refEntry resolves an entry of a map of objects written as one reference (fm is the entry's own
// meta). When it resolves to a map, apply decodes it into the entry, as the value of a file, at the
// place of the reference; a value of another kind is Go's normalization warning, and the entry
// stays empty.
func (s *state) refEntry(fm *FieldMeta, apply func(d *sdec)) {
	text := s.meta.Refs[fm.Ref(s.meta)]
	if s.refSite != nil {
		s.refSite(text)
		return
	}
	v, st := s.refString(text, s.refSeen[:1])
	if st == refFail {
		s.reportRef("")
		return
	}
	if t, ok := v.(string); ok && t == text {
		return
	}
	pos := fm.Pos(s.meta)
	d := &sdec{meta: s.meta, file: pos.File, path: slices.Clone(s.refPath)}
	d.anyEvents(v, yamlevent.Event{Line: pos.Line, Col: pos.Col})
	s.refUpd = append(s.refUpd, func() {
		var self FieldMeta
		if _, ok := d.sobject(0, &self); ok {
			apply(d)
		}
		s.refDecoded(d)
	})
}

// refDecoded takes the warnings of a decoder that applied a pending reference.
func (s *state) refDecoded(d *sdec) {
	for _, w := range d.diags {
		s.diags = append(s.diags, Diagnostic{Diagnostic: w, Rule: Rule{Line: refRuleNormalize}})
	}
}

// open, closeAt and scalar append an event at the position of at: a container start, the end of the
// container that starts at index open, and a scalar or key with its text.
func (d *sdec) open(at yamlevent.Event, k yamlevent.Kind) int32 {
	at.Kind = k
	d.ev = append(d.ev, at)
	return int32(len(d.ev) - 1)
}

func (d *sdec) closeAt(open int32, at yamlevent.Event, k yamlevent.Kind) {
	at.Kind, at.End = k, int32(len(d.ev))
	d.ev = append(d.ev, at)
	d.ev[open].End = at.End
}

func (d *sdec) scalar(at yamlevent.Event, k yamlevent.Kind, tag yamlevent.Tag, text string) {
	at.Kind, at.Tag, at.End = k, tag, int32(len(d.ev))
	at.Off, at.Len = uint32(len(d.buf)), uint32(len(text))
	d.buf = append(d.buf, text...)
	d.ev = append(d.ev, at)
}

// anyEvents appends a free-form value as events at a position, for the decoder.
func (d *sdec) anyEvents(v any, at yamlevent.Event) {
	switch x := v.(type) {
	case nil:
		d.scalar(at, yamlevent.KindScalar, yamlevent.TagNull, "")
	case string:
		d.scalar(at, yamlevent.KindScalar, yamlevent.TagStr, x)
	case bool:
		d.scalar(at, yamlevent.KindScalar, yamlevent.TagBool, strconv.FormatBool(x))
	case int64:
		d.scalar(at, yamlevent.KindScalar, yamlevent.TagInt, strconv.FormatInt(x, 10))
	case int:
		d.scalar(at, yamlevent.KindScalar, yamlevent.TagInt, strconv.Itoa(x))
	case float64:
		d.scalar(at, yamlevent.KindScalar, yamlevent.TagFloat, strconv.FormatFloat(x, 'g', -1, 64))
	case json.Number:
		tag := yamlevent.TagFloat
		if _, err := x.Int64(); err == nil {
			tag = yamlevent.TagInt
		}
		d.scalar(at, yamlevent.KindScalar, tag, x.String())
	case map[string]any:
		m := d.open(at, yamlevent.KindMapStart)
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		places, _ := d.meta.anyPlacesOf(x).(map[string]anyPlace)
		for _, k := range keys {
			kat, vat := at, at
			if p, ok := places[k]; ok {
				kat, vat = d.placeEvent(at, p.key), d.placeEvent(at, p.val)
			}
			d.scalar(kat, yamlevent.KindKey, yamlevent.TagStr, k)
			d.anyEvents(x[k], vat)
		}
		d.closeAt(m, at, yamlevent.KindMapEnd)
	case []any:
		l := d.open(at, yamlevent.KindSeqStart)
		var places []Pos
		if len(x) > 0 {
			places, _ = d.meta.anyPlacesOf(x).([]Pos)
		}
		for i, e := range x {
			eat := at
			if i < len(places) {
				eat = d.placeEvent(at, places[i])
			}
			d.anyEvents(e, eat)
		}
		d.closeAt(l, at, yamlevent.KindSeqEnd)
	default:
		d.scalar(at, yamlevent.KindScalar, yamlevent.TagStr, fmt.Sprint(x))
	}
}

// placeEvent is the event at moved to the place p of a value of the variables. The events of the
// decoder are in one file, the reference's: a value written in another file keeps the place of the
// reference.
func (d *sdec) placeEvent(at yamlevent.Event, p Pos) yamlevent.Event {
	if p.File == d.file {
		at.Line, at.Col = p.Line, p.Col
	}
	return at
}

// resolveText resolves the references of a string a rule reads or has just written, so the rule
// works on the resolved value (spec §0: final(F) = xform(resolve(default(input(F))))). A reference
// that fails or does not resolve now leaves the text as it is: the rounds report the error.
func (s *state) resolveText(v rt.Opt[string]) rt.Opt[string] {
	if !v.Ok || !rt.HasRefText(v.V) {
		return v
	}
	path := s.refPath
	s.refPath = nil
	nv, st := s.refString(v.V, nil)
	s.refPath = path
	if st != refOK {
		return v
	}
	if t, ok := fieldText(nv); ok {
		return rt.Some(t)
	}
	return v
}

// hasRefs reports whether the config can hold a reference: a file wrote one, or a variable got a
// value with one from outside the files (the command line, the environment, the overrides file).
// A config without one skips the rounds.
func (s *state) hasRefs() bool {
	if s.meta.RefSeen {
		return true
	}
	for _, v := range s.cfg.Variables {
		if v != nil && anyHasRef(v.Value) {
			return true
		}
	}
	return false
}

// anyHasRef reports whether a free-form value holds a string that may be a reference.
func anyHasRef(v any) bool {
	switch x := v.(type) {
	case string:
		return rt.HasRefText(x)
	case map[string]any:
		for _, e := range x {
			if anyHasRef(e) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(x, anyHasRef)
	}
	return false
}

// resolveRefs runs the rounds of reference resolution over the whole config (X4). A round queues the
// updates of every reference from the values at its start, then applies them. A chain of strings
// resolves in one round; a map or a list brought in by a reference has its own references resolved
// in the next. The rounds stop when a round changes nothing. If the last round still changed
// something, the config may hold unresolved references, and a warning says so. An error stops the
// rounds, and the round that found it changes nothing, as in Go.
func (s *state) resolveRefs() {
	if !s.hasRefs() {
		return
	}
	s.refSeen = []string{refSelf}
	for round := 1; round <= rt.MaxResolveRounds; round++ {
		s.refUpd = s.refUpd[:0]
		s.refErrs = s.refErrs[:0]
		s.refWarns = s.refWarns[:0]
		s.refPath = s.refPath[:0]
		s.refDropList, s.refDrops = "", 0
		s.collectRefUpdates()
		if len(s.refErrs) > 0 {
			s.reportRefError()
			return
		}
		if len(s.refUpd) == 0 {
			return
		}
		for _, apply := range s.refUpd {
			apply()
		}
		// a node that a later lookup starts reads the values this round wrote
		s.epoch++
		s.diags = append(s.diags, s.refWarns...)
		if round == rt.MaxResolveRounds {
			s.diags = append(s.diags, Diagnostic{
				Severity: diag.Warning,
				Summary:  "Variables references are too deep, stopping resolution after 11 rounds. Unresolved variables may remain.",
				Rule:     Rule{Line: refRuleRounds},
			})
		}
	}
}

// resolveVolumePathRefs resolves the references to the path of a volume, which the rule of that
// field computes after the rounds (spec X4, ref_init; Go ResolveVolumePathReferencesOnlyResources,
// which runs after InitializeVolumePaths). No other reference resolves in these rounds: one to a
// field of a resource waits for the deployment.
func (s *state) resolveVolumePathRefs() {
	if len(s.cfg.Resources.Volumes) == 0 {
		return
	}
	s.refVolumes = true
	s.resolveRefs()
	s.refVolumes = false
}

// refVolumePath is the lookup of the rounds of resolveVolumePathRefs.
func (s *state) refVolumePath(key string) (any, refStatus) {
	segs := rt.RefSegs(key)
	if len(segs) != 4 || segs[0].Key != "resources" || segs[1].Key != "volumes" || segs[3].Key != "volume_path" || segs[2].IsIndex {
		return nil, refSkip
	}
	v := s.cfg.Resources.Volumes[segs[2].Key]
	if v == nil || v.VolumePath == "" {
		return nil, refSkip
	}
	return v.VolumePath, refOK
}

// refSites calls visit for every string of the config that holds a reference, as it is now: the
// walkers of a round, which resolve nothing while they are asked for the places. The path of the
// string is s.refPath during the call.
func (s *state) refSites(visit func(text string)) {
	if !s.hasRefs() {
		return
	}
	s.refSite = visit
	s.refPath = s.refPath[:0]
	s.collectRefUpdates()
	s.refSite = nil
	s.refUpd = s.refUpd[:0]
}

// reportRefError reports one error of the round: Go stops at the first reference that fails, in the
// order of the paths of the fields, and it resolves the fields outside resources before the ones
// inside (ResolveVariableReferencesWithoutResources, then OnlyResources).
func (s *state) reportRefError() {
	first := s.refErrs[0]
	for _, e := range s.refErrs[1:] {
		if refErrLess(e, first) {
			first = e
		}
	}
	line := refRuleUnknown
	if strings.HasPrefix(first.summary, "cycle detected") {
		line = refRuleCycle
	}
	s.diags = append(s.diags, Diagnostic{
		Severity: diag.Error, Summary: first.summary, Detail: first.detail,
		Rule: Rule{Line: line},
	})
}

func refErrLess(a, b refError) bool {
	ar, br := inResources(a.path), inResources(b.path)
	if ar != br {
		return br
	}
	return a.path < b.path
}

func inResources(path string) bool {
	return path == "resources" || strings.HasPrefix(path, "resources.")
}
