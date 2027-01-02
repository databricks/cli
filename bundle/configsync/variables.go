package configsync

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/dyn/merge"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
)

// varPrefix is the dyn.Path prefix for the ${var.X} shorthand.
var varPrefix = dyn.NewPath(dyn.Key("var"))

// RestoreVariableReferences replaces hardcoded change values with variable
// references (${var.foo}, ${bundle.target}, ${resources.X.Y.id}) when the
// value can be traced back to a reference in the original YAML. Resource IDs
// are injected from state since they aren't materialized into the resolved
// config's dyn.Value tree.
//
// For Replace operations, restoration consults the pre-resolved YAML at the
// field position, its lists aligned by source location (see alignBySource), and
// tries three steps in order:
//  1. If the YAML had a pure ref (${var.X}, ${bundle.X}, ${resources.X.Y.id})
//     and its resolved value equals the new value, the original ref is kept.
//  2. If the YAML had a compound string (e.g., "/mnt/${var.account}/raw/X"),
//     the template is realigned: variables whose resolved values still appear
//     at their expected positions are kept, and only literal segments change.
//  3. Fallback for fields whose YAML was a pure ${var.X} but whose resolved
//     value doesn't match: search all bundle variables for a unique scalar
//     match. On a unique match, the field is re-targeted to that variable
//     (e.g., ${var.schema} → ${var.dev_schema}). Multiple matches are
//     ambiguous and skipped. The fallback is gated on the YAML field already
//     being a pure ${var.X}, so hardcoded literals are never promoted.
//
// For Add operations, restoration is limited to new sequence elements (e.g.,
// a new task appended to the tasks array). Within the new element, a leaf is
// restored only when a sibling element in the same sequence has a pure
// variable reference at the exact same relative path whose resolved value
// matches the leaf value. An element written outside the target's override block is
// read by every target, so it only takes references that every target resolves. A
// field Add is restored like a Replace when the config
// defines the field, as for one inherited through a merge key that is written next
// to it; other non-sequence Adds (new map fields) are left untouched.
//
// The caller supplies preResolved and unselected (see LoadPreResolvedConfig): the
// merged config where ${var.X} and ${resources.X.Y.id} references are still literal
// strings — enabling correct sibling lookup even for sequences split across
// files via target overrides — and the same config before target selection.
// Restoration counts by mechanism are accumulated into stats (used for
// telemetry); pass nil when counters are not needed (the counter methods are
// nil-safe).
func RestoreVariableReferences(ctx context.Context, b *bundle.Bundle, fieldChanges []FieldChange, preResolved, unselected dyn.Value, stats *RestoreStats) error {
	if !preResolved.IsValid() {
		return errors.New("pre-resolved config unavailable; variable-backed fields will be hardcoded")
	}
	resolved := b.Config.Value()

	// Mirror mutator.lookup's source-linked deployment override: when enabled,
	// ${workspace.file_path} resolves to b.SyncRootPath rather than the typed
	// workspace.file_path field (which still holds the default deploy path).
	// Without this, substring matching against the typed value misses the
	// actual deployed path and variables are lost on Replace. Keep this in
	// sync with mutator.lookup if new overrides are added there.
	if b.IsSourceLinkedDeployment() {
		fpPath := dyn.NewPath(dyn.Key("workspace"), dyn.Key("file_path"))
		if updated, err := dyn.SetByPath(resolved, fpPath, dyn.V(b.SyncRootPath)); err == nil {
			resolved = updated
		}
	}

	// Augment resolved with resource IDs from state — only when the config
	// actually uses ${resources.X.Y.id} references. The IDs aren't materialized
	// into b.Config.Value() (they live in the StateDB), so we inject them here
	// to enable sibling-based restoration. Skipped entirely for bundles with
	// no resource refs to avoid opening state DB files unnecessarily.
	resourceRefs := collectResourceIDRefs(preResolved)
	if len(resourceRefs) > 0 {
		if lookup := resourceIDLookup(b); lookup != nil {
			resolved = injectResourceIDs(ctx, resolved, resourceRefs, lookup)
		} else {
			log.Debugf(ctx, "variable restoration: state DB unavailable, skipping resource ID injection for %d refs", len(resourceRefs))
		}
	}

	// A replaced element split between the top-level config and a target override is
	// written to each block, all on the same originalPath, so it is counted once.
	countedReplaces := map[string]bool{}
	for i := range fieldChanges {
		fc := &fieldChanges[i]

		var newValue any
		switch fc.Change.Operation {
		case OperationReplace:
			fieldValue, ok := preResolvedValueAt(preResolved, fc.originalPath)
			if !ok {
				continue
			}
			replaceStats := stats
			if countedReplaces[fc.originalPath] {
				replaceStats = nil
			}
			countedReplaces[fc.originalPath] = true
			newValue = restoreOriginalRefs(fc.Change.Value, fieldValue, resolved, replaceStats)
		case OperationAdd:
			if fieldValue, ok := definedField(preResolved, fc.originalPath); ok {
				newValue = restoreOriginalRefs(fc.Change.Value, fieldValue, resolved, stats)
				break
			}
			siblings, ok := sequenceSiblings(preResolved, fc.originalPath)
			if !ok {
				continue
			}
			if !writesToOverride(*fc) {
				siblings = withoutTargetScopedReferences(siblings, unselected)
			}
			newValue = restoreFromSiblings(fc.Change.Value, siblings, resolved, stats)
		case OperationUnknown, OperationRemove, OperationSkip:
			continue
		}

		fc.Change = &ConfigChangeDesc{
			Operation: fc.Change.Operation,
			Value:     newValue,
		}
	}
	return nil
}

