package testserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/sqlexec/sqltext"
	"github.com/databricks/cli/libs/testserver/testsql"
	"github.com/databricks/cli/libs/yamlutil"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"go.yaml.in/yaml/v4"
)

// The CLI manages ordinary SQL views and metric views by issuing SQL DDL
// through the Statement Execution API. These matchers recognize the
// statements that bundle/sql issues, written the way it writes them, plus
// CREATE OR REPLACE VIEW for metric views, which tests use to change a view out
// of band. They are not a SQL implementation: a view's query is stored as
// text and never run. Each workspace has its own views.

const (
	viewIdentifier = "`(?:[^`]|``)+`"
	viewFullName   = viewIdentifier + `\.` + viewIdentifier + `\.` + viewIdentifier
	// viewStringLiteral matches a single-quoted string literal with backslash
	// escapes.
	viewStringLiteral = `'(?:[^'\\]|\\.)*'`
	viewColumn        = viewIdentifier + `(?: COMMENT ` + viewStringLiteral + `)?`
	viewProperty      = viewStringLiteral + ` = ` + viewStringLiteral
	viewPropertyList  = viewProperty + `(?:, ` + viewProperty + `)*`
)

const (
	tableTypeView       = "VIEW"
	tableTypeMetricView = "METRIC_VIEW"
)

// defaultViewSchemaMode is the schema binding of a view created without WITH
// SCHEMA.
const defaultViewSchemaMode = "COMPENSATION"

const (
	// viewCreatedLayout formats a creation time as information_schema.tables
	// reports it: in UTC with millisecond precision.
	viewCreatedLayout = "2006-01-02T15:04:05.000Z"
	// viewDescribeCreatedLayout formats a creation time as DESCRIBE reports it.
	viewDescribeCreatedLayout = "Mon Jan 02 15:04:05 MST 2006"
	// viewDescribeCreatedBy is the creator that DESCRIBE reports: the engine
	// rather than the Unity Catalog principal.
	viewDescribeCreatedBy = "Spark "
)

type viewRegexps struct {
	create          *regexp.Regexp
	alter           *regexp.Regexp
	rename          *regexp.Regexp
	comment         *regexp.Regexp
	columnComment   *regexp.Regexp
	setProperties   *regexp.Regexp
	unsetProperties *regexp.Regexp
	drop            *regexp.Regexp
	describe        *regexp.Regexp
	lookup          *regexp.Regexp
	fullName        *regexp.Regexp
	column          *regexp.Regexp
	property        *regexp.Regexp
	metricBody      *regexp.Regexp
	literal         *regexp.Regexp
}

var viewPatterns = sync.OnceValue(func() viewRegexps {
	return viewRegexps{
		create: regexp.MustCompile(`(?s)^CREATE( OR REPLACE)? VIEW (` + viewFullName + `)` +
			`(?: \((` + viewColumn + `(?:, ` + viewColumn + `)*)\))?` +
			`(?: COMMENT (` + viewStringLiteral + `))?` +
			`(?: WITH SCHEMA (BINDING|COMPENSATION|TYPE EVOLUTION|EVOLUTION))?` +
			`(?: TBLPROPERTIES \((` + viewPropertyList + `)\))?` +
			`( WITH METRICS LANGUAGE YAML)?` +
			`(?: TBLPROPERTIES \((` + viewPropertyList + `)\))? AS (.*)$`),
		alter:           regexp.MustCompile(`(?s)^ALTER VIEW (` + viewFullName + `) AS (.*)$`),
		rename:          regexp.MustCompile(`^ALTER VIEW (` + viewFullName + `) RENAME TO (` + viewFullName + `)$`),
		comment:         regexp.MustCompile(`^COMMENT ON (?:TABLE|VIEW) (` + viewFullName + `) IS (NULL|` + viewStringLiteral + `)$`),
		columnComment:   regexp.MustCompile(`^COMMENT ON COLUMN (` + viewFullName + `)\.(` + viewIdentifier + `) IS (NULL|` + viewStringLiteral + `)$`),
		setProperties:   regexp.MustCompile(`^ALTER VIEW (` + viewFullName + `) SET TBLPROPERTIES \((` + viewPropertyList + `)\)$`),
		unsetProperties: regexp.MustCompile(`^ALTER VIEW (` + viewFullName + `) UNSET TBLPROPERTIES( IF EXISTS)? \((` + viewStringLiteral + `(?:, ` + viewStringLiteral + `)*)\)$`),
		drop:            regexp.MustCompile(`^DROP VIEW( IF EXISTS)? (` + viewFullName + `)$`),
		describe:        regexp.MustCompile(`^DESCRIBE TABLE EXTENDED (` + viewFullName + `) AS JSON$`),
		lookup: regexp.MustCompile(`^SELECT ([a-z_]+(?:, [a-z_]+)*) FROM (system|` + viewIdentifier + `)\.information_schema\.tables ` +
			`WHERE table_catalog = :catalog AND table_schema = :schema AND table_name = :name$`),
		fullName:   regexp.MustCompile(`^(` + viewIdentifier + `)\.(` + viewIdentifier + `)\.(` + viewIdentifier + `)$`),
		column:     regexp.MustCompile(`(` + viewIdentifier + `)(?: COMMENT (` + viewStringLiteral + `))?`),
		property:   regexp.MustCompile(`(` + viewStringLiteral + `) = (` + viewStringLiteral + `)`),
		metricBody: regexp.MustCompile(`(?s)^\$\$\n(.*)\$\$$`),
		literal:    regexp.MustCompile(viewStringLiteral),
	}
})

