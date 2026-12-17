package dresources

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	bundlesql "github.com/databricks/cli/bundle/sql"
	"github.com/databricks/cli/libs/sqlexec/sqltext"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
)

// ViewState holds the name of an ordinary SQL view and its header and query.
// Grants are managed outside it; file_path is loaded into query during
// initialization.
type ViewState struct {
	CatalogName   string             `json:"catalog_name,omitempty"`
	SchemaName    string             `json:"schema_name,omitempty"`
	Name          string             `json:"name,omitempty"`
	WarehouseId   string             `json:"warehouse_id,omitempty"`
	Comment       string             `json:"comment,omitempty"`
	Columns       []bundlesql.Column `json:"columns,omitempty"`
	SchemaBinding string             `json:"schema_binding,omitempty"`
	Properties    map[string]string  `json:"properties,omitempty"`
	Query         string             `json:"query"`
}

// ViewRemote is a view as DESCRIBE TABLE EXTENDED reports it, under the names
// of the state fields, so that the plan compares each field with its remote
// value. Properties leaves out the ones that the backend sets, such as
// view.*. It has no name fields: DESCRIBE does not report them, and DoRead
// finds the view by its ID, which is made of them.
type ViewRemote struct {
	Comment       string             `json:"comment,omitempty"`
	Columns       []bundlesql.Column `json:"columns,omitempty"`
	SchemaBinding string             `json:"schema_binding,omitempty"`
	Properties    map[string]string  `json:"properties,omitempty"`
	Query         string             `json:"query"`
	CreatedTime   string             `json:"created_time,omitempty"`
	CreatedBy     string             `json:"created_by,omitempty"`
}

type ResourceView struct {
	client *databricks.WorkspaceClient
}

func (*ResourceView) New(client *databricks.WorkspaceClient) *ResourceView {
	return &ResourceView{client: client}
}

func (*ResourceView) PrepareState(input *resources.View) *ViewState {
	var columns []bundlesql.Column
	for _, c := range input.Columns {
		columns = append(columns, bundlesql.Column{
			Name:    c.Name,
			Comment: c.Comment,
		})
	}
	return &ViewState{
		CatalogName:   input.CatalogName,
		SchemaName:    input.SchemaName,
		Name:          input.Name,
		WarehouseId:   input.WarehouseId,
		Comment:       input.Comment,
		Columns:       columns,
		SchemaBinding: input.SchemaBinding,
		Properties:    input.Properties,
		Query:         input.Query,
	}
}

func (*ResourceView) RemapState(remote *ViewRemote) *ViewState {
	return &ViewState{
		CatalogName:   "",
		SchemaName:    "",
		Name:          "",
		WarehouseId:   "",
		Comment:       remote.Comment,
		Columns:       remote.Columns,
		SchemaBinding: remote.SchemaBinding,
		Properties:    remote.Properties,
		Query:         remote.Query,
	}
}

// IDFromState returns the full name, which is the ID.
func (*ResourceView) IDFromState(state *ViewState) string {
	return state.CatalogName + "." + state.SchemaName + "." + state.Name
}

func (r *ResourceView) DoReadWithState(ctx context.Context, id string, state, fallbackState *ViewState) (*ViewRemote, error) {
	var primary, fallback string
	if state != nil {
		primary = state.WarehouseId
	}
	if fallbackState != nil {
		fallback = fallbackState.WarehouseId
	}
	warehouseID, err := readWarehouseID(primary, fallback)
	if err != nil {
		return nil, err
	}
	catalog, schema, name, err := splitViewID(id)
	if err != nil {
		return nil, err
	}
	d, err := bundlesql.Read(ctx, r.client.StatementExecution, warehouseID, catalog, schema, name, bundlesql.TableTypeView)
	if err != nil {
		return nil, err
	}
	return &ViewRemote{
		Comment:       d.Comment,
		Columns:       d.Columns,
		SchemaBinding: d.SchemaMode,
		Properties:    userViewProperties(d.TableProperties),
		Query:         d.ViewText,
		CreatedTime:   d.CreatedTime,
		CreatedBy:     d.CreatedBy,
	}, nil
}

func viewSpec(state *ViewState) bundlesql.RegularViewSpec {
	return bundlesql.RegularViewSpec{
		Comment:       state.Comment,
		Columns:       state.Columns,
		SchemaBinding: state.SchemaBinding,
		Properties:    state.Properties,
		Query:         state.Query,
	}
}

func (r *ResourceView) DoCreate(ctx context.Context, state *ViewState) (string, *ViewRemote, error) {
	warehouseID, err := requireWarehouseID(state.WarehouseId)
	if err != nil {
		return "", nil, err
	}
	id, err := viewID(state.CatalogName, state.SchemaName, state.Name)
	if err != nil {
		return "", nil, err
	}
	create := func(ctx context.Context) error {
		return bundlesql.CreateRegularView(ctx, r.client.StatementExecution, warehouseID, state.CatalogName, state.SchemaName, state.Name, viewSpec(state))
	}
	start := time.Now()
	if err := create(ctx); err != nil {
		err = recoverViewCreate(ctx, r.client.StatementExecution, warehouseID, state.CatalogName, state.SchemaName, state.Name, bundlesql.TableTypeView, start, create, err)
		if err != nil {
			return "", nil, err
		}
	}
	return id, nil, nil
}

