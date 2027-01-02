package configsync

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// varPrefix is the path prefix for the ${var.X} shorthand.
var varPrefix = structpath.NewStringKey(nil, "var")

// RestoreVariableReferences replaces hardcoded change values with variable
// references (${var.foo}, ${bundle.target}, ${resources.X.Y.id}) when the
// value can be traced back to a reference in the original YAML. Resource IDs
// are injected from state since they aren't materialized into the resolved
// config's tree.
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
func RestoreVariableReferences(ctx context.Context, b *bundle.Bundle, fieldChanges []FieldChange, preResolved, unselected structvar.View, stats *RestoreStats) error {
	if !preResolved.IsValid() {
		return errors.New("pre-resolved config unavailable; variable-backed fields will be hardcoded")
	}
	resolved := resolvedConfig{view: b.Config.View(), overrides: map[string]any{}}

	// Mirror mutator.lookup's source-linked deployment override: when enabled,
	// ${workspace.file_path} resolves to b.SyncRootPath rather than the typed
	// workspace.file_path field (which still holds the default deploy path).
	// Without this, substring matching against the typed value misses the
	// actual deployed path and variables are lost on Replace. Keep this in
	// sync with mutator.lookup if new overrides are added there.
	if b.IsSourceLinkedDeployment() {
		resolved.overrides["workspace.file_path"] = b.SyncRootPath
	}

	// Augment resolved with resource IDs from state — only when the config
	// actually uses ${resources.X.Y.id} references. The IDs aren't materialized
	// into b.Config (they live in the StateDB), so we inject them here
	// to enable sibling-based restoration. Skipped entirely for bundles with
	// no resource refs to avoid opening state DB files unnecessarily.
	resourceRefs := collectResourceIDRefs(preResolved)
	if len(resourceRefs) > 0 {
		if lookup := resourceIDLookup(b); lookup != nil {
			injectResourceIDs(ctx, resolved, resourceRefs, lookup)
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
// variable resolution. The resulting configuration is fully merged across files
// and targets, yet retains ${...} references as literal strings, with its lists
// in the order of b's (see alignBySource). unselected is the same configuration
// before target selection, which still holds every target's overrides. Returns
// invalid views if loading fails (restoration is then skipped).
func LoadPreResolvedConfig(ctx context.Context, b *bundle.Bundle) (merged, unselected structvar.View) {
	fresh := &bundle.Bundle{
		BundleRootPath: b.BundleRootPath,
		BundleRoot:     b.BundleRoot,
	}
	mutator.DefaultMutators(ctx, fresh)
	// Target selection changes the configuration in place: keep a copy of it before.
	tree := fresh.Config.View().AsAny()
	unselected = structvar.NewView(&tree, nil, nil)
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

	// Put back the variable references that target selection replaced with the variable's
	// value to merge a target override into it (for example tasks: ${var.job_tasks}). The
	// value's nodes are located in the variable's default, which every target reads, so a
	// change there is left unapplied like any other change under a variable reference.
	if err := fresh.Config.RestoreInlinedReferences(); err != nil {
		log.Warnf(ctx, "config-remote-sync: cannot restore the variable references of target overrides: %v", err)
	}
	return alignBySource(b.Config.View(), fresh.Config.View()), unselected
}

// resolvedConfig is the bundle's resolved configuration plus values that are known
// only outside of it (the source-linked file path, resource IDs from state).
type resolvedConfig struct {
	view      structvar.View
	overrides map[string]any // by path
}

// lookup returns the value at path as a Go value, and whether it exists.
func (c resolvedConfig) lookup(path *structpath.PathNode) (any, bool) {
	if v, ok := c.overrides[path.String()]; ok {
		return v, true
	}
	v := c.view.Lookup(path)
	if !v.IsValid() {
		return nil, false
	}
	return v.AsAny(), true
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
func collectResourceIDRefs(preResolved structvar.View) []*structpath.PathNode {
	seen := map[string]bool{}
	var paths []*structpath.PathNode
	_ = structvar.Walk(preResolved, func(_ *structpath.PathNode, v structvar.View) error {
		s, ok := v.AsString()
		if !ok || !structvar.IsPureVariableReference(s) || seen[s] {
			return nil
		}
		seen[s] = true
		p, ok := structpath.PureReferenceToPath(s)
		if !ok || p.Len() != 4 || p.KeyAt(0) != "resources" || p.KeyAt(3) != "id" {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	return paths
}

// injectResourceIDs records IDs from state for the given resource reference paths in
// resolved. Skips references whose IDs aren't in state.
func injectResourceIDs(ctx context.Context, resolved resolvedConfig, paths []*structpath.PathNode, lookupID func(string) string) {
	for _, p := range paths {
		resourceKey := p.Prefix(3).KeyString()
		id := lookupID(resourceKey)
		if id == "" {
			log.Debugf(ctx, "variable restoration: no state entry for resource %q", resourceKey)
			continue
		}
		resolved.overrides[p.String()] = id
	}
}

// resolveReferencePath converts a variable reference string to the path
// where its resolved value can be found in the bundle config. It applies the
// same ${var.X} → variables.X.value shorthand rewriting as the variable
// resolution mutator.
func resolveReferencePath(refStr string) (*structpath.PathNode, bool) {
	p, ok := structpath.PureReferenceToPath(refStr)
	if !ok {
		return nil, false
	}

	if p.HasPrefix(varPrefix) && p.Len() >= 2 {
		newPath := structpath.NewPath(nil, "variables", p.KeyAt(1), "value")
		return structpath.Join(newPath, p.AsSlice()[2:]...), true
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
func restoreOriginalRefs(value any, preResolved structvar.View, resolved resolvedConfig, stats *RestoreStats) any {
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
		for key, val := range v {
			v[key] = restoreOriginalRefs(val, preResolved.Get(key), resolved, stats)
		}
		return v

	case []any:
		if isPureVarRef(preResolved) {
			stats.incReplacedWithLiteral()
		}
		for i, val := range v {
			v[i] = restoreOriginalRefs(val, preResolved.Index(i), resolved, stats)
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
func restoreFromSiblings(value any, siblings []structvar.View, resolved resolvedConfig, stats *RestoreStats) any {
	return restoreFromSiblingsAt(value, siblings, resolved, nil, stats)
}

func restoreFromSiblingsAt(value any, siblings []structvar.View, resolved resolvedConfig, relPath *structpath.PathNode, stats *RestoreStats) any {
	switch v := value.(type) {
	case string, bool, int64:
		refs := map[string]struct{}{}
		strVal, isStr := value.(string)
		for _, sib := range siblings {
			sv := sib.Lookup(relPath)
			s, ok := sv.AsString()
			if !ok {
				continue
			}
			if structvar.IsPureVariableReference(s) {
				rp, ok := resolveReferencePath(s)
				if !ok {
					continue
				}
				rv, found := resolved.lookup(rp)
				if !found {
					continue
				}
				if equalValues(rv, value) {
					refs[s] = struct{}{}
				}
			} else if isStr && structvar.ContainsVariableReference(s) {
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
			v[key] = restoreFromSiblingsAt(val, siblings, resolved, structpath.NewStringKey(relPath, key), stats)
		}
		return v

	case []any:
		for i, val := range v {
			v[i] = restoreFromSiblingsAt(val, siblings, resolved, structpath.NewIndex(relPath, i), stats)
		}
		return v

	default:
		return value
	}
}

// isPureVarRef reports whether the pre-resolved value at the field is a pure
// ${var.X} reference. Used to gate the fallback substitution: only fields that
// already used a variable can be re-targeted to a different variable.
func isPureVarRef(preResolved structvar.View) bool {
	if !preResolved.IsValid() {
		return false
	}
	s, ok := preResolved.AsString()
	if !ok || !structvar.IsPureVariableReference(s) {
		return false
	}
	p, ok := structpath.PureReferenceToPath(s)
	return ok && p.HasPrefix(varPrefix)
}

// matchAnyVariable searches all bundle variables for a unique scalar value that
// equals remoteValue. Returns the ${var.X} reference on a unique match, ""
// otherwise. Multiple matches are treated as ambiguous and skipped.
func matchAnyVariable(remoteValue any, resolved resolvedConfig) (string, bool) {
	var match string
	count := 0
	for name, variable := range resolved.view.Get("variables").MapItems() {
		v := variable.Get("value")
		switch v.Kind() {
		case structvar.KindString, structvar.KindInt, structvar.KindBool:
			if equalValues(v.AsAny(), remoteValue) {
				match = pathToRef(structpath.NewStringKey(varPrefix, name))
				count++
			}
		case structvar.KindInvalid, structvar.KindMap, structvar.KindSequence, structvar.KindFloat, structvar.KindTime, structvar.KindNil:
			// Skip non-scalar / unsupported variable values.
		}
	}
	if count == 1 {
		return match, true
	}
	return "", false
}

// pathToRef formats a path as a "${...}" interpolation reference.
func pathToRef(p *structpath.PathNode) string {
	return "${" + p.String() + "}"
}

// matchOriginalRef checks if the pre-resolved config value at this position
// was a pure variable reference whose resolved value equals remoteValue.
func matchOriginalRef(remoteValue any, preResolved structvar.View, resolved resolvedConfig) (string, bool) {
	if !preResolved.IsValid() {
		return "", false
	}
	s, ok := preResolved.AsString()
	if !ok || !structvar.IsPureVariableReference(s) {
		return "", false
	}

	resolvedPath, ok := resolveReferencePath(s)
	if !ok {
		return "", false
	}

	resolvedV, found := resolved.lookup(resolvedPath)
	if !found {
		return "", false
	}

	if equalValues(resolvedV, remoteValue) {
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
func restoreCompoundInterpolation(remoteValue string, preResolved structvar.View, resolved resolvedConfig) (string, bool) {
	if !preResolved.IsValid() {
		return "", false
	}
	template, ok := preResolved.AsString()
	if !ok || !structvar.ContainsVariableReference(template) || structvar.IsPureVariableReference(template) {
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
	// only the ones structvar still recognizes where they were written are kept.
	for {
		result, written := spliceMatches(remoteValue, matches)
		kept := matches[:0:0]
		if ref, ok := structvar.NewRef(result); ok {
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
func parseTemplateSegments(template string, resolved resolvedConfig) []templateSegment {
	ref, ok := structvar.NewRef(template)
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

		resolvedV, found := resolved.lookup(resolvedPath)
		if !found {
			return nil
		}

		resolvedStr, ok := resolvedV.(string)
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

// preResolvedValueAt returns the pre-resolved value at the field path,
// if the field exists in the merged pre-resolved config.
func preResolvedValueAt(preResolved structvar.View, fieldPath string) (structvar.View, bool) {
	p, err := structpath.ParsePath(fieldPath)
	if err != nil {
		return structvar.View{}, false
	}
	v := preResolved.Lookup(p)
	return v, v.IsValid()
}

// alignBySource returns preResolved with the elements of each list in the order of
// the same list in config, the resolved config, each matched to the element of config
// defined at the same source location. Tasks are sorted by key, and a key written as a
// reference sorts elsewhere once it is resolved, so the same position can hold another
// task in each. An element of config that matches none, or several, is left null.
func alignBySource(config, preResolved structvar.View) structvar.View {
	tree, locs := alignTree(config, preResolved)
	return structvar.NewView(&tree, nil, locs)
}

// alignTree returns the configuration tree of preResolved aligned to config (see
// [alignBySource]) and its locations.
func alignTree(config, preResolved structvar.View) (any, *structvar.Locations) {
	if !preResolved.IsValid() {
		return nil, nil
	}
	switch preResolved.Kind() {
	case structvar.KindMap:
		out := map[string]any{}
		locs := (*structvar.Locations)(nil).WithLocations(preResolved.Locations())
		for key, child := range preResolved.MapItems() {
			tree, childLocs := alignTree(config.Get(key), child)
			out[key] = tree
			locs = locs.With(structpath.NewStringKey(nil, key), childLocs)
		}
		return out, locs
	case structvar.KindSequence:
		if config.Kind() != structvar.KindSequence {
			return preResolved.AsAny(), preResolved.Locs()
		}
		var elems []structvar.View
		for _, e := range preResolved.Sequence() {
			elems = append(elems, e)
		}
		out := []any{} //nolint:gocritic // an empty list stays a list, not null
		locs := (*structvar.Locations)(nil).WithLocations(preResolved.Locations())
		i := 0
		for _, configElem := range config.Sequence() {
			tree, elemLocs := alignTree(configElem, sameSource(elems, configElem))
			out = append(out, tree)
			locs = locs.With(structpath.NewIndex(nil, i), elemLocs)
			i++
		}
		return out, locs
	default:
		return preResolved.AsAny(), preResolved.Locs()
	}
}

// sameSource returns the element of elems defined where elem is, or an invalid view. An
// element merged from several definitions has the locations of each, in merge order. Keys
// that only became equal once resolved, such as k and ${var.x} with x set to k, leave those
// definitions apart in elems, so they are merged here in that order.
func sameSource(elems []structvar.View, elem structvar.View) structvar.View {
	locations := elem.Locations()
	var merged *structvar.StructVar
	for len(locations) > 0 {
		var part structvar.View
		for _, e := range elems {
			n := len(e.Locations())
			if n == 0 || n > len(locations) || !slices.Equal(e.Locations(), locations[:n]) {
				continue
			}
			if part.IsValid() {
				return structvar.View{}
			}
			part = e
		}
		if !part.IsValid() {
			return structvar.View{}
		}
		locations = locations[len(part.Locations()):]
		if merged == nil {
			var tree any
			merged = &structvar.StructVar{Value: &tree}
			if _, err := merged.Assign(nil, part); err != nil {
				return structvar.View{}
			}
			continue
		}
		if err := merged.Merge(nil, part); err != nil {
			return structvar.View{}
		}
	}
	if merged == nil {
		return structvar.View{}
	}
	return merged.View()
}

// ancestorIsVariableReference reports whether an ancestor of fieldPath resolves to a
// scalar variable reference in the pre-resolved config (e.g. spark_conf:
// ${var.spark_conf}). A nested key or index cannot be written into such a scalar,
// so config-remote-sync skips the change. fieldPath is a merged-index path, the
// same space as FieldChange.originalPath.
func ancestorIsVariableReference(preResolved structvar.View, fieldPath string) bool {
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
		return ok && structvar.ContainsVariableReference(s)
	}
	return false
}

// definedField returns the field a key path addresses in the pre-resolved config.
// Index paths are left to the sibling lookup: an added element is new even when
// another one sits at its position.
func definedField(preResolved structvar.View, fieldPath string) (structvar.View, bool) {
	node, err := structpath.ParsePattern(fieldPath)
	if err != nil {
		return structvar.View{}, false
	}
	if _, ok := node.StringKey(); !ok {
		return structvar.View{}, false
	}
	return preResolvedValueAt(preResolved, fieldPath)
}

// sequenceSiblings returns the sibling elements of the parent sequence when
// the field change represents adding a new element to a sequence. The path's
// last component must be an index ([*] or [N]) and the parent must resolve
// to a sequence in the pre-resolved config. Returns false for non-sequence
// Adds (e.g., new map fields).
func sequenceSiblings(preResolved structvar.View, fieldPath string) ([]structvar.View, bool) {
	node, err := structpath.ParsePattern(fieldPath)
	if err != nil {
		return nil, false
	}
	_, hasIndex := node.Index()
	if !hasIndex && !node.BracketStar() {
		return nil, false
	}
	parentValue, ok := preResolvedValueAt(preResolved, node.Parent().String())
	if !ok || parentValue.Kind() != structvar.KindSequence {
		return nil, false
	}
	var seq []structvar.View
	for _, elem := range parentValue.Sequence() {
		seq = append(seq, elem)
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
func withoutTargetScopedReferences(siblings []structvar.View, unselected structvar.View) []structvar.View {
	filtered := make([]structvar.View, len(siblings))
	for i, sibling := range siblings {
		tree := blankTargetScopedReferences(sibling.AsAny(), unselected)
		filtered[i] = structvar.NewView(&tree, nil, sibling.Locs())
	}
	return filtered
}

func blankTargetScopedReferences(v any, unselected structvar.View) any {
	switch v := v.(type) {
	case string:
		ref, ok := structvar.NewRef(v)
		if ok && slices.ContainsFunc(ref.References(), func(r string) bool { return !existsInEveryTarget(r, unselected) }) {
			return nil
		}
		return v
	case map[string]any:
		for k, c := range v {
			v[k] = blankTargetScopedReferences(c, unselected)
		}
		return v
	case []any:
		for i, c := range v {
			v[i] = blankTargetScopedReferences(c, unselected)
		}
		return v
	default:
		return v
	}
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
func existsInEveryTarget(reference string, unselected structvar.View) bool {
	p, err := structpath.ParsePath(reference)
	if err != nil {
		return false
	}
	has := func(v structvar.View, p *structpath.PathNode) bool {
		return v.Lookup(p).IsValid()
	}
	var targets []structvar.View
	for _, target := range unselected.Get("targets").MapItems() {
		targets = append(targets, target)
	}

	if name, field, fromDefault, ok := parseVarReference(p); ok {
		if field == nil && !fromDefault {
			return true
		}
		for _, target := range targets {
			if !varFieldExistsInTarget(name, field, fromDefault, target, unselected, nil) {
				return false
			}
		}
		return true
	}

	root := p.KeyAt(0)
	if p.Len() >= 3 && root == "resources" || p.Len() >= 2 && root == "artifacts" {
		resource := p.Prefix(2)
		if root == "resources" {
			resource = p.Prefix(3)
		}
		defined, written := has(unselected, resource), has(unselected, p)
		for _, target := range targets {
			defined = defined || has(target, resource)
			written = written || has(target, p)
		}
		if !defined {
			return true
		}
		for _, target := range targets {
			if !has(unselected, resource) && !has(target, resource) {
				return false
			}
			if written && !has(unselected, p) && !has(target, p) {
				return false
			}
		}
		return true
	}

	return true
}

// parseVarReference splits a reference to a variable into the variable's name, the
// path of a field below its value (nil for the whole value), and whether it reads the
// default.
func parseVarReference(p *structpath.PathNode) (name string, field *structpath.PathNode, fromDefault, ok bool) {
	switch {
	case p.Len() >= 2 && p.KeyAt(0) == "var" && p.KeyAt(1) != "":
		return p.KeyAt(1), p.SkipPrefix(2), false, true
	case p.Len() >= 3 && p.KeyAt(0) == "variables" && p.KeyAt(1) != "" && (p.KeyAt(2) == "value" || p.KeyAt(2) == "default"):
		return p.KeyAt(1), p.SkipPrefix(3), p.KeyAt(2) == "default", true
	default:
		return "", nil, false, false
	}
}

func varFieldExistsInTarget(name string, field *structpath.PathNode, fromDefault bool, target, unselected structvar.View, seen []string) bool {
	value := unselected.Get("variables").Get(name)
	if assigned := target.Get("variables").Get(name); assigned.IsValid() && (assigned.Get("default").IsValid() || assigned.Get("lookup").IsValid()) {
		value = assigned
	}
	if !value.IsValid() {
		return false
	}
	def := value.Get("default")
	if def.Kind() == structvar.KindInvalid || def.Kind() == structvar.KindNil {
		if fromDefault {
			return false
		}
		if lookup := value.Get("lookup"); lookup.IsValid() && lookup.Kind() != structvar.KindNil {
			return field == nil
		}
		return true
	}

	cur := def
	for field != nil {
		if s, ok := cur.AsString(); ok {
			if refPath, ok := structpath.PureReferenceToPath(s); ok {
				if refName, refField, refFromDefault, ok := parseVarReference(refPath); ok {
					kind := "value"
					if refFromDefault {
						kind = "default"
					}
					key := structpath.Join(structpath.NewPath(nil, "variables", refName, kind), refField.AsSlice()...).String()
					if slices.Contains(seen, key) {
						return false
					}
					return varFieldExistsInTarget(refName, structpath.Join(refField, field.AsSlice()...), refFromDefault, target, unselected, append(seen, key))
				}
			}
			return false
		}
		next := cur.Lookup(field.Prefix(1))
		if !next.IsValid() {
			return false
		}
		cur = next
		field = field.SkipPrefix(1)
	}
	return true
}

// equalValues reports whether two configuration values are equal, treating integers of
// different Go types as equal: variables decoded from YAML hold int, while typed
// fields of the remote resource hold int64.
func equalValues(a, b any) bool {
	ai, aok := asInt64(a)
	bi, bok := asInt64(b)
	if aok || bok {
		return aok && bok && ai == bi
	}
	return a == b
}

func asInt64(v any) (int64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	default:
		return 0, false
	}
}