// viewKey is a lowercased catalog, schema, and name. Unity Catalog stores
// names in lowercase.
type viewKey [3]string

// storedColumn is a view column. An empty comment is unset.
type storedColumn struct {
	name    string
	comment string
}

// storedView keeps the comments apart from the body, as the backend does:
// ALTER VIEW keeps the view comment, and a metric view's column comments that
// the new body omits, CREATE OR REPLACE VIEW keeps the comment of an ordinary
// view when it sets none, and COMMENT ON changes them without touching the
// body. An empty comment is unset. The columns of a metric view are its named
// dimensions and measures, in order. The properties are the ones that
// statements set; DESCRIBE adds the backend's own. The creation metadata is
// set by CREATE and kept by every other statement, including CREATE OR
// REPLACE.
type storedView struct {
	tableType   string
	body        string
	comment     string
	columns     []storedColumn
	schemaMode  string
	properties  map[string]string
	createdTime time.Time
	createdBy   string
}

// viewStore holds the views of a workspace. It does not rely on testsql
// running matchers one at a time.
type viewStore struct {
	mu    sync.Mutex
	views map[viewKey]storedView
}

func newViewStore() *viewStore {
	return &viewStore{views: map[viewKey]storedView{}}
}

// viewCaller is who submitted a statement: the views of their workspace, and
// their user name, which a view they create records as its creator.
type viewCaller struct {
	views    *viewStore
	userName string
}

type viewCallerKey struct{}

// withSQLCaller returns the context of a statement that req submits, which
// names the caller for the view matchers. A request without a workspace has no
// caller.
func withSQLCaller(req Request) context.Context {
	if req.Workspace == nil {
		return req.Context
	}
	return context.WithValue(req.Context, viewCallerKey{}, viewCaller{
		views:    req.Workspace.views,
		userName: userForToken(req.Token).UserName,
	})
}

// sqlCallerViews returns the caller that withSQLCaller put in the context of
// a statement.
func sqlCallerViews(r testsql.Request) (viewCaller, bool) {
	caller, ok := r.Context.Value(viewCallerKey{}).(viewCaller)
	return caller, ok
}

