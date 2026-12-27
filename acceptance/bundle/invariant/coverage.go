package invariant

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structwalk"
)

// Field operations a plan applies, by the kind of field they apply to.
const (
	OpCreate   = "create"    // the field is set when its resource is created
	OpAdd      = "add"       // an unset field is set
	OpRemove   = "remove"    // a set field is unset
	OpChange   = "change"    // a set value changes
	OpSetEmpty = "set_empty" // a set value changes to its zero value: "", 0, false, [] or {}
	// OpToRef is a change to a value set from a ${...} reference. A reference that becomes a
	// literal isn't an op here: the saved state keeps only resolved values, so the plan can't tell.
	OpToRef      = "to_ref"
	OpListAdd    = "list_add"    // an element is added to a list
	OpListRemove = "list_remove" // an element is removed from a list
	OpReorder    = "list_reorder"
	OpMapAdd     = "map_add"    // a key is added to a map
	OpMapRemove  = "map_remove" // a key is removed from a map
)

var opsByKind = map[string][]string{
	"scalar": {OpCreate, OpAdd, OpRemove, OpChange, OpSetEmpty, OpToRef},
	"list":   {OpCreate, OpAdd, OpRemove, OpSetEmpty, OpListAdd, OpListRemove, OpReorder},
	"map":    {OpCreate, OpAdd, OpRemove, OpSetEmpty, OpMapAdd, OpMapRemove},
	"object": {OpCreate, OpAdd, OpRemove, OpChange, OpSetEmpty},
}

// Coverage collects the field operations of the plans the suites run, by resource type, field
// pattern (tasks[*].task_key, tags.*) and op, with the configs and suites that applied them.
type Coverage struct {
	mu   sync.Mutex
	hits map[coverageKey]map[string]bool
}

type coverageKey struct{ resourceType, field, op string }

func NewCoverage() *Coverage {
	return &Coverage{hits: map[coverageKey]map[string]bool{}}
}

// AddPlan records the ops of raw, a `bundle plan -o json` output, as applied by source
// (<suite>:<config>). A change with action recreate has " (recreate)" appended to its source.
func (c *Coverage) AddPlan(source, raw string) error {
	var p deployplan.Plan
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return fmt.Errorf("invalid plan JSON: %w", err)
	}
	for key, entry := range p.Plan {
		resourceType := planResourceType(key)
		fields := resourceFieldsFor(resourceType)
		if fields == nil {
			continue
		}
		if entry.Action == deployplan.Create && entry.NewState != nil {
			var value any
			if err := json.Unmarshal(entry.NewState.Value, &value); err != nil {
				return fmt.Errorf("%s: invalid new_state: %w", key, err)
			}
			walkJSON(nil, value, func(path string) {
				if field := fields.pattern(path); field != "" {
					c.add(resourceType, field, OpCreate, source)
				}
				// The root list of a state that is an embedded slice is set under this key.
				if path == embeddedSliceJSONName && fields.kinds[""] == "list" {
					c.add(resourceType, "", OpCreate, source)
				}
			})
			continue
		}
		reordered := map[string]bool{}
		for list, paths := range reorders(entry.Changes) {
			field := fields.pattern(list)
			if field == "" {
				continue
			}
			c.add(resourceType, field, OpReorder, changeSource(source, entry.Changes[paths[0]]))
			for _, path := range paths {
				reordered[path] = true
			}
		}
		for path, change := range entry.Changes {
			// A state-only change sends nothing, so it covers no operation either.
			if reordered[path] || change.Action == deployplan.Undefined || !change.CallsBackend() {
				continue
			}
			fromRef := false
			if entry.NewState != nil {
				_, fromRef = entry.NewState.Refs[path]
			}
			for _, fo := range classifyChange(fields, path, change.Old, change.New, fromRef) {
				c.add(resourceType, fo.field, fo.op, changeSource(source, change))
			}
		}
	}
	return nil
}

func changeSource(source string, change *deployplan.ChangeDesc) string {
	if change.Action == deployplan.Recreate {
		return source + " (recreate)"
	}
	return source
}

