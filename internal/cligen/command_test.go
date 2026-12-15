package main

import (
	"go/token"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHasCommand(t *testing.T) {
	testCases := []struct {
		name string
		want bool
	}{
		{
			name: "Get",
			want: true,
		},
		{
			name: "PutSecret",
		},
		{
			name: "UploadFile",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, (&MethodJSON{Name: tc.name}).HasCommand())
		})
	}
}

func TestHasJSONFlag(t *testing.T) {
	testCases := []struct {
		name   string
		method *MethodJSON
		want   bool
	}{
		{
			name:   "a method that can use JSON",
			method: &MethodJSON{Name: "Create", CanUseJson: true, Request: &EntityJSON{}},
			want:   true,
		},
		{
			name:   "a method that can't use JSON",
			method: &MethodJSON{Name: "Create", Request: &EntityJSON{}},
		},
		{
			name:   "a method without a request",
			method: &MethodJSON{Name: "Create", CanUseJson: true},
		},
		{
			name:   "http-request",
			method: &MethodJSON{Name: "HttpRequest", CanUseJson: true, Request: &EntityJSON{}},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.method.HasJSONFlag())
		})
	}
}

func TestHasNamePrompt(t *testing.T) {
	testCases := []struct {
		name    string
		service string
		change  func(*ServiceJSON, *MethodJSON)
		want    bool
	}{
		{
			name: "one positional argument and a list of names",
			want: true,
		},
		{
			name:    "a command left out of name prompts",
			service: "StorageCredentials",
		},
		{
			name:   "a create command",
			change: func(_ *ServiceJSON, m *MethodJSON) { m.IsCrudCreate = true },
		},
		{
			name: "two positional arguments",
			change: func(_ *ServiceJSON, m *MethodJSON) {
				m.RequiredPositionalArguments = append(m.RequiredPositionalArguments, idField())
			},
		},
		{
			name: "two required fields",
			change: func(_ *ServiceJSON, m *MethodJSON) {
				m.Request.RequiredFields = append(m.Request.RequiredFields, idField())
			},
		},
		{
			name: "the required fields of the request body field's message",
			change: func(_ *ServiceJSON, m *MethodJSON) {
				m.Request.RequiredFields = append(m.Request.RequiredFields, idField())
				m.RequestBodyField = &FieldJSON{
					Name:   "widget",
					Entity: &EntityJSON{RequiredFields: []*FieldJSON{idField()}},
				}
			},
			want: true,
		},
		{
			name:   "a service without a list of names",
			change: func(s *ServiceJSON, _ *MethodJSON) { s.List.NamedIdMap = nil },
		},
		{
			name:   "the list command",
			change: func(_ *ServiceJSON, m *MethodJSON) { m.Name = "List" },
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			m := getWidget()
			s := testService(listWidgets(), m)
			if tc.service != "" {
				s.Name = tc.service
			}
			if tc.change != nil {
				tc.change(s, m)
			}
			assert.Equal(t, tc.want, s.HasNamePrompt(m))
		})
	}
}

// byName makes the argument of command m the item's name, as the argument of workspace
// delete is the path of an object.
func byName(_ *ServiceJSON, m *MethodJSON) {
	m.RequiredPositionalArguments[0].Name = "name"
}

func TestPromptFillsName(t *testing.T) {
	testCases := []struct {
		name     string
		idGoType string
		change   func(*ServiceJSON, *MethodJSON)
		want     bool
	}{
		{
			name:     "a string argument named as the name field, with an int64 id",
			idGoType: "int64",
			change:   byName,
			want:     true,
		},
		{
			name:     "an argument named as the id field",
			idGoType: "int64",
		},
		{
			name:     "a string id, as the full_name of a function",
			idGoType: "string",
			change:   byName,
		},
		{
			name:   "an id that the planner can't read",
			change: byName,
		},
		{
			name:     "a name in a message of the item",
			idGoType: "int64",
			change: func(s *ServiceJSON, m *MethodJSON) {
				byName(s, m)
				s.List.NamedIDFields.NamePath = []string{"settings", "name"}
			},
		},
		{
			name:     "an int64 argument",
			idGoType: "int64",
			change: func(s *ServiceJSON, m *MethodJSON) {
				byName(s, m)
				m.RequiredPositionalArguments[0].Entity = &EntityJSON{IsInt64: true}
			},
		},
		{
			name:     "a command without a name prompt",
			idGoType: "int64",
			change: func(s *ServiceJSON, m *MethodJSON) {
				byName(s, m)
				m.IsCrudCreate = true
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			m := getWidget()
			s := testService(listWidgets(), m)
			s.List.IDGoType = tc.idGoType
			if tc.change != nil {
				tc.change(s, m)
			}
			assert.Equal(t, tc.want, s.PromptFillsName(m))
		})
	}
}