// registerViewSQL mounts the view matchers onto h. callerOf returns who
// submitted a statement, whose views it reads and changes, so that a CREATE
// is visible to a later DESCRIBE in the same workspace. They are fallbacks, so
// a test's own matcher for the same statement wins whenever it is registered.
func registerViewSQL(h *testsql.Handler, callerOf func(testsql.Request) (viewCaller, bool)) {
	re := viewPatterns()
	for _, m := range []struct {
		re *regexp.Regexp
		fn func(*viewStore, viewCaller, testsql.Request) testsql.Result
	}{
		{
			re: re.create,
			fn: (*viewStore).create,
		},
		{
			re: re.alter,
			fn: (*viewStore).alter,
		},
		{
			re: re.rename,
			fn: (*viewStore).rename,
		},
		{
			re: re.comment,
			fn: (*viewStore).setComment,
		},
		{
			re: re.columnComment,
			fn: (*viewStore).setColumnComment,
		},
		{
			re: re.setProperties,
			fn: (*viewStore).setProperties,
		},
		{
			re: re.unsetProperties,
			fn: (*viewStore).unsetProperties,
		},
		{
			re: re.drop,
			fn: (*viewStore).drop,
		},
		{
			re: re.describe,
			fn: (*viewStore).describe,
		},
		{
			re: re.lookup,
			fn: (*viewStore).lookup,
		},
	} {
		h.HandleFallbackPattern(m.re, func(r testsql.Request) testsql.Result {
			caller, ok := callerOf(r)
			if !ok {
				return sqlFailure("[INTERNAL_ERROR] The statement was not submitted to a workspace.")
			}
			return m.fn(caller.views, caller, r)
		})
	}
}

// dropParent drops the views of a deleted catalog, or of a deleted schema when
// schema is set, as Unity Catalog does.
func (s *viewStore) dropParent(catalog, schema string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	catalog, schema = strings.ToLower(catalog), strings.ToLower(schema)
	for key := range s.views {
		if key[0] == catalog && (schema == "" || key[1] == schema) {
			delete(s.views, key)
		}
	}
}

// moveParent moves the views of a renamed catalog, or of a renamed schema when
// oldSchema is set, as Unity Catalog does.
func (s *viewStore) moveParent(oldCatalog, oldSchema, newCatalog, newSchema string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	oldCatalog, newCatalog = strings.ToLower(oldCatalog), strings.ToLower(newCatalog)
	oldSchema, newSchema = strings.ToLower(oldSchema), strings.ToLower(newSchema)
	for key, view := range s.views {
		if key[0] != oldCatalog || (oldSchema != "" && key[1] != oldSchema) {
			continue
		}
		moved := viewKey{newCatalog, key[1], key[2]}
		if oldSchema != "" {
			moved[1] = newSchema
		}
		delete(s.views, key)
		s.views[moved] = view
	}
}

// getTableInfo returns the Unity Catalog table info of the view with the given
// full name, matched case-insensitively, as Unity Catalog does.
func (s *viewStore) getTableInfo(fullName string) (*catalog.TableInfo, bool) {
	parts := strings.Split(fullName, ".")
	if len(parts) != 3 {
		return nil, false
	}
	key := viewKey{strings.ToLower(parts[0]), strings.ToLower(parts[1]), strings.ToLower(parts[2])}
	s.mu.Lock()
	defer s.mu.Unlock()
	view, ok := s.views[key]
	if !ok {
		return nil, false
	}
	return &catalog.TableInfo{
		FullName:    key[0] + "." + key[1] + "." + key[2],
		CatalogName: key[0],
		SchemaName:  key[1],
		Name:        key[2],
		TableType:   catalog.TableType(view.tableType),
		Comment:     view.comment,
		CreatedAt:   view.createdTime.UnixMilli(),
		CreatedBy:   view.createdBy,
	}, true
}

