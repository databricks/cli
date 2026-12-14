package variable

import (
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// OriginKind names the input that set a variable's value.
type OriginKind string

const (
	OriginFlag        OriginKind = "flag"
	OriginEnvironment OriginKind = "environment"
	// The JSON loader places a string or number just after its last character and an
	// object or array at its opening bracket, so an overrides_file column is where
	// __locations puts the value too.
	OriginOverridesFile  OriginKind = "overrides_file"
	OriginTargetOverride OriginKind = "target_override"
	OriginBundleDefault  OriginKind = "bundle_default"
	OriginLookup         OriginKind = "lookup"
)

// Origin is where a variable value came from. It never holds the value itself,
// so it is safe to show for sensitive variables.
type Origin struct {
	Kind   OriginKind `json:"kind"`
	File   string     `json:"file,omitempty"`
	Line   int        `json:"line,omitempty"`
	Column int        `json:"column,omitempty"`
}

// Provenance is the winning origin of a variable. ReplacedDefault is the bundle
// default that the winning target override (its default or its lookup) replaced; it is
// absent when another input wins, since that input did not replace the bundle default.
// Only a replaced bundle default is reported: a bundle lookup that a target default
// replaces is not, and neither is any other input that lost.
type Provenance struct {
	Winner          Origin          `json:"winner"`
	ReplacedDefault *OriginLocation `json:"replaced_default,omitempty"`
}

// OriginLocation is a position in a configuration file.
type OriginLocation struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

// OriginAt returns an origin of the given kind at the location of v. When several files
// define a scalar, that is the definition whose value wins. A map or sequence merges the
// definitions of all files, so it gets the last definition that sets one of its scalars,
// which may hold only part of the value. Values without a file location get no file
// coordinates.
func OriginAt(kind OriginKind, v dyn.Value) Origin {
	o := Origin{Kind: kind}
	locs := v.Locations()
	if len(locs) == 0 {
		return o
	}
	// Merging lists the location of the winning scalar first. A map or sequence lists
	// every definition, also an empty or null one that added nothing to it.
	loc := locs[0]
	if v.Kind() == dyn.KindMap || v.Kind() == dyn.KindSequence {
		loc = lastContributingLocation(v, locs)
	}
	if loc.File != "" {
		o.File = loc.File
		o.Line = loc.Line
		o.Column = loc.Column
	}
	return o
}

// lastContributingLocation returns the last of locs in a file that set a scalar of v, or
// the last of locs when no such file is known.
func lastContributingLocation(v dyn.Value, locs []diag.Location) diag.Location {
	files := map[string]bool{}
	addScalarFiles(v, files)
	for _, loc := range slices.Backward(locs) {
		if files[loc.File] {
			return loc
		}
	}
	return locs[len(locs)-1]
}

// addScalarFiles adds to files the file whose definition set each scalar in v.
func addScalarFiles(v dyn.Value, files map[string]bool) {
	switch v.Kind() {
	case dyn.KindMap:
		for _, pair := range v.MustMap().Pairs() {
			addScalarFiles(pair.Value, files)
		}
	case dyn.KindSequence:
		for _, item := range v.MustSequence() {
			addScalarFiles(item, files)
		}
	default:
		if locs := v.Locations(); len(locs) > 0 {
			files[locs[0].File] = true
		}
	}
}
