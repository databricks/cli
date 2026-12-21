// Package sql manages Unity Catalog views through SQL DDL run with the
// Statement Execution API. It covers ordinary SQL views, whose body is a SQL
// query, and metric views, whose body is a YAML definition. Neither body is
// modeled: a query is passed through as text, and a metric view definition is
// handled as an untyped YAML tree so that fields this package does not know
// about survive unchanged.
package sql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/sqlexec"
	"github.com/databricks/databricks-sdk-go/apierr"
	dbsql "github.com/databricks/databricks-sdk-go/service/sql"
)

// The table_type values that information_schema.tables and DESCRIBE report.
const (
	TableTypeView       = "VIEW"
	TableTypeMetricView = "METRIC_VIEW"
)

// SQLSTATE codes that Databricks SQL returns for missing or duplicate objects.
// 42P01 is TABLE_OR_VIEW_NOT_FOUND, 42704 is SCHEMA_NOT_FOUND and
// NO_SUCH_CATALOG_EXCEPTION, 42P08 is CATALOG_NOT_FOUND, and 42P07 is
// TABLE_OR_VIEW_ALREADY_EXISTS.
const (
	sqlStateTableOrViewNotFound      = "42P01"
	sqlStateUndefinedObject          = "42704"
	sqlStateCatalogNotFound          = "42P08"
	SQLStateTableOrViewAlreadyExists = "42P07"
)

// Column is a column of a view as declared in the view header and as DESCRIBE
// reports it.
type Column struct {
	Name    string `json:"name"`
	Comment string `json:"comment,omitempty"`
}

// ViewDefinition holds the fields read from DESCRIBE TABLE EXTENDED ... AS
// JSON. ViewText is the SQL query of an ordinary view or the YAML definition
// of a metric view. CreatedTime and CreatedBy are taken from
// information_schema.tables when it reports them, because DESCRIBE names the
// engine rather than the Unity Catalog principal as the creator.
type ViewDefinition struct {
	Type            string            `json:"type"`
	ViewText        string            `json:"view_text"`
	Comment         string            `json:"comment"`
	Columns         []Column          `json:"columns"`
	SchemaMode      string            `json:"view_schema_mode"`
	TableProperties map[string]string `json:"table_properties"`
	CreatedTime     string            `json:"created_time"`
	CreatedBy       string            `json:"created_by"`
}

// quoteName backtick-quotes a SQL identifier, doubling embedded backticks.
func quoteName(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}

func quoteFullName(catalog, schema, name string) string {
	return quoteName(catalog) + "." + quoteName(schema) + "." + quoteName(name)
}

// stringLiteralEscaper escapes the characters that end or alter a
// single-quoted Databricks SQL string literal. Line breaks are escaped too,
// so that every statement this package issues fits on one line.
var stringLiteralEscaper = strings.NewReplacer(
	`\`, `\\`,
	`'`, `\'`,
	"\n", `\n`,
	"\r", `\r`,
)

// quoteStringLiteral returns s as a single-quoted Databricks SQL string
// literal, which decodes backslash escapes.
func quoteStringLiteral(s string) string {
	return "'" + stringLiteralEscaper.Replace(s) + "'"
}

// columnList renders the optional column list of a view header, with a leading
// space, or "" when there are no columns.
func columnList(columns []Column) string {
	if len(columns) == 0 {
		return ""
	}
	items := make([]string, len(columns))
	for i, c := range columns {
		items[i] = quoteName(c.Name)
		if c.Comment != "" {
			items[i] += " COMMENT " + quoteStringLiteral(c.Comment)
		}
	}
	return " (" + strings.Join(items, ", ") + ")"
}

// inViewNamespace resolves unqualified names in a view body, such as a source
// table, in the view's own catalog and schema rather than in the warehouse's
// default namespace.
func inViewNamespace(catalog, schema string) []sqlexec.RequestOption {
	return []sqlexec.RequestOption{
		sqlexec.WithCatalog(catalog),
		sqlexec.WithSchema(schema),
	}
}

// tableInfo holds the columns that information_schema.tables reports for an
// object.
type tableInfo struct {
	tableType string
	created   string
	createdBy string
}