func (s *viewStore) create(caller viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	re := viewPatterns()
	orReplace, name, columns, comment, mode, props, metrics, metricProps, body := r.Match[1], r.Match[2], r.Match[3], r.Match[4], r.Match[5], r.Match[6], r.Match[7], r.Match[8], r.Match[9]
	key := parseViewName(name)
	prior, exists := s.views[key]
	if exists && orReplace == "" {
		return sqlFailureWithState("42P07", "[TABLE_OR_VIEW_ALREADY_EXISTS] Cannot create table or view %s because it already exists.", name)
	}

	var header []storedColumn
	for _, m := range re.column.FindAllStringSubmatch(columns, -1) {
		header = append(header, storedColumn{name: unquoteIdentifier(m[1]), comment: unquoteStringLiteral(m[2])})
	}
	view := storedView{
		comment:     unquoteStringLiteral(comment),
		createdTime: time.Now().UTC(),
		createdBy:   caller.userName,
	}
	if exists {
		view.createdTime = prior.createdTime
		view.createdBy = prior.createdBy
	}

	if metrics != "" {
		if mode != "" || props != "" {
			return sqlFailure("[PARSE_SYNTAX_ERROR] Metric views do not accept WITH SCHEMA, and take TBLPROPERTIES after WITH METRICS LANGUAGE YAML.")
		}
		m := re.metricBody.FindStringSubmatch(body)
		if m == nil {
			return sqlFailure("[PARSE_SYNTAX_ERROR] Expected a $$-quoted metric view definition.")
		}
		def, err := parseMetricViewDefinition(m[1])
		if err != nil {
			return sqlFailure("[METRIC_VIEW_INVALID_VIEW_DEFINITION] %s", err)
		}
		view.tableType = tableTypeMetricView
		view.body = m[1]
		if view.comment == "" {
			view.comment = def.comment
		}
		view.columns = def.columns
		view.properties = parseViewProperties(metricProps)
		if header != nil {
			if len(header) != len(view.columns) {
				return sqlFailure("[CREATE_VIEW_COLUMN_ARITY_MISMATCH] The view declares %d columns but its definition has %d.", len(header), len(view.columns))
			}
			// The header renames the columns and sets their comments.
			for i, c := range header {
				view.columns[i].name = c.name
				if c.comment != "" {
					view.columns[i].comment = c.comment
				}
			}
		}
	} else {
		query := sqltext.TrimQuery(body)
		if query == "" {
			return sqlFailure("[PARSE_SYNTAX_ERROR] Syntax error at or near end of input.")
		}
		view.tableType = tableTypeView
		// The backend stores the query without the comments and semicolons
		// around it.
		view.body = query
		if exists && comment == "" {
			view.comment = prior.comment
		}
		view.columns = header
		if metricProps != "" {
			return sqlFailure("[PARSE_SYNTAX_ERROR] Syntax error at or near 'TBLPROPERTIES'.")
		}
		view.schemaMode = mode
		view.properties = parseViewProperties(props)
	}
	s.views[key] = view
	return testsql.Result{}
}

// alter replaces a view's query or a metric view's definition. An ordinary
// view keeps its comment, schema binding, and properties. A metric view keeps
// its properties, and the prior view and column comments when the new body omits them, and clears
// a column comment that the new body sets to "", as the backend does. The
// comments of columns that the new body drops go with them.
func (s *viewStore) alter(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := r.Match[1]
	key := parseViewName(name)
	prior, ok := s.views[key]
	if !ok {
		return viewNotFound(name)
	}
	if prior.tableType == tableTypeView {
		query := sqltext.TrimQuery(r.Match[2])
		if strings.HasPrefix(query, "$$") {
			return sqlFailure("[EXPECT_METRIC_VIEW_NOT_VIEW] %s is not a metric view.", name)
		}
		if query == "" {
			return sqlFailure("[PARSE_SYNTAX_ERROR] Syntax error at or near end of input.")
		}
		view := prior
		view.body = query
		// The fake does not derive columns from the query.
		view.columns = nil
		s.views[key] = view
		return testsql.Result{}
	}
	m := viewPatterns().metricBody.FindStringSubmatch(r.Match[2])
	if m == nil {
		return sqlFailure("[PARSE_SYNTAX_ERROR] Expected a $$-quoted metric view definition.")
	}
	def, err := parseMetricViewDefinition(m[1])
	if err != nil {
		return sqlFailure("[METRIC_VIEW_INVALID_VIEW_DEFINITION] %s", err)
	}
	priorComments := map[string]string{}
	for _, c := range prior.columns {
		priorComments[strings.ToLower(c.name)] = c.comment
	}
	for i, c := range def.columns {
		if !def.columnHasComment[i] {
			def.columns[i].comment = priorComments[strings.ToLower(c.name)]
		}
	}
	view := prior
	view.body = m[1]
	view.columns = def.columns
	if def.hasComment {
		view.comment = def.comment
	}
	s.views[key] = view
	return testsql.Result{}
}

