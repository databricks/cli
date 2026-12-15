package dresources

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	bundlesql "github.com/databricks/cli/bundle/sql"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/sqlexec"
	"github.com/databricks/cli/libs/structs/structpath"
	dbsql "github.com/databricks/databricks-sdk-go/service/sql"
)

// Views and metric views have no REST API. Every read and change is SQL DDL
// run through the Statement Execution API on the resource's warehouse_id
// (see bundle/sql), which is not part of the ID. The ID is the unquoted full
// name, <catalog>.<schema>.<name>.

// Reasons for the changes that the OverrideChangeDesc of views and metric
// views skip.
const (
	reasonViewNameCase       = "uc_name_case_insensitive"
	reasonViewNormalizedSQL  = "normalized_sql"
	reasonViewNormalizedYAML = "normalized_yaml"
	reasonViewDefaultBinding = "default_schema_binding"
)

// requireWarehouseID validates that a concrete warehouse ID is available for
// view SQL statements.
func requireWarehouseID(warehouseID string) (string, error) {
	if warehouseID == "" {
		return "", errors.New("warehouse_id is required to manage views and metric views")
	}
	return warehouseID, nil
}

// readWarehouseID chooses the warehouse for a read, preferring the primary
// state (so switching away from a deleted warehouse works) and falling back to
// the persisted state when the primary warehouse_id is empty or still holds an
// unresolved ${...} reference during planning.
func readWarehouseID(primary, fallback string) (string, error) {
	if primary != "" && !dynvar.ContainsVariableReference(primary) {
		return primary, nil
	}
	return requireWarehouseID(fallback)
}

// splitViewID splits a full name into its catalog, schema, and name. The
// parts are not quoted, so none of them can be empty or contain a dot.
func splitViewID(id string) (catalog, schema, name string, err error) {
	parts := strings.Split(id, ".")
	if len(parts) != 3 || slices.Contains(parts, "") {
		return "", "", "", fmt.Errorf("invalid view ID %q: expected <catalog>.<schema>.<name>, each non-empty and without dots", id)
	}
	return parts[0], parts[1], parts[2], nil
}

// viewID returns the ID of a view and checks that it can be split again.
// References in the names are resolved by the time this is called.
func viewID(catalog, schema, name string) (string, error) {
	id := catalog + "." + schema + "." + name
	if _, _, _, err := splitViewID(id); err != nil {
		return "", err
	}
	return id, nil
}

// viewRenameTarget returns the catalog and schema that DoUpdateWithID updates
// and renames a view in, its current name, and its ID once renamed to name.
// The view stays in the catalog and schema of id, where it is, unless it
// follows a renamed parent, which the plan marks on the parent field: then
// the parent's rename moved it to the one in the state already. A view whose
// ID names another schema than the config, such as a bound one, is never
// renamed in the schema of the config.
func viewRenameTarget(id, stateCatalog, stateSchema, name string, entry *PlanEntry) (catalog, schema, oldName, newID string, err error) {
	catalog, schema, oldName, err = splitViewID(id)
	if err != nil {
		return "", "", "", "", err
	}
	if followsParentRename(entry, "catalog_name") {
		catalog = stateCatalog
	}
	if followsParentRename(entry, "schema_name") {
		schema = stateSchema
	}
	newID, err = viewID(catalog, schema, name)
	if err != nil {
		return "", "", "", "", err
	}
	return catalog, schema, oldName, newID, nil
}

// followsParentRename reports whether the plan moves field along with a
// renamed parent.
func followsParentRename(entry *PlanEntry, field string) bool {
	change, ok := entry.Changes[field]
	return ok && change != nil && change.Reason == deployplan.ReasonParentRenamed
}

// isViewIDField reports whether path is one of the fields the ID is made of.
func isViewIDField(path *structpath.PathNode) bool {
	field, ok := path.DotString()
	return ok && path.Len() == 1 && slices.Contains([]string{"catalog_name", "schema_name", "name"}, field)
}