// lookupTableInfo returns what information_schema reports for the object, with
// an empty tableType when no object has the name.
func lookupTableInfo(ctx context.Context, client *sqlexec.Client, catalog, schema, name string) (tableInfo, error) {
	// The system catalog's information_schema returns no rows rather than an
	// error for a missing object, even when its catalog does not exist, where
	// a catalog's own information_schema fails. Unity Catalog stores names in
	// lowercase, and these string comparisons are case-sensitive.
	stmt := "SELECT table_type, created, created_by FROM system.information_schema.tables" +
		" WHERE table_catalog = :catalog AND table_schema = :schema AND table_name = :name"
	result, err := client.Execute(ctx, stmt, sqlexec.WithParameters([]dbsql.StatementParameterListItem{
		{
			Name:  "catalog",
			Value: strings.ToLower(catalog),
		},
		{
			Name:  "schema",
			Value: strings.ToLower(schema),
		},
		{
			Name:  "name",
			Value: strings.ToLower(name),
		},
	}))
	if err != nil {
		return tableInfo{}, err
	}
	if len(result.Rows) == 0 {
		return tableInfo{}, nil
	}
	row := result.Rows[0]
	if len(row) < 3 {
		return tableInfo{}, fmt.Errorf("information_schema.tables returned %d columns for %s, expected 3", len(row), quoteFullName(catalog, schema, name))
	}
	return tableInfo{
		tableType: row[0],
		created:   row[1],
		createdBy: row[2],
	}, nil
}

// Read returns the definition of the view, which must have table type
// expectedType. It returns apierr.ErrNotFound when no object has the name,
// also when its schema or catalog does not exist or it is dropped while it is
// read, and an error when the object has another type.
func Read(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name, expectedType string) (*ViewDefinition, error) {
	client := sqlexec.New(api, warehouseID)
	info, err := lookupTableInfo(ctx, client, catalog, schema, name)
	if err != nil {
		return nil, err
	}
	if info.tableType == "" {
		return nil, apierr.ErrNotFound
	}
	full := quoteFullName(catalog, schema, name)
	if info.tableType != expectedType {
		return nil, fmt.Errorf("%s exists as %q, expected %q", full, info.tableType, expectedType)
	}

	result, err := client.Execute(ctx, "DESCRIBE TABLE EXTENDED "+full+" AS JSON")
	if err != nil {
		// Another session can drop the object, or its schema or catalog,
		// between the two statements.
		if isNotFoundStatementError(err) {
			return nil, apierr.ErrNotFound
		}
		return nil, err
	}
	var d ViewDefinition
	if err := json.Unmarshal([]byte(scalar(result)), &d); err != nil {
		return nil, fmt.Errorf("parse DESCRIBE output of %s: %w", full, err)
	}
	// Another session can replace the object between the two statements.
	if d.Type != expectedType {
		return nil, fmt.Errorf("%s exists as %q, expected %q", full, d.Type, expectedType)
	}
	d.CreatedTime = info.created
	d.CreatedBy = info.createdBy
	return &d, nil
}

// isNotFoundStatementError reports whether err is a failed statement whose
// SQLSTATE says that the view, its schema, or its catalog does not exist.
func isNotFoundStatementError(err error) bool {
	statementErr, ok := errors.AsType[*sqlexec.StatementError](err)
	if !ok {
		return false
	}
	switch statementErr.SQLState {
	case sqlStateTableOrViewNotFound, sqlStateUndefinedObject, sqlStateCatalogNotFound:
		return true
	default:
		return false
	}
}

// scalar returns the first cell of a result, or "" when it has no rows.
func scalar(r *sqlexec.Result) string {
	if len(r.Rows) == 0 || len(r.Rows[0]) == 0 {
		return ""
	}
	return r.Rows[0][0]
}

// Rename issues ALTER VIEW ... RENAME TO, which moves a view of either type to
// a new name in the same schema and keeps its definition, comments, and
// grants. It fails when the new name is taken, leaving both objects in place.
func Rename(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, oldName, newName string) error {
	stmt := "ALTER VIEW " + quoteFullName(catalog, schema, oldName) + " RENAME TO " + quoteFullName(catalog, schema, newName)
	_, err := sqlexec.New(api, warehouseID).Execute(ctx, stmt)
	return err
}

// Drop issues DROP VIEW. It refuses to drop an object that exists with a type
// other than expectedType, such as an ordinary view where a metric view is
// expected. When no object has the name, it returns apierr.ErrNotFound without
// issuing DROP VIEW, which could otherwise drop an object of another type that
// another session creates in the meantime.
func Drop(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name, expectedType string) error {
	client := sqlexec.New(api, warehouseID)
	info, err := lookupTableInfo(ctx, client, catalog, schema, name)
	if err != nil {
		return err
	}
	if info.tableType == "" {
		return apierr.ErrNotFound
	}
	full := quoteFullName(catalog, schema, name)
	if info.tableType != expectedType {
		return fmt.Errorf("refusing to drop %s: exists as %q, expected %q", full, info.tableType, expectedType)
	}
	_, err = client.Execute(ctx, "DROP VIEW "+full)
	if err != nil && isNotFoundStatementError(err) {
		return apierr.ErrNotFound
	}
	return err
}