// flagSummary is the part of a FieldFlag that a test compares, with the field's name.
type flagSummary struct {
	field  string
	name   string
	todo   string
	param  bool
	hidden bool
	usage  string
}

func summarizeFlags(flags []FieldFlag) []flagSummary {
	var out []flagSummary
	for _, f := range flags {
		out = append(out, flagSummary{
			field:  f.Field.Name,
			name:   f.Name,
			todo:   f.Todo,
			param:  f.Param,
			hidden: f.Hidden,
			usage:  f.Usage,
		})
	}
	return out
}

func optional(name string, e *EntityJSON) *FieldJSON {
	return &FieldJSON{Name: name, Entity: e}
}

func TestFieldFlags(t *testing.T) {
	body := optional("widget", &EntityJSON{IsObject: true})
	computed := optional("etag", &EntityJSON{IsString: true})
	computed.IsComputed = true
	outputOnly := optional("state", &EntityJSON{IsString: true})
	outputOnly.IsOutputOnly = true
	m := &MethodJSON{
		Name:             "Update",
		Request:          &EntityJSON{PascalName: "UpdateWidget"},
		RequestBodyField: body,
		AllFields: []*FieldJSON{
			idField(),
			body,
			optional("name", &EntityJSON{IsString: true}),
			optional("spec", &EntityJSON{IsObject: true}),
			optional("extra", &EntityJSON{IsAny: true}),
			optional("tags", &EntityJSON{ArrayValue: &EntityJSON{IsString: true}}),
			optional("labels", &EntityJSON{MapValue: &EntityJSON{IsString: true}}),
			computed,
			outputOnly,
			optional("kind", &EntityJSON{Enum: []*EnumEntryJSON{{Content: "SMALL"}}}),
			optional("expire_time", &EntityJSON{IsTimestamp: true}),
			optional("ttl", &EntityJSON{IsDuration: true}),
			optional("update_mask", &EntityJSON{IsFieldMask: true}),
		},
	}
	assert.Equal(t, []flagSummary{
		{
			field: "name",
			name:  "name",
		},
		{
			field: "spec",
			todo:  "complex arg",
		},
		{
			field: "extra",
			todo:  "any",
		},
		{
			field: "tags",
			todo:  "array",
		},
		{
			field: "labels",
			todo:  "map via StringToStringVar",
		},
		{
			field: "kind",
			name:  "kind",
		},
		{
			field: "expire_time",
			name:  "expire-time",
			param: true,
		},
		{
			field: "ttl",
			name:  "ttl",
			param: true,
		},
		{
			field: "update_mask",
			name:  "update-mask",
			param: true,
		},
	}, summarizeFlags(m.FieldFlags()))
}

func TestFieldFlagsNeedARequestWithFlags(t *testing.T) {
	name := optional("name", &EntityJSON{IsString: true})
	assert.Nil(t, (&MethodJSON{AllFields: []*FieldJSON{name}}).FieldFlags())
	jsonOnly := &MethodJSON{
		Request:    &EntityJSON{},
		IsJsonOnly: true,
		AllFields:  []*FieldJSON{name},
	}
	assert.Nil(t, jsonOnly.FieldFlags())
}

func paginatedList(path string, pg *PaginationJSON, fields ...*FieldJSON) *MethodJSON {
	return &MethodJSON{
		Name:       "List",
		Path:       path,
		Request:    &EntityJSON{PascalName: "ListWidgetsRequest"},
		Pagination: pg,
		AllFields:  fields,
	}
}