// LoadPreResolvedConfig loads the bundle's configuration through the standard
// loader mutators (entry point, includes, target overrides) but without
// variable resolution. The resulting dyn.Value is fully merged across files
// and targets, yet retains ${...} references as literal strings, with its lists
// in the order of b's (see alignBySource). unselected is the same configuration
// before target selection, which still holds every target's overrides. Returns
// InvalidValue if loading fails (restoration is then skipped).
func LoadPreResolvedConfig(ctx context.Context, b *bundle.Bundle) (merged, unselected dyn.Value) {
	fresh := &bundle.Bundle{
		BundleRootPath:     b.BundleRootPath,
		BundleRoot:         b.BundleRoot,
		SelectedConfigFile: b.SelectedConfigFile,
	}
	mutator.DefaultMutators(ctx, fresh)
	unselected = fresh.Config.Value()
	if target := b.Config.Bundle.Target; target != "" {
		if _, ok := fresh.Config.Targets[target]; ok {
			bundle.ApplyContext(ctx, fresh, mutator.SelectTarget(target))
		}
	}

	// Keyed sequences merge in the initialize phase, which this reload skips. Without
	// them an element merged from several definitions there would be split here.
	bundle.ApplySeqContext(ctx, fresh,
		resourcemutator.MergeJobClusters(),
		resourcemutator.MergeJobParameters(),
		resourcemutator.MergeJobTasks(),
		resourcemutator.MergePipelineClusters(),
		resourcemutator.MergeApps(),
	)
	merged = restoreInlinedReferences(fresh.Config.Value(), unselected)
	return alignBySource(b.Config.Value(), merged), unselected
}

// restoreInlinedReferences puts back the variable references that target selection
// replaced with the variable's value to merge a target override into it (for example
// tasks: ${var.job_tasks}). The value's nodes are located in the variable's default,
// which every target reads, so a change there is left unapplied like any other change
// under a variable reference. Variables are skipped: a target replaces their defaults.
func restoreInlinedReferences(merged, unselected dyn.Value) dyn.Value {
	mm, ok := merged.AsMap()
	if !ok {
		return merged
	}
	out := mm.Clone()
	for _, pair := range mm.Pairs() {
		key := pair.Key.MustString()
		if key == "variables" {
			continue
		}
		out.SetLoc(key, pair.Key.Locations(), restoreInlinedReferencesAt(pair.Value, unselected.Get(key)))
	}
	return dyn.NewValue(out, merged.Locations())
}

func restoreInlinedReferencesAt(merged, unselected dyn.Value) dyn.Value {
	if ref, ok := unselected.AsString(); ok && dynvar.IsPureVariableReference(ref) {
		if k := merged.Kind(); k == dyn.KindMap || k == dyn.KindSequence {
			return unselected
		}
		return merged
	}
	mm, ok := merged.AsMap()
	if !ok || unselected.Kind() != dyn.KindMap {
		return merged
	}
	out := mm.Clone()
	for _, pair := range mm.Pairs() {
		key := pair.Key.MustString()
		out.SetLoc(key, pair.Key.Locations(), restoreInlinedReferencesAt(pair.Value, unselected.Get(key)))
	}
	return dyn.NewValue(out, merged.Locations())
}