// viewNonIDFields are the fields of a view that DoUpdate changes.
var viewNonIDFields = []string{"comment", "columns", "schema_binding", "properties", "query"}

// DoUpdate replaces the view in place (see update).
func (r *ResourceView) DoUpdate(ctx context.Context, id string, state *ViewState, entry *PlanEntry) (*ViewRemote, error) {
	warehouseID, err := requireWarehouseID(state.WarehouseId)
	if err != nil {
		return nil, err
	}
	catalog, schema, name, err := splitViewID(id)
	if err != nil {
		return nil, err
	}
	return nil, r.update(ctx, warehouseID, catalog, schema, name, state, entry)
}

// DoUpdateWithID applies the other changes of the plan, if any, then renames
// the view in place with ALTER VIEW ... RENAME TO when its name changes, which
// keeps its grants and fails rather than replace an object that already has
// the new name. The other changes go first, under the old name: if they fail,
// the view is not renamed yet, so the state still points at it.
func (r *ResourceView) DoUpdateWithID(ctx context.Context, id string, state *ViewState, entry *PlanEntry) (string, *ViewRemote, error) {
	warehouseID, err := requireWarehouseID(state.WarehouseId)
	if err != nil {
		return "", nil, err
	}
	catalog, schema, oldName, newID, err := viewRenameTarget(id, state.CatalogName, state.SchemaName, state.Name, entry)
	if err != nil {
		return "", nil, err
	}
	if fieldsChanged(entry, viewNonIDFields...) {
		if err := r.update(ctx, warehouseID, catalog, schema, oldName, state, entry); err != nil {
			return "", nil, err
		}
	}
	// Unity Catalog names are case-insensitive, so a change of case alone is
	// not a rename.
	if !strings.EqualFold(oldName, state.Name) {
		err := bundlesql.Rename(ctx, r.client.StatementExecution, warehouseID, catalog, schema, oldName, state.Name)
		if err != nil {
			return "", nil, err
		}
	}
	return newID, nil, nil
}

// update applies the changes of the plan in place with the fewest
// statements. A view replaces its query with ALTER VIEW ... AS, its comment
// with COMMENT ON TABLE, and its table properties with SET and UNSET
// TBLPROPERTIES, each only when it changes, which keeps everything else,
// including properties set outside the bundle. ALTER VIEW ... AS cannot
// declare columns, so a change of the columns or schema binding, or of the
// query of a view that declares them, replaces the view with CREATE OR
// REPLACE VIEW instead (see replaceView).
func (r *ResourceView) update(ctx context.Context, warehouseID, catalog, schema, name string, state *ViewState, entry *PlanEntry) error {
	headerSet := len(state.Columns) > 0 || state.SchemaBinding != ""
	queryChanged := fieldsChanged(entry, "query")
	if fieldsChanged(entry, "columns", "schema_binding") || (queryChanged && headerSet) {
		return r.replaceView(ctx, warehouseID, catalog, schema, name, state, entry)
	}
	api := r.client.StatementExecution
	if queryChanged {
		querySpec := bundlesql.RegularViewSpec{
			Comment:       "",
			Columns:       nil,
			SchemaBinding: "",
			Properties:    nil,
			Query:         state.Query,
		}
		err := bundlesql.UpdateRegularView(ctx, api, warehouseID, catalog, schema, name, querySpec, bundlesql.UpdateRegularViewOptions{
			QueryOnly:    true,
			ClearComment: false,
		})
		if err != nil {
			return err
		}
	}
	if fieldsChanged(entry, "comment") {
		if err := bundlesql.SetViewComment(ctx, api, warehouseID, catalog, schema, name, state.Comment); err != nil {
			return err
		}
	}
	if !fieldsChanged(entry, "properties") {
		return nil
	}
	return updateViewProperties(ctx, api, warehouseID, catalog, schema, name, state.Properties, entry)
}

