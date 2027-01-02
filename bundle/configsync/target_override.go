package configsync

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
)

// targetOverrideFields lists the fields whose value is meant to differ per target, such as a
// job's pause_status: pausing or resuming a job on a development target is part of the dev
// loop, and must not change what other targets deploy. Patterns name map keys only, not list
// elements.
var targetOverrideFields = []string{
	"resources.jobs.*.schedule.pause_status",
	"resources.jobs.*.trigger.pause_status",
	"resources.jobs.*.continuous.pause_status",
}

const (
	otherTargetsReason   = "writing it would also change other targets"
	sharedOverrideReason = "the mapping it would be written to is shared through a YAML anchor"
)

// RouteToTargetOverride writes a change of a field in targetOverrideFields only where the
// selected target alone reads it. One the target's override sets is written there, and one the
// config sets on the resource to a ${var.X} reference is written to a new override of the
// resource in the target, so the reference every target resolves is kept. Any other such change
// that other targets would read, written to the resource every target shares or to an override
// shared through a YAML anchor, is left unapplied with its reason, as ResolveChanges does.
//
// unselected is the config before target selection (see LoadPreResolvedConfig). It returns the
// changes to write, skipped with the resources it left a change of unapplied, and how many
// changes it left unapplied.
func RouteToTargetOverride(ctx context.Context, target string, changes Changes, fieldChanges []FieldChange, skipped []SkippedChange, preResolved, unselected dyn.Value) ([]FieldChange, []SkippedChange, int) {
	if target == "" {
		return fieldChanges, skipped, 0
	}
	docs := sourceDocs{}
	otherTargets := hasOtherTargets(unselected, target)
	count := 0
	kept := fieldChanges[:0]
	for _, fc := range fieldChanges {
		node, reason := routeToTargetOverride(docs, target, &fc, otherTargets, preResolved, unselected)
		var resourceKey string
		var change *ConfigChangeDesc
		if reason != "" {
			resourceKey, change = reportedChange(changes, node)
		}
		// A change the output does not list could not be reported as left unapplied.
		if change == nil {
			kept = append(kept, fc)
			continue
		}
		count++
		leaveUnapplied(ctx, change, node.String(), reason)
		if !change.remoteUnchanged && !slices.ContainsFunc(skipped, func(s SkippedChange) bool {
			return s.ResourceKey == resourceKey && s.Reason == SkipReasonUnappliedChanges
		}) {
			skipped = append(skipped, SkippedChange{ResourceKey: resourceKey, Reason: SkipReasonUnappliedChanges})
		}
	}
	slices.SortStableFunc(skipped, func(a, b SkippedChange) int { return strings.Compare(a.ResourceKey, b.ResourceKey) })
	return kept, skipped, count
}

// routeToTargetOverride points fc at the target's override when it changes a field in
// targetOverrideFields, and returns the field and why the change is left unapplied, if it is.
func routeToTargetOverride(docs sourceDocs, target string, fc *FieldChange, otherTargets bool, preResolved, unselected dyn.Value) (*structpath.PathNode, string) {
	if fc.Change.Operation != OperationReplace && fc.Change.Operation != OperationAdd {
		return nil, ""
	}
	node, path, ok := targetOverridePath(fc.originalPath)
	if !ok {
		return nil, ""
	}
	override := append(dyn.NewPath(dyn.Key("targets"), dyn.Key(target)), path...)
	writePath := targetPrefixedPath(target, (*structpath.PatternNode)(node))
	if value, err := dyn.GetByPath(unselected, override); err == nil {
		// ResolveChanges writes it to the override that sets it.
		if docs.aliased(value.Location().File, writePath) {
			return node, sharedOverrideReason
		}
		return node, ""
	}
	if value, _ := dyn.GetByPath(preResolved, path); isPureVarRef(value) {
		file := closestLocation(unselected, override)
		if file != "" && writesTarget(docs, file, target) && docs.addSkipReason(file, writePath, "") == "" {
			change := *fc.Change
			change.Operation = OperationAdd
			fc.FilePath = file
			fc.Change = &change
			fc.WritePath = writePath
			fc.AltWritePath = ""
			return node, ""
		}
	}
	// A mapping only the target's override defines gets the new field there (see newFieldBlock).
	if _, err := dyn.GetByPath(unselected, path[:len(path)-1]); err != nil {
		return node, ""
	}
	if otherTargets {
		return node, otherTargetsReason
	}
	return node, ""
}

// targetOverridePath parses path when it matches one of targetOverrideFields. It matches the
// parsed segments, since a key with a space or a quote is written in brackets.
func targetOverridePath(path string) (*structpath.PathNode, dyn.Path, bool) {
	node, err := structpath.ParsePath(path)
	if err != nil || !slices.ContainsFunc(targetOverrideFields, func(field string) bool {
		pattern, err := structpath.ParsePattern(field)
		return err == nil && node.Len() == pattern.Len() && node.HasPatternPrefix(pattern)
	}) {
		return nil, nil, false
	}
	p, ok := dyn.FromStructPath(node)
	return node, p, ok
}

// reportedChange returns the resource key and the change the output lists for node, a field
// of a resource.
func reportedChange(changes Changes, node *structpath.PathNode) (string, *ConfigChangeDesc) {
	var keys []string
	for _, n := range node.Prefix(3).AsSlice() {
		key, _ := n.StringKey()
		keys = append(keys, key)
	}
	resourceKey := strings.Join(keys, ".")
	return resourceKey, changes[resourceKey][node.SkipPrefix(3).String()]
}

// hasOtherTargets reports whether the config defines a target other than target, which would
// read what the resource every target shares sets.
func hasOtherTargets(unselected dyn.Value, target string) bool {
	targets, ok := unselected.Get("targets").AsMap()
	return ok && slices.ContainsFunc(targets.Keys(), func(key dyn.Value) bool { return key.MustString() != target })
}

// closestLocation returns the file of the deepest ancestor of path the config defines, so a
// new override lands next to the target's existing one. It returns "" when the config does
// not define the target.
func closestLocation(config dyn.Value, path dyn.Path) string {
	for n := len(path) - 1; n >= 2; n-- {
		if v, err := dyn.GetByPath(config, path[:n]); err == nil {
			return v.Location().File
		}
	}
	return ""
}

// writesTarget reports whether file itself writes targets.<target>, not a legacy
// environments.<target> that loading renames. A JSON include does not count: the edit is
// saved as YAML, which it would not stay.
func writesTarget(docs sourceDocs, file, target string) bool {
	if strings.EqualFold(filepath.Ext(file), ".json") {
		return false
	}
	doc := docs.doc(file)
	if doc == nil {
		return false
	}
	key, _ := keyWrittenAt(doc.Content[0], structpath.NewPatternStringKey(structpath.NewPatternStringKey(nil, "targets"), target).String())
	return key
}
