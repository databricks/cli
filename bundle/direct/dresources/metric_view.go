package dresources

import (
	"context"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	bundlesql "github.com/databricks/cli/bundle/sql"
	"github.com/databricks/cli/bundle/sql/metricview"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
)

// MetricViewState holds the name of a metric view, its comment and table
// properties, and its YAML definition, which is passed through as text.
// Grants are managed outside it; file_path is loaded into spec during
// initialization, which also moves a top-level comment of the definition to
// comment.
type MetricViewState struct {
	CatalogName string            `json:"catalog_name,omitempty"`
	SchemaName  string            `json:"schema_name,omitempty"`
	Name        string            `json:"name,omitempty"`
	WarehouseId string            `json:"warehouse_id,omitempty"`
	Comment     string            `json:"comment,omitempty"`
	Properties  map[string]string `json:"properties,omitempty"`
	Spec        string            `json:"spec"`
}

// MetricViewRemote is a metric view as DESCRIBE TABLE EXTENDED reports it,
// under the names of the state fields. It has no name fields: DESCRIBE does
// not report them, and DoRead finds the view by its ID, which is made of them.
// Properties leaves out the ones that the backend sets, such as metric_view.*.
type MetricViewRemote struct {
	Comment     string            `json:"comment,omitempty"`
	Properties  map[string]string `json:"properties,omitempty"`
	Spec        string            `json:"spec"`
	CreatedTime string            `json:"created_time,omitempty"`
	CreatedBy   string            `json:"created_by,omitempty"`
}

type ResourceMetricView struct {
	client *databricks.WorkspaceClient
}

func (*ResourceMetricView) New(client *databricks.WorkspaceClient) *ResourceMetricView {
	return &ResourceMetricView{client: client}
}

func (*ResourceMetricView) PrepareState(input *resources.MetricView) *MetricViewState {
	// NormalizeViewDefinitions turned the definition into a YAML string.
	spec, _ := input.Spec.(string)
	return &MetricViewState{
		CatalogName: input.CatalogName,
		SchemaName:  input.SchemaName,
		Name:        input.Name,
		WarehouseId: input.WarehouseId,
		Comment:     input.Comment,
		Properties:  input.Properties,
		Spec:        spec,
	}
}

func (*ResourceMetricView) RemapState(remote *MetricViewRemote) *MetricViewState {
	return &MetricViewState{
		CatalogName: "",
		SchemaName:  "",
		Name:        "",
		WarehouseId: "",
		Comment:     remote.Comment,
		Properties:  remote.Properties,
		Spec:        remote.Spec,
	}
}

// IDFromState returns the full name, which is the ID.
func (*ResourceMetricView) IDFromState(state *MetricViewState) string {
	return state.CatalogName + "." + state.SchemaName + "." + state.Name
}

func (r *ResourceMetricView) DoReadWithState(ctx context.Context, id string, state, fallbackState *MetricViewState) (*MetricViewRemote, error) {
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
	d, err := bundlesql.Read(ctx, r.client.StatementExecution, warehouseID, catalog, schema, name, bundlesql.TableTypeMetricView)
	if err != nil {
		return nil, err
	}
	return &MetricViewRemote{
		Comment:     d.Comment,
		Properties:  userViewProperties(d.TableProperties),
		Spec:        d.ViewText,
		CreatedTime: d.CreatedTime,
		CreatedBy:   d.CreatedBy,
	}, nil
}

func metricViewSpec(state *MetricViewState) bundlesql.MetricViewSpec {
	return bundlesql.MetricViewSpec{
		Comment:    state.Comment,
		Properties: state.Properties,
		Spec:       state.Spec,
	}
}

func (r *ResourceMetricView) DoCreate(ctx context.Context, state *MetricViewState) (string, *MetricViewRemote, error) {
	warehouseID, err := requireWarehouseID(state.WarehouseId)
	if err != nil {
		return "", nil, err
	}
	id, err := viewID(state.CatalogName, state.SchemaName, state.Name)
	if err != nil {
		return "", nil, err
	}
	create := func(ctx context.Context) error {
		return bundlesql.CreateMetricView(ctx, r.client.StatementExecution, warehouseID, state.CatalogName, state.SchemaName, state.Name, metricViewSpec(state))
	}
	start := time.Now()
	if err := create(ctx); err != nil {
		err = recoverViewCreate(ctx, r.client.StatementExecution, warehouseID, state.CatalogName, state.SchemaName, state.Name, bundlesql.TableTypeMetricView, start, create, err)
		if err != nil {
			return "", nil, err
		}
	}
	return id, nil, nil
}

// metricViewNonIDFields are the fields of a metric view that DoUpdate changes.
var metricViewNonIDFields = []string{"comment", "properties", "spec"}