// SetViewComment sets the comment of a view, or clears it when comment is
// empty. Databricks SQL has no COMMENT ON VIEW; COMMENT ON TABLE applies to
// views of either type.
func SetViewComment(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name, comment string) error {
	value := "NULL"
	if comment != "" {
		value = quoteStringLiteral(comment)
	}
	stmt := "COMMENT ON TABLE " + quoteFullName(catalog, schema, name) + " IS " + value
	_, err := sqlexec.New(api, warehouseID).Execute(ctx, stmt)
	return err
}

// SetColumnComment sets the comment of a view column, or clears it when
// comment is empty. On a metric view column, IS NULL leaves the comment in
// place, so a metric view column comment is cleared with an empty string
// instead.
func SetColumnComment(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name, column, comment string, isMetricView bool) error {
	value := quoteStringLiteral(comment)
	if comment == "" && !isMetricView {
		value = "NULL"
	}
	stmt := "COMMENT ON COLUMN " + quoteFullName(catalog, schema, name) + "." + quoteName(column) + " IS " + value
	_, err := sqlexec.New(api, warehouseID).Execute(ctx, stmt)
	return err
}

// systemPropertyPrefixes and systemPropertyKeys, in lowercase, name the table
// properties that the backend sets on a view itself or reserves, such as the
// metric_view.* properties that describe a metric view's source, or the
// spark.internal.* properties that a refresh of a materialized metric view
// records. Statements that set them do not fail, so they are rejected here.
var (
	systemPropertyPrefixes = []string{"metric_view.", "view.", "spark.sql.", "spark.internal."}
	systemPropertyKeys     = []string{"comment", "owner", "transient_lastddltime"}
)

// IsSystemProperty reports whether key, matched case-insensitively, names a
// table property that the backend sets or reserves rather than one a user
// manages.
func IsSystemProperty(key string) bool {
	key = strings.ToLower(key)
	return slices.Contains(systemPropertyKeys, key) || slices.ContainsFunc(systemPropertyPrefixes, func(prefix string) bool {
		return strings.HasPrefix(key, prefix)
	})
}

// validatePropertyKey returns an error for a key that a view cannot manage.
func validatePropertyKey(key string) error {
	if key == "" {
		return errors.New("table property key must not be empty")
	}
	if IsSystemProperty(key) {
		return fmt.Errorf("table property %q is reserved: the keys comment, owner, and transient_lastDdlTime, and keys starting with metric_view., view., spark.sql., or spark.internal., are managed by Databricks", key)
	}
	return nil
}

// ValidateProperties returns an error for the first key, in sorted order, that
// is empty or names a system property (see IsSystemProperty).
func ValidateProperties(props map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(props)) {
		if err := validatePropertyKey(key); err != nil {
			return err
		}
	}
	return nil
}

// formatProperties renders the parenthesized property list of TBLPROPERTIES
// and SET TBLPROPERTIES, with sorted keys.
func formatProperties(props map[string]string) string {
	keys := slices.Sorted(maps.Keys(props))
	items := make([]string, len(keys))
	for i, k := range keys {
		items[i] = quoteStringLiteral(k) + " = " + quoteStringLiteral(props[k])
	}
	return "(" + strings.Join(items, ", ") + ")"
}

// SetViewProperties adds or changes table properties of a view of either type
// in place with ALTER VIEW ... SET TBLPROPERTIES, which keeps the view's
// definition, its other properties, and its grants. It does nothing when
// props is empty.
func SetViewProperties(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name string, props map[string]string) error {
	if len(props) == 0 {
		return nil
	}
	if err := ValidateProperties(props); err != nil {
		return err
	}
	stmt := "ALTER VIEW " + quoteFullName(catalog, schema, name) + " SET TBLPROPERTIES " + formatProperties(props)
	_, err := sqlexec.New(api, warehouseID).Execute(ctx, stmt)
	return err
}

// UnsetViewProperties removes table properties of a view of either type in
// place with ALTER VIEW ... UNSET TBLPROPERTIES IF EXISTS, which keeps the
// view's definition, its other properties, and its grants, and ignores keys
// the view does not have. It does nothing when keys is empty.
func UnsetViewProperties(ctx context.Context, api dbsql.StatementExecutionInterface, warehouseID, catalog, schema, name string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	keys = slices.Compact(slices.Sorted(slices.Values(keys)))
	items := make([]string, len(keys))
	for i, key := range keys {
		if err := validatePropertyKey(key); err != nil {
			return err
		}
		items[i] = quoteStringLiteral(key)
	}
	stmt := "ALTER VIEW " + quoteFullName(catalog, schema, name) + " UNSET TBLPROPERTIES IF EXISTS (" + strings.Join(items, ", ") + ")"
	_, err := sqlexec.New(api, warehouseID).Execute(ctx, stmt)
	return err
}