// resourceIDLookup returns a function that resolves resource keys to their
// deployed IDs from the direct StateDB already open on b.DeploymentBundle.
// Returns nil if no state is available.
func resourceIDLookup(b *bundle.Bundle) func(string) string {
	if b.DeploymentBundle.StateDB.Path != "" {
		return b.DeploymentBundle.StateDB.GetResourceID
	}
	return nil
}

// collectResourceIDRefs walks the pre-resolved merged config to find pure
// ${resources.<kind>.<name>.id} references. Returns the unique set of paths
// so the caller can inject IDs at those positions; returns nil if no such
// references exist.
func collectResourceIDRefs(preResolved dyn.Value) []dyn.Path {
	seen := map[string]bool{}
	var paths []dyn.Path
	_ = dyn.WalkReadOnly(preResolved, func(_ dyn.Path, v dyn.Value) error {
		s, ok := v.AsString()
		if !ok || !dynvar.IsPureVariableReference(s) || seen[s] {
			return nil
		}
		seen[s] = true
		p, ok := dynvar.PureReferenceToPath(s)
		if !ok {
			return nil
		}
		if len(p) != 4 || p[0].Key() != "resources" || p[3].Key() != "id" {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	return paths
}

// injectResourceIDs populates the resolved dyn.Value with IDs from state for
// the given resource reference paths. Skips references whose IDs aren't in
// state or that can't be written back into the dyn.Value tree.
func injectResourceIDs(ctx context.Context, resolved dyn.Value, paths []dyn.Path, lookupID func(string) string) dyn.Value {
	for _, p := range paths {
		resourceKey := p[:3].String()
		id := lookupID(resourceKey)
		if id == "" {
			log.Debugf(ctx, "variable restoration: no state entry for resource %q", resourceKey)
			continue
		}
		updated, err := dyn.SetByPath(resolved, p, dyn.V(id))
		if err != nil {
			log.Debugf(ctx, "variable restoration: SetByPath failed for %s: %v", p, err)
			continue
		}
		resolved = updated
	}
	return resolved
}

// resolveReferencePath converts a variable reference string to the dyn.Path
// where its resolved value can be found in the bundle config. It applies the
// same ${var.X} → variables.X.value shorthand rewriting as the variable
// resolution mutator.
func resolveReferencePath(refStr string) (dyn.Path, bool) {
	p, ok := dynvar.PureReferenceToPath(refStr)
	if !ok {
		return nil, false
	}

	if p.HasPrefix(varPrefix) && len(p) >= 2 {
		newPath := dyn.NewPath(
			dyn.Key("variables"),
			p[1],
			dyn.Key("value"),
		)
		if len(p) > 2 {
			newPath = newPath.Append(p[2:]...)
		}
		return newPath, true
	}

	return p, true
}

// restoreOriginalRefs recursively restores variable references for Replace
// operations. For pure variable references, restores when the resolved value
// matches. For compound interpolation (e.g., "${var.X}_suffix"), preserves
// variables whose resolved values still appear at their expected positions.
// When the original is a pure ${var.X} but its resolved value doesn't match the
// new value, falls back to a global lookup: if the new value uniquely matches
// a different variable, that variable is used instead. The field's prior use
// of a variable is the false-positive guard.
func restoreOriginalRefs(value any, preResolved, resolved dyn.Value, stats *RestoreStats) any {
	switch v := value.(type) {
	case string, bool, int64:
		if ref, ok := matchOriginalRef(value, preResolved, resolved); ok {
			return ref
		}
		if s, ok := value.(string); ok {
			if restored, ok := restoreCompoundInterpolation(s, preResolved, resolved); ok {
				return restored
			}
		}
		if isPureVarRef(preResolved) {
			if ref, ok := matchAnyVariable(value, resolved); ok {
				stats.incRetargeted()
				return ref
			}
			stats.incReplacedWithLiteral()
		}
		return value

	case map[string]any:
		// A complex variable written as a pure ${var.X} takes the remote map whole.
		if isPureVarRef(preResolved) {
			stats.incReplacedWithLiteral()
		}
		preMap, _ := preResolved.AsMap()
		for key, val := range v {
			var childPre dyn.Value
			if preMap.Len() > 0 {
				if p, ok := preMap.GetPairByString(key); ok {
					childPre = p.Value
				}
			}
			v[key] = restoreOriginalRefs(val, childPre, resolved, stats)
		}
		return v

	case []any:
		if isPureVarRef(preResolved) {
			stats.incReplacedWithLiteral()
		}
		preSeq, _ := preResolved.AsSequence()
		for i, val := range v {
			var childPre dyn.Value
			if i < len(preSeq) {
				childPre = preSeq[i]
			}
			v[i] = restoreOriginalRefs(val, childPre, resolved, stats)
		}
		return v

	default:
		// Floats are never restored, so a pure ${var.X} on one always gives way.
		if isPureVarRef(preResolved) {
			stats.incReplacedWithLiteral()
		}
		return value
	}
}

// restoreFromSiblings recursively restores variable references for new
// sequence elements. For each leaf, it consults sibling elements at the same
// relative path: if exactly one unique pure variable reference across siblings
// resolves to the leaf value, that reference is substituted. Multiple
// different matching references are treated as ambiguous and skipped.
func restoreFromSiblings(value any, siblings []dyn.Value, resolved dyn.Value, stats *RestoreStats) any {
	return restoreFromSiblingsAt(value, siblings, resolved, dyn.EmptyPath, stats)
}

func restoreFromSiblingsAt(value any, siblings []dyn.Value, resolved dyn.Value, relPath dyn.Path, stats *RestoreStats) any {
	switch v := value.(type) {
	case string, bool, int64:
		refs := map[string]struct{}{}
		strVal, isStr := value.(string)
		for _, sib := range siblings {
			sv, err := dyn.GetByPath(sib, relPath)
			if err != nil {
				continue
			}
			s, ok := sv.AsString()
			if !ok {
				continue
			}
			if dynvar.IsPureVariableReference(s) {
				rp, ok := resolveReferencePath(s)
				if !ok {
					continue
				}
				rv, getErr := dyn.GetByPath(resolved, rp)
				if getErr != nil {
					continue
				}
				if rv.AsAny() == value {
					refs[s] = struct{}{}
				}
			} else if isStr && dynvar.ContainsVariableReference(s) {
				// Compound interpolation in sibling: try to align the new
				// value against the sibling's template. If all variables
				// match at their positions, the template (possibly with
				// updated literal segments) is used.
				if restored, ok := restoreCompoundInterpolation(strVal, sv, resolved); ok {
					refs[restored] = struct{}{}
				}
			}
		}
		if len(refs) == 1 {
			for ref := range refs {
				stats.incFromSiblings()
				return ref
			}
		}
		return value

	case map[string]any:
		for key, val := range v {
			v[key] = restoreFromSiblingsAt(val, siblings, resolved, relPath.Append(dyn.Key(key)), stats)
		}
		return v

	case []any:
		for i, val := range v {
			v[i] = restoreFromSiblingsAt(val, siblings, resolved, relPath.Append(dyn.Index(i)), stats)
		}
		return v

	default:
		return value
	}
}

// isPureVarRef reports whether the pre-resolved value at the field is a pure
// ${var.X} reference. Used to gate the fallback substitution: only fields that
// already used a variable can be re-targeted to a different variable.
func isPureVarRef(preResolved dyn.Value) bool {
	if !preResolved.IsValid() {
		return false
	}
	s, ok := preResolved.AsString()
	if !ok || !dynvar.IsPureVariableReference(s) {
		return false
	}
	p, ok := dynvar.PureReferenceToPath(s)
	if !ok {
		return false
	}
	return p.HasPrefix(varPrefix)
}

// matchAnyVariable searches all bundle variables for a unique scalar value that
// equals remoteValue. Returns the ${var.X} reference on a unique match, ""
// otherwise. Multiple matches are treated as ambiguous and skipped.
func matchAnyVariable(remoteValue any, resolved dyn.Value) (string, bool) {
	variables, err := dyn.GetByPath(resolved, dyn.NewPath(dyn.Key("variables")))
	if err != nil {
		return "", false
	}
	vmap, ok := variables.AsMap()
	if !ok {
		return "", false
	}
	var match string
	count := 0
	for _, pair := range vmap.Pairs() {
		name, ok := pair.Key.AsString()
		if !ok {
			continue
		}
		v, getErr := dyn.GetByPath(pair.Value, dyn.NewPath(dyn.Key("value")))
		if getErr != nil {
			continue
		}
		switch v.Kind() {
		case dyn.KindString, dyn.KindInt, dyn.KindBool:
			if v.AsAny() == remoteValue {
				match = pathToRef(varPrefix.Append(dyn.Key(name)))
				count++
			}
		case dyn.KindInvalid, dyn.KindMap, dyn.KindSequence, dyn.KindFloat, dyn.KindTime, dyn.KindNil:
			// Skip non-scalar / unsupported variable values.
		}
	}
	if count == 1 {
		return match, true
	}
	return "", false
}

// pathToRef formats a dyn.Path as a "${...}" interpolation reference.
func pathToRef(p dyn.Path) string {
	return "${" + p.String() + "}"
}

// matchOriginalRef checks if the pre-resolved config value at this position
// was a pure variable reference whose resolved value equals remoteValue.
func matchOriginalRef(remoteValue any, preResolved, resolved dyn.Value) (string, bool) {
	if !preResolved.IsValid() {
		return "", false
	}
	s, ok := preResolved.AsString()
	if !ok || !dynvar.IsPureVariableReference(s) {
		return "", false
	}

	resolvedPath, ok := resolveReferencePath(s)
	if !ok {
		return "", false
	}

	resolvedV, err := dyn.GetByPath(resolved, resolvedPath)
	if err != nil {
		return "", false
	}

	if resolvedV.AsAny() == remoteValue {
		return s, true
	}
	return "", false
}

// restoreCompoundInterpolation handles strings with mixed variable references
// and literal text, e.g., "/mnt/${var.account}/raw/landing".
//
// Algorithm: for each variable in the template, find the first occurrence of
// its resolved value in the remote string that no earlier variable took, and
// substitute it back to its raw ${...} form. Variables whose resolved value no longer appears are dropped
// (the user changed them); literal segments can grow, shrink, or disappear
// freely. Returns false if no variable ends up in the result (e.g., the user
// replaced everything with an unrelated string).
//
// Known limitation: substring-matching is unanchored. If ${var.X}="in" and the
// new value contains "in" inside an unrelated word, that occurrence is still
// rewritten to ${var.X}. Variables in the template are processed in order of
// appearance, which is usually what the user expects.
func restoreCompoundInterpolation(remoteValue string, preResolved, resolved dyn.Value) (string, bool) {
	if !preResolved.IsValid() {
		return "", false
	}
	template, ok := preResolved.AsString()
	if !ok || !dynvar.ContainsVariableReference(template) || dynvar.IsPureVariableReference(template) {
		return "", false
	}

	segments := parseTemplateSegments(template, resolved)
	if segments == nil {
		return "", false
	}

	// Values are found in remoteValue itself, at spans that do not overlap: one
	// searched for in the string being rewritten could match inside a reference
	// put back before it and corrupt it, as ${var.my_${var.tier}alog}.
	var matches []templateMatch
	for _, seg := range segments {
		if !seg.isVariable || seg.resolvedValue == "" {
			continue
		}
		for from := 0; ; {
			idx := strings.Index(remoteValue[from:], seg.resolvedValue)
			if idx < 0 {
				break
			}
			start, end := from+idx, from+idx+len(seg.resolvedValue)
			if !slices.ContainsFunc(matches, func(m templateMatch) bool { return start < m.end && m.start < end }) {
				matches = append(matches, templateMatch{start: start, end: end, raw: seg.raw})
				break
			}
			from = start + 1
		}
	}

	slices.SortFunc(matches, func(a, b templateMatch) int { return a.start - b.start })
	// A reference written right after a literal $ reads as an escaped $${...}, so
	// only the ones dynvar still recognizes where they were written are kept.
	for {
		result, written := spliceMatches(remoteValue, matches)
		kept := matches[:0:0]
		if ref, ok := dynvar.NewRef(dyn.V(result)); ok {
			for i, m := range matches {
				if slices.Contains(ref.Spans, [2]int{written[i], written[i] + len(m.raw)}) {
					kept = append(kept, m)
				}
			}
		}
		if len(kept) == len(matches) {
			if len(kept) == 0 {
				return "", false
			}
			return result, true
		}
		matches = kept
	}
}

// templateMatch is a span of the edited value that a reference is written over.
type templateMatch struct {
	start, end int
	raw        string
}

// spliceMatches writes each match's raw reference over its span of remoteValue,
// which are sorted and do not overlap, and returns where each one starts.
func spliceMatches(remoteValue string, matches []templateMatch) (string, []int) {
	var sb strings.Builder
	written := make([]int, len(matches))
	consumed := 0
	for i, m := range matches {
		sb.WriteString(remoteValue[consumed:m.start])
		written[i] = sb.Len()
		sb.WriteString(m.raw)
		consumed = m.end
	}
	sb.WriteString(remoteValue[consumed:])
	return sb.String(), written
}

// templateSegment represents either a literal string or a variable reference
// within a template string.
type templateSegment struct {
	raw           string // as it appears in the template (literal text or "${var.X}")
	isVariable    bool
	resolvedValue string // only set for variable segments
}

// parseTemplateSegments splits a template string like "/mnt/${var.X}/raw"
// into alternating literal and variable segments, resolving each variable.
// Returns nil if any variable can't be resolved.
func parseTemplateSegments(template string, resolved dyn.Value) []templateSegment {
	ref, ok := dynvar.NewRef(dyn.V(template))
	if !ok {
		return nil
	}

	var segments []templateSegment
	cursor := 0

	for _, m := range ref.Matches {
		fullMatch := m[0]

		idx := strings.Index(template[cursor:], fullMatch)
		if idx < 0 {
			return nil
		}

		if idx > 0 {
			segments = append(segments, templateSegment{
				raw: template[cursor : cursor+idx],
			})
		}

		resolvedPath, ok := resolveReferencePath(fullMatch)
		if !ok {
			return nil
		}

		resolvedV, err := dyn.GetByPath(resolved, resolvedPath)
		if err != nil {
			return nil
		}

		resolvedStr, ok := resolvedV.AsString()
		if !ok {
			return nil
		}

		segments = append(segments, templateSegment{
			raw:           fullMatch,
			isVariable:    true,
			resolvedValue: resolvedStr,
		})

		cursor += idx + len(fullMatch)
	}

	if cursor < len(template) {
		segments = append(segments, templateSegment{
			raw: template[cursor:],
		})
	}

	return segments
}

// preResolvedValueAt returns the pre-resolved dyn.Value at the field path,
// if the field exists in the merged pre-resolved config.
func preResolvedValueAt(preResolved dyn.Value, fieldPath string) (dyn.Value, bool) {
	node, err := structpath.ParsePath(fieldPath)
	if err != nil {
		return dyn.InvalidValue, false
	}
	p, ok := dyn.FromStructPath(node)
	if !ok {
		return dyn.InvalidValue, false
	}
	v, err := dyn.GetByPath(preResolved, p)
	if err != nil {
		return dyn.InvalidValue, false
	}
	return v, true
}

// alignBySource returns preResolved with the elements of each list in the order of
// the same list in config, the resolved config, each matched to the element of config
// defined at the same source location. Tasks are sorted by key, and a key written as a
// reference sorts elsewhere once it is resolved, so the same position can hold another
// task in each. An element of config that matches none, or several, is left invalid.
func alignBySource(config, preResolved dyn.Value) dyn.Value {
	switch preResolved.Kind() {
	case dyn.KindMap:
		out := dyn.NewMapping()
		for _, pair := range preResolved.MustMap().Pairs() {
			key := pair.Key.MustString()
			out.SetLoc(key, pair.Key.Locations(), alignBySource(config.Get(key), pair.Value))
		}
		return dyn.NewValue(out, preResolved.Locations())
	case dyn.KindSequence:
		configElems, ok := config.AsSequence()
		if !ok {
			return preResolved
		}
		elems, _ := preResolved.AsSequence()
		out := make([]dyn.Value, len(configElems))
		for i, configElem := range configElems {
			out[i] = alignBySource(configElem, sameSource(elems, configElem))
		}
		return dyn.NewValue(out, preResolved.Locations())
	default:
		return preResolved
	}
}

// sameSource returns the element of elems defined where elem is, or an invalid value. An
// element merged from several definitions has the locations of each, in merge order. Keys
// that only became equal once resolved, such as k and ${var.x} with x set to k, leave those
// definitions apart in elems, so they are merged here in that order.
func sameSource(elems []dyn.Value, elem dyn.Value) dyn.Value {
	locations := elem.Locations()
	merged := dyn.InvalidValue
	for len(locations) > 0 {
		part := dyn.InvalidValue
		for _, e := range elems {
			n := len(e.Locations())
			if n == 0 || n > len(locations) || !slices.Equal(e.Locations(), locations[:n]) {
				continue
			}
			if part.IsValid() {
				return dyn.InvalidValue
			}
			part = e
		}
		if !part.IsValid() {
			return dyn.InvalidValue
		}
		locations = locations[len(part.Locations()):]
		if !merged.IsValid() {
			merged = part
			continue
		}
		var err error
		if merged, err = merge.Merge(merged, part); err != nil {
			return dyn.InvalidValue
		}
	}
	return merged
}

// ancestorIsVariableReference reports whether an ancestor of fieldPath resolves to a
// scalar variable reference in the pre-resolved config (e.g. spark_conf:
// ${var.spark_conf}). A nested key or index cannot be written into such a scalar,
// so config-remote-sync skips the change. fieldPath is a merged-index path, the
// same space as FieldChange.originalPath.
func ancestorIsVariableReference(preResolved dyn.Value, fieldPath string) bool {
	node, err := structpath.ParsePattern(fieldPath)
	if err != nil {
		return false
	}
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		v, ok := preResolvedValueAt(preResolved, parent.String())
		if !ok {
			continue
		}
		s, ok := v.AsString()
		return ok && dynvar.ContainsVariableReference(s)
	}
	return false
}

// definedField returns the field a key path addresses in the pre-resolved config.
// Index paths are left to the sibling lookup: an added element is new even when
// another one sits at its position.
func definedField(preResolved dyn.Value, fieldPath string) (dyn.Value, bool) {
	node, err := structpath.ParsePattern(fieldPath)
	if err != nil {
		return dyn.InvalidValue, false
	}
	if _, ok := node.StringKey(); !ok {
		return dyn.InvalidValue, false
	}
	return preResolvedValueAt(preResolved, fieldPath)
}

// sequenceSiblings returns the sibling elements of the parent sequence when
// the field change represents adding a new element to a sequence. The path's
// last component must be an index ([*] or [N]) and the parent must resolve
// to a sequence in the pre-resolved config. Returns false for non-sequence
// Adds (e.g., new map fields).
func sequenceSiblings(preResolved dyn.Value, fieldPath string) ([]dyn.Value, bool) {
	node, err := structpath.ParsePattern(fieldPath)
	if err != nil {
		return nil, false
	}
	_, hasIndex := node.Index()
	if !hasIndex && !node.BracketStar() {
		return nil, false
	}
	parentValue, ok := preResolvedValueAt(preResolved, node.Parent().String())
	if !ok {
		return nil, false
	}
	seq, ok := parentValue.AsSequence()
	if !ok {
		return nil, false
	}
	return seq, true
}

// writesToOverride reports whether fc is written to the selected target's override
// block.
func writesToOverride(fc FieldChange) bool {
	return strings.HasPrefix(fc.WritePath, "targets.") || strings.HasPrefix(fc.WritePath, "targets[")
}

// withoutTargetScopedReferences blanks the strings in each sibling that reference
// something another target lacks. They are replaced rather than dropped so that
// sequence positions inside a sibling stay where restoreFromSiblings looks for them.
func withoutTargetScopedReferences(siblings []dyn.Value, unselected dyn.Value) []dyn.Value {
	filtered := make([]dyn.Value, len(siblings))
	for i, sibling := range siblings {
		filtered[i], _ = dyn.Walk(sibling, func(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
			ref, ok := dynvar.NewRef(v)
			if ok && slices.ContainsFunc(ref.References(), func(r string) bool { return !existsInEveryTarget(r, unselected) }) {
				return dyn.NilValue, nil
			}
			return v, nil
		})
	}
	return filtered
}

// existsInEveryTarget reports whether every target of the unselected config defines
// what reference points to. A target replaces a variable's value as a whole, so a
// field of a complex variable must be in each target's own value, or in the root
// default when the target assigns none, following transitive references through
// other variables. A target with neither takes its value from outside the
// configuration, such as the variable overrides file, so it is not checked, except
// for a ${variables.X.default...} reference, which that value never sets, or a
// lookup variable, which resolves to a scalar ID. A resource or an artifact must
// be defined at the top level or by every target, and so must a field of it that
// the configuration writes; one it does not write, such as id, comes from the
// deployment. One that no part of the configuration defines, such as a resource
// that Python code defines, is kept, since the configuration cannot tell which
// targets have it. Every target assigns every declared variable, so a plain
// ${var.X} always exists, as do the other roots.
func existsInEveryTarget(reference string, unselected dyn.Value) bool {
	p, err := dyn.NewPathFromString(reference)
	if err != nil {
		return false
	}
	has := func(v dyn.Value, p dyn.Path) bool {
		_, err := dyn.GetByPath(v, p)
		return err == nil
	}
	targets, _ := unselected.Get("targets").AsMap()

	if name, field, fromDefault, ok := parseVarReference(p); ok {
		if len(field) == 0 && !fromDefault {
			return true
		}
		for _, target := range targets.Pairs() {
			if !varFieldExistsInTarget(name, field, fromDefault, target.Value, unselected, nil) {
				return false
			}
		}
		return true
	}

	if len(p) >= 3 && p[0].Key() == "resources" || len(p) >= 2 && p[0].Key() == "artifacts" {
		resource := p[:2]
		if p[0].Key() == "resources" {
			resource = p[:3]
		}
		defined, written := has(unselected, resource), has(unselected, p)
		for _, target := range targets.Pairs() {
			defined = defined || has(target.Value, resource)
			written = written || has(target.Value, p)
		}
		if !defined {
			return true
		}
		for _, target := range targets.Pairs() {
			if !has(unselected, resource) && !has(target.Value, resource) {
				return false
			}
			if written && !has(unselected, p) && !has(target.Value, p) {
				return false
			}
		}
		return true
	}

	return true
}

func parseVarReference(p dyn.Path) (name string, field dyn.Path, fromDefault, ok bool) {
	switch {
	case len(p) >= 2 && p[0].Key() == "var" && p[1].Key() != "":
		return p[1].Key(), p[2:], false, true
	case len(p) >= 3 && p[0].Key() == "variables" && p[1].Key() != "" && (p[2].Key() == "value" || p[2].Key() == "default"):
		return p[1].Key(), p[3:], p[2].Key() == "default", true
	default:
		return "", nil, false, false
	}
}

func varFieldExistsInTarget(name string, field dyn.Path, fromDefault bool, target, unselected dyn.Value, seen []string) bool {
	value := unselected.Get("variables").Get(name)
	if assigned := target.Get("variables").Get(name); assigned.IsValid() && (assigned.Get("default").IsValid() || assigned.Get("lookup").IsValid()) {
		value = assigned
	}
	if !value.IsValid() {
		return false
	}
	def := value.Get("default")
	if def.Kind() == dyn.KindInvalid || def.Kind() == dyn.KindNil {
		if fromDefault {
			return false
		}
		if lookup := value.Get("lookup"); lookup.IsValid() && lookup.Kind() != dyn.KindNil {
			return len(field) == 0
		}
		return true
	}

	cur := def
	for len(field) > 0 {
		if s, ok := cur.AsString(); ok {
			if refPath, ok := dynvar.PureReferenceToPath(s); ok {
				if refName, refField, refFromDefault, ok := parseVarReference(refPath); ok {
					kind := "value"
					if refFromDefault {
						kind = "default"
					}
					key := dyn.NewPath(dyn.Key("variables"), dyn.Key(refName), dyn.Key(kind)).Append(refField...).String()
					if slices.Contains(seen, key) {
						return false
					}
					return varFieldExistsInTarget(refName, refField.Append(field...), refFromDefault, target, unselected, append(seen, key))
				}
			}
			return false
		}
		next, err := dyn.GetByPath(cur, field[:1])
		if err != nil {
			return false
		}
		cur = next
		field = field[1:]
	}
	return true
}