// DoUpdate changes the view in place (see update).
func (r *ResourceMetricView) DoUpdate(ctx context.Context, id string, state *MetricViewState, entry *PlanEntry) (*MetricViewRemote, error) {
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
// the view in place with ALTER VIEW ... RENAME TO when its name changes (see
// ResourceView.DoUpdateWithID).
func (r *ResourceMetricView) DoUpdateWithID(ctx context.Context, id string, state *MetricViewState, entry *PlanEntry) (string, *MetricViewRemote, error) {
	warehouseID, err := requireWarehouseID(state.WarehouseId)
	if err != nil {
		return "", nil, err
	}
	catalog, schema, oldName, newID, err := viewRenameTarget(id, state.CatalogName, state.SchemaName, state.Name, entry)
	if err != nil {
		return "", nil, err
	}
	if fieldsChanged(entry, metricViewNonIDFields...) {
		if err := r.update(ctx, warehouseID, catalog, schema, oldName, state, entry); err != nil {
			return "", nil, err
		}
	}
	if !strings.EqualFold(oldName, state.Name) {
		err := bundlesql.Rename(ctx, r.client.StatementExecution, warehouseID, catalog, schema, oldName, state.Name)
		if err != nil {
			return "", nil, err
		}
	}
	return newID, nil, nil
}

// update changes only what the plan changes, in place. Only a change of the
// definition replaces it, with ALTER VIEW ... AS, which keeps the view's
// comment and its columns' comments when the new definition omits them, so
// the column comments that the remote view has and the new definition drops
// are cleared in its body. The comment is set with COMMENT ON TABLE and the
// table properties with SET and UNSET TBLPROPERTIES, which leave the
// definition, and so its materializations, untouched. The remote state comes
// from the plan, both for a live deploy and for deploy --plan.
func (r *ResourceMetricView) update(ctx context.Context, warehouseID, catalog, schema, name string, state *MetricViewState, entry *PlanEntry) error {
	api := r.client.StatementExecution
	commentChanged := fieldsChanged(entry, "comment")
	if fieldsChanged(entry, "spec") {
		opts := bundlesql.MetricViewAlterOptions{
			UpdateComment:       commentChanged,
			ClearColumnComments: nil,
		}
		if remote, ok := entry.RemoteState.(*MetricViewRemote); ok && remote != nil {
			opts.ClearColumnComments = metricview.RemovedColumnComments(remote.Spec, state.Spec)
		}
		var alterComment string
		if commentChanged {
			alterComment = state.Comment
		}
		alterSpec := bundlesql.MetricViewSpec{
			Comment:    alterComment,
			Properties: nil,
			Spec:       state.Spec,
		}
		if err := bundlesql.AlterMetricView(ctx, api, warehouseID, catalog, schema, name, alterSpec, opts); err != nil {
			return err
		}
	} else if commentChanged {
		if err := bundlesql.SetViewComment(ctx, api, warehouseID, catalog, schema, name, state.Comment); err != nil {
			return err
		}
	}
	if !fieldsChanged(entry, "properties") {
		return nil
	}
	return updateViewProperties(ctx, api, warehouseID, catalog, schema, name, state.Properties, entry)
}

func (r *ResourceMetricView) DoDelete(ctx context.Context, id string, state *MetricViewState) error {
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
	return bundlesql.Drop(ctx, r.client.StatementExecution, warehouseID, catalog, schema, name, bundlesql.TableTypeMetricView)
}

// OverrideChangeDesc corrects the classifications of the generic plan for
// what the backend does with a metric view:
//
//   - A name that changes only in case names the same view.
//   - Remote table properties that the config never declared are not drift,
//     and a declared property with an empty value is managed (see
//     classifyViewProperty).
//   - The backend stores a definition in its own form: it rewrites some
//     fields, and for versions 1.1 and later it reports the view comment,
//     which the bundle sets in the view header, inside the definition. A
//     definition that is the same as the remote one after those rewrites is
//     unchanged (see metricview.Equal).
func (*ResourceMetricView) OverrideChangeDesc(ctx context.Context, path *structpath.PathNode, change *ChangeDesc, _ *MetricViewRemote) error {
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
	if field, ok := path.DotString(); !ok || path.Len() != 1 || field != "spec" {
		return nil
	}
	local, lok := change.New.(string)
	remote, rok := change.Remote.(string)
	if !lok || !rok {
		return nil
	}
	equal, err := metricview.Equal(local, remote, metricview.EqualOptions{
		IgnoreTopLevelComment: true,
		IgnoreColumnComments:  false,
	})
	if err != nil {
		// A definition that does not parse is not known to be unchanged, so
		// the update goes ahead and the backend reports what is wrong with it.
		log.Debugf(ctx, "comparing metric view definitions at %s: %s", path, err)
		return nil
	}
	if equal {
		change.Action = deployplan.Skip
		change.Reason = reasonViewNormalizedYAML
	}
	return nil
}