// reorders returns the lists whose changes are a reorder, by list path, with the paths of the
// changes. A same-length unkeyed list reports each changed index, so a reorder is changes at
// several indexes of one list whose old values are its new values in another order.
func reorders(changes deployplan.Changes) map[string][]string {
	indexed := map[string][]string{}
	for path, change := range changes {
		// The same changes AddPlan skips: not sent (a skip or a state-only change), or only the
		// remote differs.
		if change.Action == deployplan.Undefined || !change.CallsBackend() || reflect.DeepEqual(change.Old, change.New) {
			continue
		}
		p, err := structpath.ParsePath(path)
		if err != nil {
			continue
		}
		if _, ok := p.Index(); ok {
			list := p.Parent().String()
			indexed[list] = append(indexed[list], path)
		}
	}
	for list, paths := range indexed {
		var oldVals, newVals []any
		for _, path := range paths {
			oldVals = append(oldVals, changes[path].Old)
			newVals = append(newVals, changes[path].New)
		}
		if added, removed := multisetDiff(oldVals, newVals); len(paths) < 2 || added || removed {
			delete(indexed, list)
		}
	}
	return indexed
}

func (c *Coverage) add(resourceType, field, op, source string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := coverageKey{resourceType, field, op}
	if c.hits[k] == nil {
		c.hits[k] = map[string]bool{}
	}
	c.hits[k][source] = true
}

// planResourceType returns the adapter name of a plan key: resources.jobs.foo is jobs,
// resources.jobs.foo.permissions is jobs.permissions.
func planResourceType(key string) string {
	parts := strings.Split(key, ".")
	if len(parts) < 3 || parts[0] != "resources" {
		return ""
	}
	return strings.Join(append([]string{parts[1]}, parts[3:]...), ".")
}

type fieldOp struct{ field, op string }

// classifyChange returns the ops of one plan change at path, from its old (saved state) and new
// (config) values, nil for an absent one. A change at a list element or a map key is an op on the
// list or map.
func classifyChange(fields *resourceFields, path string, oldV, newV any, fromRef bool) []fieldOp {
	field := fields.pattern(path)
	if field == "" {
		return nil
	}
	hasOld, hasNew := oldV != nil, newV != nil
	// Only the remote side changed: the config still matches the state.
	if hasOld && hasNew && !fromRef && reflect.DeepEqual(oldV, newV) {
		return nil
	}

	if parent, ok := strings.CutSuffix(field, "[*]"); ok && fields.kinds[parent] == "list" {
		switch {
		case !hasOld:
			return []fieldOp{{parent, OpListAdd}}
		case !hasNew:
			return []fieldOp{{parent, OpListRemove}}
		}
	}
	if parent, ok := strings.CutSuffix(field, ".*"); ok && fields.kinds[parent] == "map" {
		switch {
		case !hasOld:
			return []fieldOp{{parent, OpMapAdd}}
		case !hasNew:
			return []fieldOp{{parent, OpMapRemove}}
		}
	}

	// An unresolved reference shows as its ${...} text.
	fromRef = fromRef || isRef(newV)
	switch {
	case !hasOld && !hasNew && !fromRef:
		return nil
	case fromRef && hasOld:
		return []fieldOp{{field, OpToRef}}
	case !hasOld:
		if fromRef {
			return []fieldOp{{field, OpAdd}, {field, OpToRef}}
		}
		return []fieldOp{{field, OpAdd}}
	case !hasNew:
		return []fieldOp{{field, OpRemove}}
	}

	var ops []fieldOp
	if isZero(newV) {
		ops = append(ops, fieldOp{field, OpSetEmpty})
	}
	if oldList, ok := oldV.([]any); ok {
		if newList, ok := newV.([]any); ok {
			return append(ops, listOps(field, oldList, newList)...)
		}
	}
	if oldMap, ok := oldV.(map[string]any); ok && fields.kinds[field] == "map" {
		if newMap, ok := newV.(map[string]any); ok {
			for k := range newMap {
				if _, ok := oldMap[k]; !ok {
					ops = append(ops, fieldOp{field, OpMapAdd})
					break
				}
			}
			for k := range oldMap {
				if _, ok := newMap[k]; !ok {
					ops = append(ops, fieldOp{field, OpMapRemove})
					break
				}
			}
			return ops
		}
	}
	if len(ops) > 0 {
		return ops
	}
	return []fieldOp{{field, OpChange}}
}

// listOps compares two lists as multisets of their elements' JSON: the same elements in another
// order is a reorder.
func listOps(field string, oldList, newList []any) []fieldOp {
	added, removed := multisetDiff(oldList, newList)
	var ops []fieldOp
	if added {
		ops = append(ops, fieldOp{field, OpListAdd})
	}
	if removed {
		ops = append(ops, fieldOp{field, OpListRemove})
	}
	if !added && !removed {
		ops = append(ops, fieldOp{field, OpReorder})
	}
	return ops
}