// rename moves a view, with its body, comments, and properties, to a new name
// in the same schema.
func (s *viewStore) rename(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	from := parseViewName(r.Match[1])
	to := parseViewName(r.Match[2])
	view, ok := s.views[from]
	if !ok {
		return viewNotFound(r.Match[1])
	}
	if from[0] != to[0] || from[1] != to[1] {
		return sqlFailure("[CANNOT_RENAME_ACROSS_SCHEMA] Renaming a view across schemas is not allowed.")
	}
	if _, ok := s.views[to]; ok {
		return sqlFailureWithState("42P07", "[TABLE_OR_VIEW_ALREADY_EXISTS] Cannot rename view %s to %s because it already exists.", r.Match[1], r.Match[2])
	}
	delete(s.views, from)
	s.views[to] = view
	return testsql.Result{}
}

func (s *viewStore) setComment(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := parseViewName(r.Match[1])
	view, ok := s.views[key]
	if !ok {
		return viewNotFound(r.Match[1])
	}
	view.comment = commentValue(r.Match[2])
	s.views[key] = view
	return testsql.Result{}
}

// setColumnComment models the backend's handling of a cleared column comment:
// IS NULL clears the comment of an ordinary view column but leaves the comment
// of a metric view column in place, while IS with an empty string clears either.
func (s *viewStore) setColumnComment(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := parseViewName(r.Match[1])
	view, ok := s.views[key]
	if !ok {
		return viewNotFound(r.Match[1])
	}
	column := unquoteIdentifier(r.Match[2])
	i := slices.IndexFunc(view.columns, func(c storedColumn) bool { return strings.EqualFold(c.name, column) })
	if i < 0 {
		return sqlFailure("[UNRESOLVED_COLUMN.WITH_SUGGESTION] A column with name %s cannot be resolved.", r.Match[2])
	}
	if r.Match[3] == "NULL" && view.tableType == tableTypeMetricView {
		return testsql.Result{}
	}
	view.columns = slices.Clone(view.columns)
	view.columns[i].comment = commentValue(r.Match[3])
	s.views[key] = view
	return testsql.Result{}
}

// setProperties adds or changes properties of a view of either type in place.
// Like the backend, it accepts keys that the backend reserves.
func (s *viewStore) setProperties(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := parseViewName(r.Match[1])
	view, ok := s.views[key]
	if !ok {
		return viewNotFound(r.Match[1])
	}
	view.properties = maps.Clone(view.properties)
	if view.properties == nil {
		view.properties = map[string]string{}
	}
	maps.Copy(view.properties, parseViewProperties(r.Match[2]))
	s.views[key] = view
	return testsql.Result{}
}

// unsetProperties removes properties of a view of either type in place.
// Without IF EXISTS, a key that the view does not have is an error, and no
// property is removed.
func (s *viewStore) unsetProperties(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := parseViewName(r.Match[1])
	view, ok := s.views[key]
	if !ok {
		return viewNotFound(r.Match[1])
	}
	var keys []string
	for _, literal := range viewPatterns().literal.FindAllString(r.Match[3], -1) {
		keys = append(keys, unquoteStringLiteral(literal))
	}
	if r.Match[2] == "" {
		for _, k := range keys {
			if _, ok := view.properties[k]; !ok {
				return sqlFailure("[UNSET_NONEXISTENT_PROPERTIES] Attempted to unset non-existent properties [%s] in table %s.", k, r.Match[1])
			}
		}
	}
	view.properties = maps.Clone(view.properties)
	for _, k := range keys {
		delete(view.properties, k)
	}
	s.views[key] = view
	return testsql.Result{}
}

func (s *viewStore) drop(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := parseViewName(r.Match[2])
	if _, ok := s.views[key]; !ok {
		if r.Match[1] != "" {
			return testsql.Result{}
		}
		return viewNotFound(r.Match[2])
	}
	delete(s.views, key)
	return testsql.Result{}
}

