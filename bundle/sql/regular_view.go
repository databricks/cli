package sql

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/sqlexec"
	"github.com/databricks/cli/libs/sqlexec/sqltext"
	dbsql "github.com/databricks/databricks-sdk-go/service/sql"
)

// schemaBindingModes are the WITH SCHEMA modes of a view, as DESCRIBE reports
// them in view_schema_mode.
var schemaBindingModes = []string{"BINDING", "COMPENSATION", "EVOLUTION", "TYPE EVOLUTION"}

// RegularViewSpec is the definition of an ordinary SQL view. Query is passed
// through to the backend as written, apart from the whitespace, comments, and
// semicolons around it, which sqltext.TrimQuery removes.
type RegularViewSpec struct {
	Comment string
	Columns []Column
	// SchemaBinding is a WITH SCHEMA mode, matched case-insensitively, or ""
	// for the backend's default.
	SchemaBinding string
	Properties    map[string]string
	Query         string
}

// CreateRegularView issues CREATE VIEW. It does not use OR REPLACE, so that it
// fails rather than take over an existing object with the same name.
func CreateRegularView(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name string, spec RegularViewSpec) error {
	if err := ValidateProperties(spec.Properties); err != nil {
		return err
	}
	stmt, err := regularViewStatement("CREATE VIEW ", catalog, schema, name, spec)
	if err != nil {
		return err
	}
	_, err = sqlexec.New(api, warehouseID).Execute(ctx, stmt, inViewNamespace(catalog, schema)...)
	return err
}

// UpdateRegularViewOptions selects how UpdateRegularView changes a view.
type UpdateRegularViewOptions struct {
	// QueryOnly updates the view with ALTER VIEW ... AS, which replaces only
	// the query and keeps the view's comment, schema binding, and properties.
	// Set it when the query is the only change, apart from a comment removed
	// with ClearComment, and the spec has no columns.
	QueryOnly bool
	// ClearComment clears the view comment when the spec has none. Both
	// ALTER VIEW ... AS and CREATE OR REPLACE VIEW keep a comment that the
	// statement omits.
	ClearComment bool
}

// UpdateRegularView updates an existing view. With opts.QueryOnly it issues
// ALTER VIEW ... AS, which keeps the view's identity, grants, comment, schema
// binding, and properties. Otherwise it issues CREATE OR REPLACE VIEW to
// replace the columns, schema binding, properties, query, and a set comment in
// one statement; depending on the Databricks Runtime version, CREATE OR REPLACE
// VIEW can reset the view's identity and grants, so prefer opts.QueryOnly,
// SetViewComment, SetViewProperties, and UnsetViewProperties whenever only
// those fields change. Either way, opts.ClearComment then clears a comment that
// the spec no longer has.
func UpdateRegularView(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name string, spec RegularViewSpec, opts UpdateRegularViewOptions) error {
	var stmt string
	var err error
	if opts.QueryOnly {
		stmt, err = alterRegularViewStatement(catalog, schema, name, spec)
	} else {
		if err := ValidateProperties(spec.Properties); err != nil {
			return err
		}
		stmt, err = regularViewStatement("CREATE OR REPLACE VIEW ", catalog, schema, name, spec)
	}
	if err != nil {
		return err
	}
	if _, err := sqlexec.New(api, warehouseID).Execute(ctx, stmt, inViewNamespace(catalog, schema)...); err != nil {
		return err
	}
	if opts.ClearComment && spec.Comment == "" {
		return SetViewComment(ctx, api, warehouseID, catalog, schema, name, "")
	}
	return nil
}

// alterRegularViewStatement returns the ALTER VIEW ... AS statement that
// replaces the query of a view. It rejects header fields that ALTER VIEW ... AS
// cannot change.
func alterRegularViewStatement(catalog, schema, name string, spec RegularViewSpec) (string, error) {
	if len(spec.Columns) > 0 {
		return "", errors.New("a query-only view update cannot declare columns")
	}
	if spec.Comment != "" {
		return "", errors.New("a query-only view update cannot set a comment; use SetViewComment")
	}
	if spec.SchemaBinding != "" {
		return "", errors.New("a query-only view update cannot set schema_binding")
	}
	if len(spec.Properties) > 0 {
		return "", errors.New("a query-only view update cannot set table properties; use SetViewProperties and UnsetViewProperties")
	}
	query, err := viewQuery(spec)
	if err != nil {
		return "", err
	}
	return "ALTER VIEW " + quoteFullName(catalog, schema, name) + " AS " + query, nil
}

// viewQuery returns the query of spec as the backend stores it, or an error
// when it holds no query.
func viewQuery(spec RegularViewSpec) (string, error) {
	query := sqltext.TrimQuery(spec.Query)
	if query == "" {
		return "", errors.New("view query must not be empty")
	}
	return query, nil
}

func regularViewStatement(prefix, catalog, schema, name string, spec RegularViewSpec) (string, error) {
	query, err := viewQuery(spec)
	if err != nil {
		return "", err
	}
	mode := NormalizeSchemaBinding(spec.SchemaBinding)
	if mode != "" && !slices.Contains(schemaBindingModes, mode) {
		return "", fmt.Errorf("unknown schema binding %q, expected one of %s", spec.SchemaBinding, strings.Join(schemaBindingModes, ", "))
	}

	var b strings.Builder
	b.WriteString(prefix)
	b.WriteString(quoteFullName(catalog, schema, name))
	b.WriteString(columnList(spec.Columns))
	if spec.Comment != "" {
		b.WriteString(" COMMENT " + quoteStringLiteral(spec.Comment))
	}
	if mode != "" {
		b.WriteString(" WITH SCHEMA " + mode)
	}
	if len(spec.Properties) > 0 {
		b.WriteString(" TBLPROPERTIES " + formatProperties(spec.Properties))
	}
	b.WriteString(" AS ")
	b.WriteString(query)
	return b.String(), nil
}

// NormalizeSchemaBinding returns a WITH SCHEMA mode in the form that DESCRIBE
// reports in view_schema_mode: uppercase, with words separated by a single
// space, so that "type_evolution" becomes "TYPE EVOLUTION".
func NormalizeSchemaBinding(s string) string {
	return strings.Join(strings.Fields(strings.ToUpper(strings.ReplaceAll(s, "_", " "))), " ")
}
