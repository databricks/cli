package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy/terraform"
	"github.com/databricks/cli/bundle/terraform_dabs_map"
	"github.com/databricks/cli/libs/safeerr"
	"github.com/databricks/cli/libs/structs/structpath"
)

// TFStateAttrs maps (tfResourceType → resourceName → raw JSON attributes).
type TFStateAttrs map[string]map[string]json.RawMessage

// TFState holds everything parsed from a single terraform state file read.
type TFState struct {
	// Serial and Lineage are the top-level state metadata used to seed the direct state.
	Serial  int
	Lineage string

	// Attrs maps (tfResourceType → resourceName → raw JSON attributes).
	Attrs TFStateAttrs
	// IDs maps bundle resource key → resource ID.
	IDs map[string]string
}

// rawTFState is the on-disk terraform state format; it captures everything we need in one parse.
type rawTFState struct {
	Serial    int    `json:"serial"`
	Lineage   string `json:"lineage"`
	Resources []struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		Mode      string `json:"mode"`
		Instances []struct {
			Attributes json.RawMessage `json:"attributes"`
		} `json:"instances"`
	} `json:"resources"`
}

// ParseTFStateFull reads the terraform state file once and returns all parsed data.
// Returns nil without error when the file does not exist (first deploy with no resources).
func ParseTFStateFull(ctx context.Context, path string) (*TFState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	// Parse once: lineage/serial live at the top level alongside the resources array,
	// so a single unmarshal captures everything needed for both attrs and IDs.
	var parsed rawTFState
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}

	attrs := parseTFStateAttrsFromRaw(&parsed)

	exportedIDs, err := terraform.ParseResourcesStateFromBytes(ctx, raw)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]string, len(exportedIDs))
	for k, v := range exportedIDs {
		ids[k] = v.ID
	}
	return &TFState{Attrs: attrs, IDs: ids, Lineage: parsed.Lineage, Serial: parsed.Serial}, nil
}

func parseTFStateAttrsFromRaw(s *rawTFState) TFStateAttrs {
	result := make(TFStateAttrs)
	for _, r := range s.Resources {
		if r.Mode != terraform.ManagedResourceMode || len(r.Instances) == 0 {
			continue
		}
		if result[r.Type] == nil {
			result[r.Type] = make(map[string]json.RawMessage)
		}
		result[r.Type][r.Name] = r.Instances[0].Attributes
	}
	return result
}

// LookupTFField looks up a field from TF state attributes for a bundle resource.
// group is the DABs group (e.g. "pipelines"), name is the resource name.
// fieldPath is the path to the field (may be in DABs or TF naming; both handled by DABsPathToTerraform).
func LookupTFField(state TFStateAttrs, group, name string, fieldPath *structpath.PathNode) (any, error) {
	tfType, ok := terraform.GroupToTerraformName[group]
	if !ok {
		return nil, safeerr.Errorf("unknown resource group %q", config.ResourceGroupName(group))
	}

	// Translate field path to TF naming.
	// DABsPathToTerraform handles both DABs names (renames) and TF names (pass-through for unknowns).
	// Returns error for known DABs-only fields that have no TF equivalent.
	tfFieldPath, err := terraform_dabs_map.DABsPathToTerraform(group, fieldPath)
	if err != nil {
		return nil, err
	}

	attrsJSON, ok := state[tfType][name]
	if !ok {
		return nil, &missingFieldError{err: safeerr.Errorf("%s.%s not found in TF state", safeerr.Safe(tfType), name)}
	}

	// Unmarshal into map[string]any to handle TF list-blocks: in TF state, single-block
	// fields are stored as single-element arrays [{"field": "value"}], not as plain objects.
	// Navigating via map avoids the json.Unmarshal type mismatch between []T in JSON and
	// struct-typed schema fields.
	// UseNumber preserves large integers exactly; plain Unmarshal into interface{} uses
	// float64 which loses precision for integers beyond 2^53.
	var attrs map[string]any
	dec := json.NewDecoder(bytes.NewReader(attrsJSON))
	dec.UseNumber()
	if err := dec.Decode(&attrs); err != nil {
		return nil, safeerr.Errorf("cannot parse TF state for %s.%s: %w", safeerr.Safe(tfType), name, err)
	}

	return navigateTFState(attrs, tfFieldPath)
}

// missingFieldError reports a path step that is not in the terraform state. listElement marks a
// missing list element, for example a task added to the config since the last deploy; a missing key
// can also come from a field stored under another name, so it does not prove the field is undeployed.
type missingFieldError struct {
	err         error
	listElement bool
}

func (e *missingFieldError) Error() string { return e.err.Error() }

// SafeString implements safeerr.SafeStringer, so a safeerr error wrapping this one keeps its
// safe message.
func (e *missingFieldError) SafeString() string { return safeerr.SafeError(e.err) }

// navigateTFState walks the TF state map using the given path.
// TF stores single-block fields as single-element arrays ([{…}]).  When a string-key
// step encounters a []any, it auto-descends into element [0] so callers can use plain
// paths like "continuous.pause_status" even though TF stores them as [{"pause_status":…}].
func navigateTFState(data map[string]any, path *structpath.PathNode) (any, error) {
	var current any = data
	for _, node := range path.AsSlice() {
		if current == nil {
			return nil, nil
		}

		if key, ok := node.StringKey(); ok {
			// Auto-unwrap TF list-blocks: if the current value is a single-element
			// array and the next step wants a map key, descend into element 0.
			if arr, isArr := current.([]any); isArr {
				if len(arr) == 0 {
					return nil, nil
				}
				current = arr[0]
			}
			m, ok := current.(map[string]any)
			if !ok {
				return nil, safeerr.Errorf("expected map at %q, got %T", key, current)
			}
			val, ok := m[key]
			if !ok {
				return nil, &missingFieldError{err: safeerr.Errorf("%q: key not found", key)}
			}
			current = val
		} else if idx, ok := node.Index(); ok {
			switch v := current.(type) {
			case []any:
				if idx < 0 || idx >= len(v) {
					return nil, &missingFieldError{err: safeerr.Errorf("index %d out of range (len %d)", safeerr.Safe(idx), safeerr.Safe(len(v))), listElement: true}
				}
				current = v[idx]
			default:
				// TF [0] on a non-slice (already unwrapped) is a no-op.
				if idx == 0 {
					continue
				}
				return nil, safeerr.Errorf("index %d: not a slice (%T)", safeerr.Safe(idx), current)
			}
		}
	}
	return current, nil
}
