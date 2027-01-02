package variable

import (
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structvar"
)

// OriginKind names the input that set a variable's value.
type OriginKind string

const (
	OriginFlag        OriginKind = "flag"
	OriginEnvironment OriginKind = "environment"
	// The JSON loader places a scalar (string, number, boolean or null) just after its
	// last character and an object or array at its opening bracket, so an overrides_file
	// column is where __locations puts the value too.
	OriginOverridesFile  OriginKind = "overrides_file"
	OriginTargetOverride OriginKind = "target_override"
	OriginBundleDefault  OriginKind = "bundle_default"
	OriginLookup         OriginKind = "lookup"
)

// Origin is where a variable value came from. It never holds the value itself,
// so it is safe to show for sensitive variables.
type Origin struct {
	Kind   OriginKind
	File   string
	Line   int
	Column int
}

// Provenance is the winning origin of a variable. ReplacedDefault is the bundle
// default that the winning target override (its default or its lookup) replaced; it is
// absent when another input wins, since that input did not replace the bundle default.
// Only a replaced bundle default is reported: a bundle lookup that a target default
// replaces is not, and neither is any other input that lost.
type Provenance struct {
	Winner          Origin
	ReplacedDefault *OriginLocation
}

// OriginLocation is a position in a configuration file.
type OriginLocation struct {
	File   string
	Line   int
	Column int
}

// OriginAt returns an origin of the given kind at the location of v. When several files
// define a scalar, that is the definition whose value wins. A map or sequence merges the
// definitions of all files, so it gets the last definition that sets one of its leaves (a
// scalar, or an empty map or sequence), which may hold only part of the value. Values
// without a file location get no file coordinates.
func OriginAt(kind OriginKind, v structvar.View) Origin {
	o := Origin{Kind: kind}
	locs := v.Locations()
	if len(locs) == 0 {
		return o
	}
	// Merging lists the location of the winning scalar first. A map or sequence lists
	// every definition, also an empty or null one that added nothing to it.
	loc := locs[0]
	if v.Kind() == structvar.KindMap || v.Kind() == structvar.KindSequence {
		loc = lastContributingLocation(v, locs)
	}
	if loc.File != "" {
		o.File = loc.File
		o.Line = loc.Line
		o.Column = loc.Column
	}
	return o
}

// lastContributingLocation returns the last of locs in a file that set a leaf of v, or
// the last of locs when no such file is known.
func lastContributingLocation(v structvar.View, locs []diag.Location) diag.Location {
	files := map[string]bool{}
	addLeafFiles(v, files)
	for _, loc := range slices.Backward(locs) {
		if files[loc.File] {
			return loc
		}
	}
	return locs[len(locs)-1]
}

// addLeafFiles adds to files the file whose definition set each leaf of v. An empty map or
// sequence is a leaf too: merging keeps its first definition's location first, and a later
// empty or null definition adds nothing to it.
func addLeafFiles(v structvar.View, files map[string]bool) {
	leaf := true
	switch v.Kind() {
	case structvar.KindMap:
		for _, item := range v.MapItems() {
			leaf = false
			addLeafFiles(item, files)
		}
	case structvar.KindSequence:
		for _, item := range v.Sequence() {
			leaf = false
			addLeafFiles(item, files)
		}
	default:
		// A scalar is a leaf.
	}
	if leaf {
		if locs := v.Locations(); len(locs) > 0 {
			files[locs[0].File] = true
		}
	}
}
