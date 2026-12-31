package migrate

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/safeerr"
	"github.com/databricks/cli/libs/structs/structpath"
)

// evaluateTemplate evaluates a template string like "${resources.pipelines.bar.cluster[0].label}"
// by looking up each ${...} reference from TF state. hasNull reports that a referenced value is
// null in the TF state (it is formatted as "<nil>"). For a pure reference ("${...}" and nothing
// else), pureValue is the looked-up value itself. A missing field (missingFieldError) is returned
// only after every reference was checked, so an invalid reference later in the template is
// reported instead.
func evaluateTemplate(state TFStateAttrs, template string) (result string, pureValue any, hasNull bool, err error) {
	ref, ok := dynvar.NewRef(dyn.V(template))
	if !ok {
		return template, nil, false, nil
	}

	var missingErr error
	// Built span by span: each value goes where its reference matched, and only the template's own
	// text around them is unescaped, as a deploy does. A value copied from terraform's state is kept
	// as recorded, and an escaped copy of a reference stays literal text.
	var out strings.Builder
	prev := 0
	for i, pathString := range ref.References() {
		path, err := structpath.ParsePath(pathString)
		if err != nil {
			return "", nil, false, safeerr.Errorf("cannot parse reference path %q: %w", pathString, err)
		}
		// Expect resources.<group>.<name>.<field...>
		if path.Len() < 4 {
			return "", nil, false, safeerr.Errorf("unexpected reference format (too short): %q", pathString)
		}
		// Check first component is "resources"
		firstNode := path.Prefix(1)
		if firstNode.String() != "resources" {
			return "", nil, false, safeerr.Errorf("unexpected reference format (expected resources.*): %q", pathString)
		}

		group := path.SkipPrefix(1).Prefix(1).String()
		name := path.SkipPrefix(2).Prefix(1).String()
		fieldPath := path.SkipPrefix(3)

		value, err := LookupTFField(state, group, name, fieldPath)
		if err != nil {
			err = safeerr.Errorf("cannot look up %q: %w", pathString, err)
			if _, ok := errors.AsType[*missingFieldError](err); ok {
				if missingErr == nil {
					missingErr = err
				}
				continue
			}
			return "", nil, false, err
		}
		if value == nil {
			hasNull = true
		}
		if ref.IsPure() {
			pureValue = value
		}

		span := ref.Spans[i]
		out.WriteString(dynvar.Unescape(template[prev:span[0]]))
		fmt.Fprintf(&out, "%v", value)
		prev = span[1]
	}
	if missingErr != nil {
		return "", nil, false, missingErr
	}
	out.WriteString(dynvar.Unescape(template[prev:]))
	return out.String(), pureValue, hasNull, nil
}

// ErrFieldNotDeployed is returned by ResolveFieldRef when the deployed value of the source field is
// not known and the reference is newer than the last deploy: a referenced field has a null value in
// the terraform state and the source field cannot be read, or the source field is in a list element
// that is not in the terraform state (e.g. a task added since the last deploy) and a referenced field
// is missing from the state. Only a missing list element proves the source field is not deployed: a
// missing key can also be a field stored under another name.
var ErrFieldNotDeployed = errors.New("field is not in the terraform state")

// ResolveFieldRef resolves a single reference for a field in resource (srcGroup, srcName).
// fieldPath is the path of the field within the source resource (in DABs naming, from sv.Refs key).
// refTemplate is the template string for that field, e.g. "${resources.pipelines.bar.cluster[0].label}".
//
// Two methods are tried:
//   - Method A: read the field from the source resource's own TF state.
//   - Method B: evaluate the template by reading each referenced field from TF state.
//
// Returns the reconciled value, or an error if both methods fail or the field is not deployed yet
// (ErrFieldNotDeployed). The bool return reports whether a warning was logged (methods disagreed);
// warnPrefix is prepended to that warning so background callers (the post-deploy dry-run) can
// attribute it.
func ResolveFieldRef(ctx context.Context, state TFStateAttrs, srcGroup, srcName string, fieldPath *structpath.PathNode, refTemplate, warnPrefix string) (any, bool, error) {
	// Method A: read field from source resource's TF state.
	valueA, errA := LookupTFField(state, srcGroup, srcName, fieldPath)

	// Method B: evaluate the template by looking up each reference.
	valueB, pureB, hasNullB, errB := evaluateTemplate(state, refTemplate)

	// The source field is in a list element that is not deployed (e.g. a task added since the
	// last deploy), and a referenced field is missing from the state too. Other method B
	// failures, such as a terraform-style reference, still fail the migration.
	if missingA, ok := errors.AsType[*missingFieldError](errA); ok && missingA.listElement {
		if _, missingB := errors.AsType[*missingFieldError](errB); missingB {
			return nil, false, safeerr.Errorf("%s.%s field %s: %w", config.ResourceGroupName(srcGroup), srcName, fieldPath, ErrFieldNotDeployed)
		}
	}

	// A pure reference to a whole map or list, or a null one where the deployed value is a map or
	// list: method B's formatted string cannot be set on the field. Use the deployed value (nil when
	// the field was not deployed, so the first plan sets it), or the referenced value when the field
	// cannot be read from the source resource.
	if errB == nil && dynvar.IsPureVariableReference(refTemplate) && (isMapOrList(pureB) || (errA == nil && isMapOrList(valueA))) {
		if errA == nil {
			if !reflect.DeepEqual(valueA, pureB) {
				log.Warnf(ctx, warnPrefix+"resource %s.%s field %s: deployed value %v differs from the referenced value %v; using the deployed value",
					srcGroup, srcName, fieldPath, valueA, pureB)
				return valueA, true, nil
			}
			return valueA, false, nil
		}
		return pureB, false, nil
	}

	// A referenced field is null in the terraform state (e.g. in a block added since the last
	// deploy), so terraform did not deploy this reference, and method B's value has "<nil>" in it.
	// Use the deployed value, or record the field as unset when it cannot be read (terraform has no
	// such field, or the source field is new); the first plan then sets it.
	if errB == nil && hasNullB {
		if errA == nil {
			return valueA, false, nil
		}
		return nil, false, safeerr.Errorf("%s.%s field %s: %w", config.ResourceGroupName(srcGroup), srcName, fieldPath, ErrFieldNotDeployed)
	}

	switch {
	case errA == nil && errB == nil:
		aStr := fmt.Sprintf("%v", valueA)
		if aStr == valueB {
			return valueA, false, nil
		}
		// Both succeeded but disagree: prefer longer string and warn.
		if len(valueB) > len(aStr) {
			log.Warnf(ctx, warnPrefix+"resource %s.%s field %s: method A value %q and method B value %q disagree; using longer (method B)",
				srcGroup, srcName, fieldPath, aStr, valueB)
			return valueB, true, nil
		}
		log.Warnf(ctx, warnPrefix+"resource %s.%s field %s: method A value %q and method B value %q disagree; using longer (method A)",
			srcGroup, srcName, fieldPath, aStr, valueB)
		return valueA, true, nil
	case errA == nil:
		return valueA, false, nil
	case errB == nil:
		return valueB, false, nil
	default:
		return nil, false, safeerr.Errorf("%s.%s field %s: method A: %w; method B: %w",
			config.ResourceGroupName(srcGroup), srcName, fieldPath, errA, errB)
	}
}

func isMapOrList(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}
