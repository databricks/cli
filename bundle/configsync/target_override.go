package configsync

import (
	"slices"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
)

// targetOverrideFields lists the fields whose value is meant to differ per target, such as a
// job's pause_status: pausing or resuming a job on a development target is part of the dev
// loop. When the config sets one on the resource to a ${var.X} reference, a remote change is
// written to the selected target's override of the resource, so the reference every target
// resolves is kept. Patterns name map keys only, not list elements.
var targetOverrideFields = []string{
	"resources.jobs.*.schedule.pause_status",
	"resources.jobs.*.trigger.pause_status",
	"resources.jobs.*.continuous.pause_status",
}

// RouteVariablesToTargetOverride writes a change of a field in targetOverrideFields that the
// config sets to a ${var.X} reference into the selected target's override of the resource.
//
// unselected is the config before target selection (see LoadPreResolvedConfig). A field the
// target already overrides is left as routed, since it is written there, and so is one whose
// override would be added to a mapping shared through a YAML anchor.
func RouteVariablesToTargetOverride(target string, fieldChanges []FieldChange, preResolved, unselected dyn.Value) {
	if target == "" {
		return
	}
	docs := sourceDocs{}
	for i := range fieldChanges {
		fc := &fieldChanges[i]
		if fc.Change.Operation != OperationReplace && fc.Change.Operation != OperationAdd {
			continue
		}
		node, path, ok := targetOverridePath(fc.originalPath)
		if !ok {
			continue
		}
		if value, _ := dyn.GetByPath(preResolved, path); !isPureVarRef(value) {
			continue
		}
		override := append(dyn.NewPath(dyn.Key("targets"), dyn.Key(target)), path...)
		if _, err := dyn.GetByPath(unselected, override); err == nil {
			continue
		}
		file := closestLocation(unselected, override)
		writePath := targetPrefixedPath(target, (*structpath.PatternNode)(node))
		if file == "" || !writesTarget(docs, file, target) || docs.addSkipReason(file, writePath, "") != "" {
			continue
		}
		change := *fc.Change
		change.Operation = OperationAdd
		fc.FilePath = file
		fc.Change = &change
		fc.WritePath = writePath
		fc.AltWritePath = ""
	}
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
// environments.<target> that loading renames.
func writesTarget(docs sourceDocs, file, target string) bool {
	doc := docs.doc(file)
	if doc == nil {
		return false
	}
	key, _ := keyWrittenAt(doc.Content[0], structpath.NewPatternStringKey(structpath.NewPatternStringKey(nil, "targets"), target).String())
	return key
}
