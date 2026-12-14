package variable

import "github.com/databricks/cli/libs/dyn"

// OriginKind names the input that set a variable's value.
type OriginKind string

const (
	OriginFlag        OriginKind = "flag"
	OriginEnvironment OriginKind = "environment"
	// The JSON loader can only place a primitive value at its end, so the column of
	// an overrides_file origin is the end of the value, as in __locations.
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
// default a target override replaced. It is the only replaced input the resolver
// witnesses, so it is a single origin and not a history of everything that lost.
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

// OriginAt returns an origin of the given kind at the location of v. Values without
// a file location get no file coordinates.
func OriginAt(kind OriginKind, v dyn.Value) Origin {
	o := Origin{Kind: kind}
	if locs := v.Locations(); len(locs) > 0 && locs[0].File != "" {
		o.File = locs[0].File
		o.Line = locs[0].Line
		o.Column = locs[0].Column
	}
	return o
}