// multisetDiff reports whether newList has elements oldList lacks (added), or lacks elements
// oldList has (removed), comparing elements by their JSON.
func multisetDiff(oldList, newList []any) (added, removed bool) {
	count := map[string]int{}
	for _, e := range oldList {
		count[jsonKey(e)]++
	}
	for _, e := range newList {
		count[jsonKey(e)]--
	}
	for _, n := range count {
		added = added || n < 0
		removed = removed || n > 0
	}
	return added, removed
}

func jsonKey(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func isRef(v any) bool {
	s, ok := v.(string)
	return ok && strings.Contains(s, "${")
}

func isZero(v any) bool {
	switch v := v.(type) {
	case string:
		return v == ""
	case float64:
		return v == 0
	case bool:
		return !v
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// walkJSON calls visit with the path of every value under v, v's own included unless path is nil.
func walkJSON(path *structpath.PathNode, v any, visit func(string)) {
	if path != nil {
		visit(path.String())
	}
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			walkJSON(structpath.NewStringKey(path, k), e, visit)
		}
	case []any:
		for i, e := range v {
			walkJSON(structpath.NewIndex(path, i), e, visit)
		}
	}
}

const embeddedSliceJSONName = "__embed__"

// resourceFields are the fields of one resource type's state, by pattern.
type resourceFields struct {
	kinds map[string]string
	// na is why an op doesn't apply to a field, by field and op ("*" for every op).
	na map[string]map[string]string
}

// allResourceFields are the fields of every adapter, by adapter name (jobs, jobs.permissions).
var allResourceFields = sync.OnceValue(func() map[string]*resourceFields {
	adapters, err := dresources.InitAll(nil)
	if err != nil {
		panic(fmt.Sprintf("failed to initialize adapters: %v", err))
	}
	all := map[string]*resourceFields{}
	for name, adapter := range adapters {
		all[name] = newResourceFields(adapter.StateType(), adapter.InputConfigType())
	}
	return all
})

// resourceFieldsFor returns the fields of the adapter named resourceType, nil for an unknown one.
func resourceFieldsFor(resourceType string) *resourceFields {
	return allResourceFields()[resourceType]
}

func newResourceFields(stateType, inputType reflect.Type) *resourceFields {
	// input holds the config's fields by pattern, with their struct fields: the read-only and
	// internal tags are on the config type, not on the state type.
	input := map[string]*reflect.StructField{}
	_ = structwalk.WalkType(inputType, func(path *structpath.PatternNode, typ reflect.Type, sf *reflect.StructField) bool {
		if path != nil {
			input[path.String()] = sf
		} else if fieldKind(typ) == "list" {
			input[""] = nil
		}
		return true
	})
	f := &resourceFields{kinds: map[string]string{}, na: map[string]map[string]string{}}
	_ = structwalk.WalkType(stateType, func(path *structpath.PatternNode, typ reflect.Type, sf *reflect.StructField) bool {
		if path == nil {
			// The root list of a state that is an embedded slice, such as permissions.
			if fieldKind(typ) == "list" {
				f.kinds[""] = "list"
				for _, op := range []string{OpAdd, OpRemove, OpSetEmpty} {
					f.setNA("", op, "the state is the list")
				}
			}
			return true
		}
		p := path.String()
		f.kinds[p] = fieldKind(typ)
		inputSF, inInput := input[p]
		switch {
		case !inInput:
			f.setNA(p, "*", "not in the bundle config")
		case inputSF != nil && readOnlyField(inputSF):
			f.setNA(p, "*", "read-only")
		case sf != nil && !structtag.JSONTag(sf.Tag.Get("json")).OmitEmpty() && typ.Kind() != reflect.Pointer:
			for _, op := range []string{OpAdd, OpRemove, OpSetEmpty} {
				f.setNA(p, op, "required")
			}
		}
		return true
	})
	// A list element or map value is added and removed as a list_add, list_remove, map_add or
	// map_remove of its parent.
	for p := range f.kinds {
		if strings.HasSuffix(p, "[*]") || strings.HasSuffix(p, ".*") {
			f.setNA(p, OpAdd, "added as its parent's list_add or map_add")
			f.setNA(p, OpRemove, "removed as its parent's list_remove or map_remove")
		}
	}
	return f
}

func readOnlyField(sf *reflect.StructField) bool {
	tag := structtag.BundleTag(sf.Tag.Get("bundle"))
	return tag.ReadOnly() || tag.Internal()
}

func (f *resourceFields) setNA(field, op, reason string) {
	if f.na[field] == nil {
		f.na[field] = map[string]string{}
	}
	f.na[field][op] = reason
}

func (f *resourceFields) notApplicable(field, op string) string {
	if r := f.na[field]["*"]; r != "" {
		return r
	}
	return f.na[field][op]
}

func fieldKind(typ reflect.Type) string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch typ.Kind() { //nolint:exhaustive // every other kind is a scalar
	case reflect.Struct:
		return "object"
	case reflect.Slice, reflect.Array:
		return "list"
	case reflect.Map:
		return "map"
	default:
		return "scalar"
	}
}

