package direct

import (
	"encoding/json"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structpath"
)

// ResolveConfigAgainstState resolves ${resources.*} references within the resource at
// target so its runner ("bundle run") sees concrete values rather than references. For a
// reference resources.<group>.<name>.<field>, the value is taken from that resource's
// persisted state (the source of truth after deploy) when available, falling back to
// the config for anything not in state. Non-resource references are left untouched, and
// references that resolve to neither are left as-is rather than failing the command.
//
// Only the target resource is resolved: its runner is the sole consumer of resolved
// config, so resolving other resources is unnecessary work. It is also unsafe — an
// unrelated resource may reference a resource that was never deployed, whose ${...}.id
// falls back to an empty config string and then fails int type-checking.
//
// The state DB holds fields like the immutable snapshot's full_path that never reach the
// config, so it must be open.
func (b *DeploymentBundle) ResolveConfigAgainstState(cfg *config.Root, target *structpath.PathNode) error {
	return cfg.ResolveResourceReferencesAt(target, b.lookupStateField)
}

// lookupStateField returns the JSON of the value at resources.<group>.<name>.<field...>
// from the resource's persisted state, if that resource is in state and holds the field.
func (b *DeploymentBundle) lookupStateField(reference *structpath.PathNode) (json.RawMessage, bool) {
	path := reference.AsSlice()
	if len(path) < 4 {
		return nil, false
	}
	var keys [3]string
	for i := range keys {
		key, ok := path[i].StringKey()
		if !ok {
			return nil, false
		}
		keys[i] = key
	}
	if keys[0] != "resources" {
		return nil, false
	}
	resourceKey := "resources." + keys[1] + "." + keys[2]
	entry, ok := b.StateDB.GetResourceEntry(resourceKey)
	if !ok || len(entry.State) == 0 {
		return nil, false
	}
	return jsonField(entry.State, path[3:])
}

// jsonField returns the JSON of the value at path inside doc.
func jsonField(doc json.RawMessage, path []*structpath.PathNode) (json.RawMessage, bool) {
	for _, node := range path {
		if key, ok := node.StringKey(); ok {
			var object map[string]json.RawMessage
			if err := json.Unmarshal(doc, &object); err != nil {
				return nil, false
			}
			if doc, ok = object[key]; !ok {
				return nil, false
			}
			continue
		}
		index, ok := node.Index()
		if !ok {
			return nil, false
		}
		var list []json.RawMessage
		if err := json.Unmarshal(doc, &list); err != nil || index >= len(list) {
			return nil, false
		}
		doc = list[index]
	}
	return doc, true
}