// replaceView replaces the view with CREATE OR REPLACE VIEW, which keeps a
// comment that the statement omits, so a removed comment is cleared after it.
// It replaces the table properties, so it also sets the ones that the config
// does not declare (see replacedViewProperties). The backend can also keep
// the comment of a column that the statement declares without one, so a
// removed column comment is cleared after it.
func (r *ResourceView) replaceView(ctx context.Context, warehouseID, catalog, schema, name string, state *ViewState, entry *PlanEntry) error {
	api := r.client.StatementExecution
	spec := viewSpec(state)
	remote, _ := entry.RemoteState.(*ViewRemote)
	if remote != nil {
		spec.Properties = replacedViewProperties(state.Properties, remote.Properties, entry.Changes)
	}
	err := bundlesql.UpdateRegularView(ctx, api, warehouseID, catalog, schema, name, spec, bundlesql.UpdateRegularViewOptions{
		QueryOnly:    false,
		ClearComment: fieldsChanged(entry, "comment"),
	})
	if err != nil || remote == nil {
		return err
	}
	for _, column := range removedViewColumnComments(state.Columns, remote.Columns) {
		if err := bundlesql.SetColumnComment(ctx, api, warehouseID, catalog, schema, name, column, "", false); err != nil {
			return err
		}
	}
	return nil
}

// replacedViewProperties returns the table properties to set when CREATE OR
// REPLACE VIEW replaces a view, which drops every property that the statement
// omits. The plan does not manage a remote property that the config does not
// declare, so it is set again and survives the update, unless the backend set
// it or the config declared it before (in the old state of the plan), which
// means that the config removed it.
func replacedViewProperties(declared, remote map[string]string, changes deployplan.Changes) map[string]string {
	removed := removedViewProperties(changes)
	out := maps.Clone(declared)
	for key, value := range remote {
		if _, ok := declared[key]; ok || removed[key] || bundlesql.IsSystemProperty(key) {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[key] = value
	}
	return out
}

// removedViewColumnComments returns the declared columns without a comment
// that have one remotely. Unity Catalog compares column names
// case-insensitively.
func removedViewColumnComments(declared, remote []bundlesql.Column) []string {
	var out []string
	for _, column := range declared {
		if column.Comment != "" {
			continue
		}
		if slices.ContainsFunc(remote, func(c bundlesql.Column) bool {
			return c.Comment != "" && strings.EqualFold(c.Name, column.Name)
		}) {
			out = append(out, column.Name)
		}
	}
	return out
}

func (r *ResourceView) DoDelete(ctx context.Context, id string, state *ViewState) error {
	var wid string
	if state != nil {
		wid = state.WarehouseId
	}
	warehouseID, err := requireWarehouseID(wid)
	if err != nil {
		return err
	}
	catalog, schema, name, err := splitViewID(id)
	if err != nil {
		return err
	}
	return bundlesql.Drop(ctx, r.client.StatementExecution, warehouseID, catalog, schema, name, bundlesql.TableTypeView)
}

// OverrideChangeDesc corrects the classifications of the generic plan for
// what the backend does with a view:
//
//   - A name that changes only in case names the same view.
//   - The backend stores the query without the whitespace, comments, and
//     semicolons around it, so a query that differs from the remote one only
//     by those is unchanged.
//   - The schema binding is compared in its normalized form, and a view that
//     declares none has the backend's default, COMPENSATION.
//   - The backend infers the columns of a view that declares none from its
//     query, and adds table properties of its own, so remote columns and
//     properties that the config never declared are not drift. The comments
//     of declared columns are managed. Declared column names are compared
//     case-insensitively.
//   - A declared property with an empty value is managed (see
//     classifyViewProperty).
func (*ResourceView) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, _ *ViewRemote) error {
	if skipViewNameCase(path, change) {
		return nil
	}
	if rootField(path) == "properties" {
		classifyViewProperty(path, change)
		return nil
	}
	if change.Action != deployplan.Update {
		return nil
	}
	switch rootField(path) {
	case "query":
		if path.Len() == 1 && equalStringsBy(change.New, change.Remote, sqltext.TrimQuery) {
			change.Action = deployplan.Skip
			change.Reason = reasonViewNormalizedSQL
		}
	case "schema_binding":
		if path.Len() != 1 {
			return nil
		}
		if equalStringsBy(change.New, change.Remote, bundlesql.NormalizeSchemaBinding) {
			change.Action = deployplan.Skip
			change.Reason = reasonViewNormalizedSQL
		} else if isEmptyValue(change.New) && isEmptyValue(change.Old) && change.Remote == "COMPENSATION" {
			change.Action = deployplan.Skip
			change.Reason = reasonViewDefaultBinding
		}
	case "columns":
		// A remote column comment is managed for a declared column, so only
		// the whole list is unmanaged.
		if path.Len() == 1 && isEmptyValue(change.Old) && isEmptyValue(change.New) {
			change.Action = deployplan.Skip
			change.Reason = deployplan.ReasonUnmanaged
			return nil
		}
		if last, ok := path.DotString(); ok && last == "name" && equalStringsBy(change.New, change.Remote, strings.ToLower) {
			change.Action = deployplan.Skip
			change.Reason = reasonViewNameCase
		}
	}
	return nil
}

// equalStringsBy reports whether a and b are strings that are equal once
// normalized by normalize.
func equalStringsBy(a, b any, normalize func(string) string) bool {
	as, aok := a.(string)
	bs, bok := b.(string)
	return aok && bok && normalize(as) == normalize(bs)
}