// lookup returns the selected columns of information_schema.tables for the
// view. It returns no rows, rather than an error, for a missing view, as
// information_schema does. The string comparisons are case-sensitive, so only
// a lowercase catalog, schema, and name match. A catalog's information_schema
// lists only that catalog's objects, and the system catalog's lists the
// objects of every catalog. A parameter that the request does not bind, or a
// column that the fake does not model, is an error.
func (s *viewStore) lookup(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	columns := strings.Split(r.Match[1], ", ")
	for _, column := range columns {
		if !slices.Contains([]string{"table_type", "created", "created_by"}, column) {
			return sqlFailure("[UNRESOLVED_COLUMN] A column with name %s cannot be resolved.", column)
		}
	}
	params := map[string]string{}
	for _, p := range r.Parameters {
		params[p.Name] = p.Value
	}
	for _, name := range []string{"catalog", "schema", "name"} {
		if _, ok := params[name]; !ok {
			return sqlFailure("[UNBOUND_SQL_PARAMETER] Found the unbound parameter: %s.", name)
		}
	}
	key := viewKey{params["catalog"], params["schema"], params["name"]}
	if r.Match[2] != "system" && key[0] != strings.ToLower(unquoteIdentifier(r.Match[2])) {
		return testsql.Result{}
	}
	view, ok := s.views[key]
	if !ok {
		return testsql.Result{}
	}
	values := map[string]string{
		"table_type": view.tableType,
		"created":    view.createdTime.Format(viewCreatedLayout),
		"created_by": view.createdBy,
	}
	row := make([]string, len(columns))
	for i, column := range columns {
		row[i] = values[column]
	}
	return testsql.Result{Columns: columns, Rows: [][]string{row}}
}

type describeColumn struct {
	Name    string `json:"name"`
	Comment string `json:"comment,omitempty"`
}

type describeView struct {
	Type            string            `json:"type"`
	Comment         string            `json:"comment,omitempty"`
	ViewText        string            `json:"view_text"`
	Columns         []describeColumn  `json:"columns,omitempty"`
	SchemaMode      string            `json:"view_schema_mode,omitempty"`
	TableProperties map[string]string `json:"table_properties,omitempty"`
	CreatedTime     string            `json:"created_time"`
	CreatedBy       string            `json:"created_by"`
}

// describe reports a view's current metadata. An ordinary view reports its
// query verbatim and only the columns its header declares, because the fake
// does not run the query. For a metric view at version 1.1 or later, the
// backend serializes the parsed definition with the view's metadata, so
// view_text has its YAML escapes decoded, "fields" renamed to "dimensions",
// semiadditive: last filled in, and the current view and column comments in
// place of the body's. Earlier versions have no comment fields, so view_text
// is the stored body verbatim. A metric view reports the properties that the
// backend derives from its source alongside the ones that statements set.
func (s *viewStore) describe(_ viewCaller, r testsql.Request) testsql.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	view, ok := s.views[parseViewName(r.Match[1])]
	if !ok {
		return viewNotFound(r.Match[1])
	}
	d := describeView{
		Type:        view.tableType,
		Comment:     view.comment,
		ViewText:    view.body,
		CreatedTime: view.createdTime.Format(viewDescribeCreatedLayout),
		CreatedBy:   viewDescribeCreatedBy,
	}
	for _, c := range view.columns {
		d.Columns = append(d.Columns, describeColumn{Name: c.name, Comment: c.comment})
	}
	if view.tableType == tableTypeView {
		d.SchemaMode = view.schemaMode
		if d.SchemaMode == "" {
			d.SchemaMode = defaultViewSchemaMode
		}
		d.TableProperties = maps.Clone(view.properties)
	} else {
		text, err := describeMetricViewText(view)
		if err != nil {
			return sqlFailure("%s", err)
		}
		d.ViewText = text
		d.TableProperties = metricViewSystemProperties(view.body)
		maps.Copy(d.TableProperties, view.properties)
	}
	cell, err := json.Marshal(d)
	if err != nil {
		return sqlFailure("%s", err)
	}
	return testsql.Result{Columns: []string{"json_metadata"}, Rows: [][]string{{string(cell)}}}
}