// pattern returns the field pattern of a plan path (tasks[task_key='a'].notebook_task is
// tasks[*].notebook_task, tags.team is tags.*), "" if the path is no field of the resource.
func (f *resourceFields) pattern(path string) string {
	p, err := structpath.ParsePath(path)
	if err != nil {
		return ""
	}
	out := ""
	for _, node := range p.AsSlice() {
		_, isIndex := node.Index()
		_, _, isKeyValue := node.KeyValue()
		name, isString := node.StringKey()
		switch {
		case isIndex || isKeyValue:
			out += "[*]"
		case isString && name == embeddedSliceJSONName:
			// Permissions and grants keep their list under this key; the type walk has it at the
			// parent's path.
			continue
		case isString:
			field := name
			if out != "" {
				field = out + "." + name
			}
			if f.kinds[out] == "map" {
				field = out + ".*"
			}
			out = field
		default:
			return ""
		}
		if _, ok := f.kinds[out]; !ok {
			return ""
		}
	}
	return out
}

// Write writes fields.tsv (every applicable op of every field: covered by which sources, missing,
// or n/a and why) and summary.txt (covered of applicable, by resource type and op) under dir.
// Only resource types some plan touched are listed.
func (c *Coverage) Write(dir string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	types := map[string]bool{}
	for k := range c.hits {
		types[k.resourceType] = true
	}
	var rows strings.Builder
	rows.WriteString("resource_type\tfield\tkind\top\tstatus\tdetail\n")
	var summary strings.Builder
	summary.WriteString("covered/applicable field ops by resource type; n/a and missing pairs are in fields.tsv\n\n")
	totalCovered, totalApplicable := 0, 0
	opCovered, opApplicable := map[string]int{}, map[string]int{}
	for _, resourceType := range slices.Sorted(maps.Keys(types)) {
		fields := resourceFieldsFor(resourceType)
		covered, applicable := 0, 0
		for _, field := range slices.Sorted(maps.Keys(fields.kinds)) {
			kind := fields.kinds[field]
			for _, op := range opsByKind[kind] {
				status, detail := "missing", ""
				if reason := fields.notApplicable(field, op); reason != "" {
					status, detail = "n/a", reason
				} else {
					applicable++
					opApplicable[op]++
					if sources := c.hits[coverageKey{resourceType, field, op}]; len(sources) > 0 {
						status, detail = "covered", strings.Join(slices.Sorted(maps.Keys(sources)), ",")
						covered++
						opCovered[op]++
					}
				}
				fmt.Fprintf(&rows, "%s\t%s\t%s\t%s\t%s\t%s\n", resourceType, field, kind, op, status, detail)
			}
		}
		totalCovered += covered
		totalApplicable += applicable
		fmt.Fprintf(&summary, "%-40s %5d/%-6d %s\n", resourceType, covered, applicable, percent(covered, applicable))
	}
	fmt.Fprintf(&summary, "\n%-40s %5d/%-6d %s\n\nby op:\n", "total", totalCovered, totalApplicable, percent(totalCovered, totalApplicable))
	for _, op := range slices.Sorted(maps.Keys(opApplicable)) {
		fmt.Fprintf(&summary, "%-40s %5d/%-6d %s\n", op, opCovered[op], opApplicable[op], percent(opCovered[op], opApplicable[op]))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "fields.tsv"), []byte(rows.String()), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "summary.txt"), []byte(summary.String()), 0o644)
}

func percent(n, d int) string {
	if d == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(d))
}
