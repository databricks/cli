package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func (s *FakeWorkspace) TablesCreate(req Request) Response {
	defer s.LockUnlock()()

	var createRequest catalog.CreateTableRequest
	if err := json.Unmarshal(req.Body, &createRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	fullName := createRequest.CatalogName + "." + createRequest.SchemaName + "." + createRequest.Name
	if _, exists := s.Tables[strings.ToLower(fullName)]; exists {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]string{
				"error_code": "TABLE_ALREADY_EXISTS",
				"message":    fmt.Sprintf("Table '%s' already exists", fullName),
			},
		}
	}

	table := catalog.TableInfo{
		Name:             createRequest.Name,
		CatalogName:      createRequest.CatalogName,
		SchemaName:       createRequest.SchemaName,
		FullName:         fullName,
		TableType:        createRequest.TableType,
		DataSourceFormat: createRequest.DataSourceFormat,
		StorageLocation:  createRequest.StorageLocation,
		Columns:          createRequest.Columns,
		Properties:       createRequest.Properties,
		TableId:          nextUUID(),
		MetastoreId:      TestMetastore.MetastoreId,
		Owner:            s.CurrentUser().UserName,
		CreatedAt:        nowMilli(),
		CreatedBy:        s.CurrentUser().UserName,
		UpdatedBy:        s.CurrentUser().UserName,
	}
	table.UpdatedAt = table.CreatedAt

	s.Tables[strings.ToLower(fullName)] = table
	return Response{Body: table}
}

// TablesGet returns the table that TablesCreate stored, which UC finds by any case of its
// name. For another three-part name it makes up a table with only its names, since tests
// of quality monitors and other table-backed resources don't create the table first.
func (s *FakeWorkspace) TablesGet(fullName string) Response {
	defer s.LockUnlock()()

	if table, ok := s.Tables[strings.ToLower(fullName)]; ok {
		return Response{Body: table}
	}
	parts := strings.Split(fullName, ".")
	if len(parts) != 3 {
		return Response{StatusCode: 400, Body: "Invalid table name"}
	}
	return Response{
		Body: catalog.TableInfo{
			CatalogName: parts[0],
			SchemaName:  parts[1],
			Name:        parts[2],
			FullName:    fullName,
		},
	}
}

func (s *FakeWorkspace) TablesList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	page, nextPageToken, invalid := pageUC(req, s.Tables, func(table catalog.TableInfo) bool {
		return inUCSchema(table.CatalogName, table.SchemaName, query.Get("catalog_name"), query.Get("schema_name"))
	})
	if invalid != nil {
		return *invalid
	}
	for i := range page {
		if query.Get("omit_columns") == "true" {
			page[i].Columns = nil
		}
		if query.Get("omit_properties") == "true" {
			page[i].Properties = nil
		}
		if query.Get("omit_username") == "true" {
			page[i].Owner = ""
			page[i].CreatedBy = ""
			page[i].UpdatedBy = ""
		}
	}
	return Response{Body: catalog.ListTablesResponse{Tables: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) TableSummariesList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	schemaPattern := sqlLikePattern(query.Get("schema_name_pattern"))
	tablePattern := sqlLikePattern(query.Get("table_name_pattern"))
	page, nextPageToken, invalid := pageUC(req, s.Tables, func(table catalog.TableInfo) bool {
		return strings.EqualFold(table.CatalogName, query.Get("catalog_name")) &&
			schemaPattern.MatchString(table.SchemaName) && tablePattern.MatchString(table.Name)
	})
	if invalid != nil {
		return *invalid
	}

	summaries := make([]catalog.TableSummary, 0, len(page))
	for _, table := range page {
		summaries = append(summaries, catalog.TableSummary{FullName: table.FullName, TableType: table.TableType})
	}
	return Response{Body: catalog.ListTableSummariesResponse{Tables: summaries, NextPageToken: nextPageToken}}
}

// sqlLikePattern matches what the SQL LIKE pattern matches, where % stands for any
// characters, _ for one and a backslash makes the character after it literal. It
// ignores case, as UC names do. An empty pattern matches every name, as the API's does.
func sqlLikePattern(pattern string) *regexp.Regexp {
	if pattern == "" {
		pattern = "%"
	}
	var expr strings.Builder
	escaped := false
	for _, r := range pattern {
		switch {
		case escaped:
			expr.WriteString(regexp.QuoteMeta(string(r)))
			escaped = false
		case r == '\\':
			escaped = true
		case r == '%':
			expr.WriteString(".*")
		case r == '_':
			expr.WriteString(".")
		default:
			expr.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	return regexp.MustCompile("(?i)^" + expr.String() + "$")
}
