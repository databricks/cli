// Package dynvar finds and resolves ${...} references in a [dyn.Value].
//
// Deprecated: do not import libs/dyn or its subpackages in new code. Keep data in
// typed Go structs and use libs/structs (structpath, structaccess, structwalk,
// structdiff) for paths and generic access. See .agents/rules/libs-dyn.md.
package dynvar
