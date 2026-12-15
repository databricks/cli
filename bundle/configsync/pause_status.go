package configsync

import (
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
)

// RouteVariablePauseStatus writes a job's pause_status that the config sets to a ${var.X}
// reference into the selected target's override of the job instead. Pausing or resuming a job
// on a development target is part of the dev loop, and written to the job itself it would
// replace the reference every target resolves with a literal.
//
// unselected is the config before target selection (see LoadPreResolvedConfig). A
// pause_status the target already overrides is left as routed, since it is written there, and
// so is one whose override would be added to a mapping shared through a YAML anchor.
func RouteVariablePauseStatus(target string, fieldChanges []FieldChange, preResolved, unselected dyn.Value) {
	if target == "" {
		return
	}
	docs := sourceDocs{}
	for i := range fieldChanges {
		fc := &fieldChanges[i]
		if fc.Change.Operation != OperationReplace && fc.Change.Operation != OperationAdd {
			continue
		}
		node, path, ok := jobPauseStatusPath(fc.originalPath)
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

// jobPauseStatusPath parses path when it is the pause_status of a job's schedule, trigger
// or continuous.
func jobPauseStatusPath(path string) (*structpath.PathNode, dyn.Path, bool) {
	node, err := structpath.ParsePath(path)
	if err != nil {
		return nil, nil, false
	}
	p, ok := dyn.FromStructPath(node)
	if !ok || len(p) != 5 || p[0].Key() != "resources" || p[1].Key() != "jobs" || p[4].Key() != "pause_status" {
		return nil, nil, false
	}
	switch p[3].Key() {
	case "schedule", "trigger", "continuous":
		return node, p, true
	}
	return nil, nil, false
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