func describeMetricViewText(view storedView) (string, error) {
	doc, root, err := parseMetricViewYAML(view.body)
	if err != nil {
		return "", err
	}
	if isOldMetricViewVersion(root) {
		return view.body, nil
	}
	setYAMLString(root, "comment", view.comment)
	for i, column := range metricViewNamedColumns(root) {
		setYAMLString(column, "comment", view.columns[i].comment)
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "fields" && yamlMappingValue(root, "dimensions") == nil {
			root.Content[i].Value = "dimensions"
		}
	}
	for _, key := range []string{"dimensions", "measures"} {
		for _, column := range yamlSequenceItems(yamlMappingValue(root, key)) {
			for _, item := range yamlSequenceItems(yamlMappingValue(column, "window")) {
				if item.Kind == yaml.MappingNode && yamlMappingValue(item, "semiadditive") == nil {
					setYAMLString(item, "semiadditive", "last")
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := yamlutil.Encode(&buf, doc); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// metricViewSystemProperties returns the metric_view.* properties that the
// backend sets on a metric view to describe its source.
func metricViewSystemProperties(body string) map[string]string {
	props := map[string]string{
		"metric_view.json_version": "1",
	}
	_, root, err := parseMetricViewYAML(body)
	if err != nil {
		return props
	}
	if source := yamlMappingValue(root, "source"); source != nil && source.Kind == yaml.ScalarNode {
		props["metric_view.from.type"] = "asset"
		if strings.ContainsAny(strings.TrimSpace(source.Value), " \t\n") {
			props["metric_view.from.type"] = "sql"
		}
		props["metric_view.from.name"] = source.Value
	}
	return props
}

// parseMetricViewYAML parses a metric view definition into a document whose
// root is a mapping, with every alias replaced by a copy of its target, as
// the backend reads it.
func parseMetricViewYAML(body string) (*yaml.Node, *yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		return nil, nil, err
	}
	expanded, err := expandYAMLAliases(&doc, map[*yaml.Node]bool{})
	if err != nil {
		return nil, nil, err
	}
	if len(expanded.Content) == 0 || expanded.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("expected a mapping")
	}
	return expanded, expanded.Content[0], nil
}

// expandYAMLAliases returns a copy of node with every alias replaced by a copy
// of its target, and without anchors. active holds the nodes being copied, to
// reject a cyclic alias.
func expandYAMLAliases(node *yaml.Node, active map[*yaml.Node]bool) (*yaml.Node, error) {
	if node.Kind == yaml.AliasNode {
		if active[node.Alias] {
			return nil, fmt.Errorf("cyclic alias %q", node.Value)
		}
		return expandYAMLAliases(node.Alias, active)
	}
	active[node] = true
	defer delete(active, node)
	c := *node
	c.Anchor = ""
	c.Content = nil
	for _, child := range node.Content {
		expanded, err := expandYAMLAliases(child, active)
		if err != nil {
			return nil, err
		}
		c.Content = append(c.Content, expanded)
	}
	return &c, nil
}

// isOldMetricViewVersion reports whether a definition has a version below
// 1.1, which has no comment fields.
func isOldMetricViewVersion(root *yaml.Node) bool {
	version := yamlMappingValue(root, "version")
	return version != nil && (version.Value == "0.1" || version.Value == "1.0")
}

// metricViewDefinition is what the fake reads from a metric view definition.
type metricViewDefinition struct {
	comment    string
	hasComment bool
	columns    []storedColumn
	// columnHasComment reports, per column, whether the definition sets the
	// comment key.
	columnHasComment []bool
}

// parseMetricViewDefinition checks the parts of a definition that the backend
// rejects and that the fake relies on: a mapping with a scalar version, and
// no comments below version 1.1. Any other version is accepted, so that tests
// can use versions the fake does not know. A null comment is the same as none.
func parseMetricViewDefinition(body string) (*metricViewDefinition, error) {
	_, root, err := parseMetricViewYAML(body)
	if err != nil {
		return nil, err
	}
	version := yamlMappingValue(root, "version")
	if version == nil || version.Kind != yaml.ScalarNode || isYAMLNull(version) {
		return nil, errors.New("unsupported version")
	}
	oldVersion := isOldMetricViewVersion(root)
	def := &metricViewDefinition{}
	if comment := yamlMappingValue(root, "comment"); comment != nil && !isYAMLNull(comment) {
		if oldVersion {
			return nil, errors.New("comment requires version 1.1 or later")
		}
		def.comment, def.hasComment = comment.Value, true
	}
	for _, column := range metricViewNamedColumns(root) {
		c := storedColumn{name: yamlMappingValue(column, "name").Value}
		comment := yamlMappingValue(column, "comment")
		hasComment := comment != nil && !isYAMLNull(comment)
		if hasComment {
			if oldVersion {
				return nil, errors.New("column comment requires version 1.1 or later")
			}
			c.comment = comment.Value
		}
		def.columns = append(def.columns, c)
		def.columnHasComment = append(def.columnHasComment, hasComment)
	}
	return def, nil
}

func isYAMLNull(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null"
}

// metricViewNamedColumns returns the named dimensions and measures of a
// definition, in order.
func metricViewNamedColumns(root *yaml.Node) []*yaml.Node {
	var out []*yaml.Node
	for _, key := range []string{"dimensions", "fields", "measures"} {
		for _, column := range yamlSequenceItems(yamlMappingValue(root, key)) {
			if name := yamlMappingValue(column, "name"); name != nil && name.Kind == yaml.ScalarNode {
				out = append(out, column)
			}
		}
	}
	return out
}

// yamlSequenceItems returns the items of a sequence, or nil for any other
// node.
func yamlSequenceItems(node *yaml.Node) []*yaml.Node {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}
	return node.Content
}

func yamlMappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// setYAMLString sets key in a mapping, or removes it when value is empty.
func setYAMLString(node *yaml.Node, key, value string) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			if value == "" {
				node.Content = slices.Delete(node.Content, i, i+2)
			} else {
				node.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
			}
			return
		}
	}
	if value != "" {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	}
}

