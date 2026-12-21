package config

import (
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/structs/structpath"
)

// SetSpecEngineResult replaces the configuration by a tree of the spec engine (bundle/spec/engine).
//
// Temporary: the code that runs after load and initialize still reads the dynamic value
// ([Root.Value]) and its locations. This builds that value once from the engine's own JSON encoding
// of its typed tree (which keeps a zero a file wrote, a null, and the text of a reference that is
// pending in a field that is not a string) and asks locate for the places each value was written;
// a value without a place keeps the one the value at its path had before the call.
// The typed configuration is then derived from the dynamic value, as after every mutator. It goes
// away with the last reader of the dynamic value.
//
// It lives here because the engine imports this package and must not import libs/dyn.
func (r *Root) SetSpecEngineResult(encoded []byte, locate func(*structpath.PathNode) []diag.Location) error {
	v, err := jsonloader.LoadJSON(encoded, "")
	if err != nil {
		return err
	}
	previous := r.value
	v, err = dyn.Walk(v, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		// The loader gives positions in the JSON text, which is not a file of the bundle.
		locations := locate(dyn.ToStructPath(p))
		if locations == nil && len(p) > 0 {
			// The engine has no place for a value a rule wrote, also when the rule rewrote a value
			// of a file (a resolved reference, a translated path). The mutators keep the place of
			// such a value: the conversion from the typed tree takes it from the value that was at
			// the same path. So does this, from the tree of the stage before.
			if was, err := dyn.GetByPath(previous, p); err == nil {
				locations = was.Locations()
			}
		}
		return v.WithLocations(locations), nil
	})
	if err != nil {
		return err
	}
	// As the loader does for a file: JSON has one kind of number, and the conversion to the typed
	// configuration wants a float in a float field. The engine reported what the files got wrong.
	v, _ = convert.Normalize(r, v)
	return r.updateWithDynamicValue(v)
}