func TestFieldFlagsOfAPaginatedMethod(t *testing.T) {
	token := optional("page_token", &EntityJSON{IsString: true})
	offset := optional("offset", &EntityJSON{IsInt: true})
	maxResults := optional("max_results", &EntityJSON{IsInt: true})
	limit := optional("limit", &EntityJSON{IsInt: true})
	pg := &PaginationJSON{
		Token:      &TokenJSON{PollField: token},
		Offset:     offset,
		MaxResults: maxResults,
	}
	m := paginatedList("/api/2.0/widgets", pg, token, offset, maxResults, limit,
		optional("name", &EntityJSON{IsString: true}))
	assert.Equal(t, []flagSummary{
		{
			field:  "limit",
			name:   "page-size",
			hidden: true,
		},
		{
			field: "name",
			name:  "name",
		},
	}, summarizeFlags(m.FieldFlags()))

	m.AllFields = append(m.AllFields, optional("page_size", &EntityJSON{IsInt: true}))
	assert.Equal(t, []flagSummary{
		{
			field: "name",
			name:  "name",
		},
		{
			field: "page_size",
			name:  "page-size",
		},
	}, summarizeFlags(m.FieldFlags()))
}

func TestPaginationFlags(t *testing.T) {
	token := optional("page_token", &EntityJSON{IsString: true})
	offset := optional("offset", &EntityJSON{IsInt: true})
	pageSize := optional("page_size", &EntityJSON{IsInt: true})
	maxResults := optional("max_results", &EntityJSON{IsInt: true})
	m := paginatedList("/api/2.0/widgets", &PaginationJSON{
		Token:      &TokenJSON{PollField: token},
		Offset:     offset,
		Limit:      pageSize,
		MaxResults: maxResults,
	})
	assert.Equal(t, []flagSummary{
		{
			field:  "page_token",
			name:   "page-token",
			hidden: true,
			usage:  "Pagination token.",
		},
		{
			field:  "offset",
			name:   "offset",
			hidden: true,
		},
		{
			field:  "page_size",
			name:   "page-size",
			hidden: true,
			usage:  "Number of results per API page.",
		},
		{
			field:  "max_results",
			name:   "max-results",
			hidden: true,
		},
	}, summarizeFlags(m.PaginationFlags()))
}

func TestPaginationFlagsLeaveLimitToTheResultCap(t *testing.T) {
	m := paginatedList("/api/2.0/widgets", &PaginationJSON{
		Limit: optional("limit", &EntityJSON{IsInt: true}),
	})
	assert.Empty(t, m.PaginationFlags())
}

func TestPaginationFlagsNeedPagination(t *testing.T) {
	assert.Nil(t, getWidget().PaginationFlags())
}

func TestFlagsOfClusterEvents(t *testing.T) {
	token := optional("page_token", &EntityJSON{IsString: true})
	m := paginatedList(
		clusterEvents,
		&PaginationJSON{Token: &TokenJSON{PollField: token}},
		optional("limit", &EntityJSON{IsInt64: true}),
		optional("offset", &EntityJSON{IsInt64: true}),
		token,
	)
	assert.Equal(t, []flagSummary{
		{
			field: "page_token",
			name:  "page-token",
		},
	}, summarizeFlags(m.FieldFlags()))
	assert.Equal(t, []flagSummary{
		{
			field:  "offset",
			name:   "offset",
			hidden: true,
		},
	}, summarizeFlags(m.PaginationFlags()))
}

func TestHookedMethods(t *testing.T) {
	src := `package widgets

// getOverrides = append(getOverrides, inAComment)

func init() {
	listOverrides = append(listOverrides, listOverride)
	cmdOverrides = append(cmdOverrides, cmdOverride)
	func() {
		createOverrides = append(createOverrides, createOverride)
	}()
	deleteOverrides := append(deleteOverrides, deleteOverride)
	updateOverrides = nil
}
`
	file := filepath.Join(t.TempDir(), "overrides.go")
	require.NoError(t, os.WriteFile(file, []byte(src), 0o644))
	got, err := hookedMethods(token.NewFileSet(), file)
	require.NoError(t, err)
	assert.Equal(t, []string{"list", "create"}, got)
}