// parseViewProperties decodes the contents of a TBLPROPERTIES list, or returns
// nil for an empty one.
func parseViewProperties(s string) map[string]string {
	var props map[string]string
	for _, m := range viewPatterns().property.FindAllStringSubmatch(s, -1) {
		if props == nil {
			props = map[string]string{}
		}
		props[unquoteStringLiteral(m[1])] = unquoteStringLiteral(m[2])
	}
	return props
}

// commentValue returns the comment that IS NULL or IS '<text>' sets, with ""
// for none.
func commentValue(s string) string {
	if s == "NULL" {
		return ""
	}
	return unquoteStringLiteral(s)
}

// unquoteStringLiteral decodes a single-quoted string literal, or returns ""
// for an empty match. Like the backend, it drops the backslash of an escape it
// does not know.
func unquoteStringLiteral(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	inner := s[1 : len(s)-1]
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c != '\\' || i+1 == len(inner) {
			b.WriteByte(c)
			continue
		}
		i++
		switch inner[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		default:
			b.WriteByte(inner[i])
		}
	}
	return b.String()
}

// parseViewName turns a quoted three-part name that matched viewFullName into
// a store key.
func parseViewName(s string) viewKey {
	m := viewPatterns().fullName.FindStringSubmatch(s)
	return viewKey{
		strings.ToLower(unquoteIdentifier(m[1])),
		strings.ToLower(unquoteIdentifier(m[2])),
		strings.ToLower(unquoteIdentifier(m[3])),
	}
}

// unquoteIdentifier strips the backticks of a quoted identifier and un-doubles
// the backticks inside.
func unquoteIdentifier(s string) string {
	return strings.ReplaceAll(s[1:len(s)-1], "``", "`")
}

func viewNotFound(name string) testsql.Result {
	return sqlFailureWithState("42P01", "[TABLE_OR_VIEW_NOT_FOUND] The table or view %s cannot be found.", name)
}

func sqlFailure(format string, args ...any) testsql.Result {
	return sqlFailureWithState("", format, args...)
}

func sqlFailureWithState(sqlState, format string, args ...any) testsql.Result {
	return testsql.Result{Error: &testsql.Error{
		Code:     sql.ServiceErrorCodeBadRequest,
		SQLState: sqlState,
		Message:  fmt.Sprintf(format, args...),
	}}
}