// skipViewNameCase skips a change of an ID field that changes only the case of
// a name, which names the same view, because Unity Catalog identifiers are
// case-insensitive. It reports whether it skipped the change.
func skipViewNameCase(path *structpath.PathNode, change *ChangeDesc) bool {
	switch change.Action {
	case deployplan.Recreate, deployplan.Update:
	default:
		return false
	}
	if !isViewIDField(path) || change.Reason == deployplan.ReasonParentRenamed {
		return false
	}
	oldName, ok1 := change.Old.(string)
	newName, ok2 := change.New.(string)
	if !ok1 || !ok2 || !strings.EqualFold(oldName, newName) {
		return false
	}
	change.Action = deployplan.Skip
	change.ChangesID = false
	change.Reason = reasonViewNameCase
	return true
}

// isViewAlreadyExists is createRecovery.alreadyExists for views.
func isViewAlreadyExists(err error) bool {
	stmtErr, ok := errors.AsType[*sqlexec.StatementError](err)
	return ok && stmtErr.SQLState == bundlesql.SQLStateTableOrViewAlreadyExists
}

// viewCreateTime is createRecovery.createTime for views. bundlesql.Read takes
// the creation time from information_schema.tables, which reports it as an
// RFC 3339 timestamp.
func viewCreateTime(found *bundlesql.ViewDefinition) (time.Time, bool) {
	if found.CreatedTime == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, found.CreatedTime)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// recoverViewCreate handles a CREATE VIEW statement that failed with
// createErr without saying whether it landed, such as with a 504. The full
// name is chosen by the bundle and unique in the metastore. The view is read
// back with SQL only and used if the deploying user created it during this
// deploy; the statement is repeated while it is missing. bundlesql.Read fails
// for an object of another type under the name, which is not one this
// deployment created.
func recoverViewCreate(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name, tableType string, start time.Time, create func(ctx context.Context) error, createErr error) error {
	label := "view"
	if tableType == bundlesql.TableTypeMetricView {
		label = "metric view"
	}
	_, err := recoverCreate(ctx, createRecovery[bundlesql.ViewDefinition, struct{}]{
		name:  label + " " + catalog + "." + schema + "." + name,
		start: start,
		get: func(ctx context.Context) (*bundlesql.ViewDefinition, error) {
			return bundlesql.Read(ctx, api, warehouseID, catalog, schema, name, tableType)
		},
		createTime:    viewCreateTime,
		alreadyExists: isViewAlreadyExists,
		createdByCaller: func(ctx context.Context, found *bundlesql.ViewDefinition) (bool, error) {
			return createdByCurrentUser(ctx, found.CreatedBy)
		},
		use: func(context.Context, *bundlesql.ViewDefinition) (struct{}, error) {
			return struct{}{}, nil
		},
		create: func(ctx context.Context) (func() (struct{}, error), error) {
			if err := create(ctx); err != nil {
				return nil, err
			}
			return func() (struct{}, error) { return struct{}{}, nil }, nil
		},
	}, createErr)
	return err
}

// fieldsChanged reports whether the plan changes any of fields, or any field
// below one. Without the changes, it assumes that it does.
func fieldsChanged(entry *PlanEntry, fields ...string) bool {
	if entry.Changes == nil {
		return true
	}
	for _, field := range fields {
		if entry.Changes.HasChange(structpath.MustParsePath(field)) {
			return true
		}
	}
	return false
}

// rootField returns the first field of path.
func rootField(path *structpath.PathNode) string {
	if path.IsRoot() {
		return ""
	}
	field, _ := path.AsSlice()[0].DotString()
	return field
}

// userViewProperties returns the table properties that DESCRIBE reports
// without the ones that the backend sets or reserves (see
// bundlesql.IsSystemProperty), so that those are never drift. It returns nil
// when none remain.
func userViewProperties(props map[string]string) map[string]string {
	var out map[string]string
	for key, value := range props {
		if bundlesql.IsSystemProperty(key) {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[key] = value
	}
	return out
}

// classifyViewProperty classifies a change of the table properties. A remote
// property that the config never declared was set outside the bundle and is
// skipped. A property that the config declares, also with an empty value, is
// managed. The generic plan skips a change of one property between absent and
// an empty value as empty, but a key with an empty value is still set, so a
// declared property whose key is absent on one side is updated.
func classifyViewProperty(path *structpath.PathNode, change *ChangeDesc) {
	switch change.Action {
	case deployplan.Update:
		if (path.Len() == 1 && isEmptyValue(change.Old) && isEmptyValue(change.New)) ||
			(path.Len() > 1 && change.Old == nil && change.New == nil) {
			change.Action = deployplan.Skip
			change.Reason = deployplan.ReasonUnmanaged
		}
	case deployplan.Skip:
		if path.Len() == 1 || change.Reason != deployplan.ReasonEmpty {
			return
		}
		// The values of one property are strings or nil when the key is
		// absent, so they compare with ==.
		if change.Old == nil && change.New == nil {
			change.Reason = deployplan.ReasonUnmanaged
		} else if change.New != change.Remote {
			change.Action = deployplan.Update
			change.Reason = ""
		}
	default:
		// The table properties are not part of the ID, so the plan neither
		// creates nor recreates a view for them.
	}
}

// diffViewProperties returns the table properties that an in-place update
// sets, because the config adds or changes them, and the keys that it unsets,
// because the config removed them: keys that the old state of the plan
// declares and the config no longer does. Properties set outside the bundle
// that the config never declared are left alone. Without the remote state of
// the plan, every declared property is set.
func diffViewProperties(declared map[string]string, entry *PlanEntry) (setProps map[string]string, unsetKeys []string) {
	var remote map[string]string
	remoteKnown := false
	switch r := entry.RemoteState.(type) {
	case *ViewRemote:
		if r != nil {
			remote, remoteKnown = r.Properties, true
		}
	case *MetricViewRemote:
		if r != nil {
			remote, remoteKnown = r.Properties, true
		}
	}
	for key, value := range declared {
		if current, ok := remote[key]; remoteKnown && ok && current == value {
			continue
		}
		if setProps == nil {
			setProps = map[string]string{}
		}
		setProps[key] = value
	}
	for key := range removedViewProperties(entry.Changes) {
		if _, ok := declared[key]; !ok {
			unsetKeys = append(unsetKeys, key)
		}
	}
	slices.Sort(unsetKeys)
	return setProps, unsetKeys
}

// removedViewProperties returns the properties that the old state of the plan
// declares, which is where the plan records a property that the config
// removed: at properties['<key>'] for one property, or at properties for the
// whole map.
func removedViewProperties(changes deployplan.Changes) map[string]bool {
	removed := map[string]bool{}
	for pathString, change := range changes {
		path, err := structpath.ParsePath(pathString)
		if err != nil || rootField(path) != "properties" || change.Old == nil {
			continue
		}
		switch path.Len() {
		case 1:
			for _, key := range mapKeys(change.Old) {
				removed[key] = true
			}
		case 2:
			if key, ok := path.StringKey(); ok {
				removed[key] = true
			}
		}
	}
	return removed
}

// mapKeys returns the keys of a map with string keys: a typed one from the
// plan, or one decoded from a saved plan.
func mapKeys(v any) []string {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return nil
	}
	keys := make([]string, 0, rv.Len())
	for _, k := range rv.MapKeys() {
		keys = append(keys, k.String())
	}
	return keys
}

// updateViewProperties applies the property changes of diffViewProperties
// in place.
func updateViewProperties(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name string, declared map[string]string, entry *PlanEntry) error {
	setProps, unsetKeys := diffViewProperties(declared, entry)
	if err := bundlesql.SetViewProperties(ctx, api, warehouseID, catalog, schema, name, setProps); err != nil {
		return err
	}
	return bundlesql.UnsetViewProperties(ctx, api, warehouseID, catalog, schema, name, unsetKeys)
}

// isEmptyValue reports whether a value of a change is absent or empty: nil, a
// nil pointer, an empty string, slice, or map.
func isEmptyValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil() || isEmptyValue(rv.Elem().Interface())
	case reflect.Slice, reflect.Map, reflect.String:
		return rv.Len() == 0
	default:
		return false
	}
}
