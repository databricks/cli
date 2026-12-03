package main

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJoinKey(t *testing.T) {
	assert.Equal(
		t,
		"GET /api/2.0/permissions/cluster-policies/{}",
		joinKey("GET", "/api/2.0/permissions/cluster-policies/{cluster_policy_id}"),
	)
	assert.Equal(
		t,
		"PATCH /api/2.0/postgres/{=projects/*/branches/*}",
		joinKey("PATCH", "/api/2.0/postgres/{name=projects/*/branches/*}"),
	)
	assert.Equal(
		t,
		"POST /api/2.0/policies/clusters/create",
		joinKey("POST", "/api/2.0/policies/clusters/create"),
	)
}

// TestFlagBindingsFollowTemplate checks, for every command of the committed cli.json,
// that
// flagBindings returns the request fields that service.go.tmpl binds flags to.
func TestFlagBindingsFollowTemplate(t *testing.T) {
	doc, err := clijson.Parse(cliJSONPath)
	require.NoError(t, err)
	batch := fromContract(doc.Commands)
	require.NoError(t, batch.Resolve())

	tmpl := parseTemplate("service", "templates/service.go.tmpl")
	flagRE := regexp.MustCompile(`&(\w+Req(?:\.\w+)+|\w+Param), "([a-z0-9-]+)"`)
	checked := 0
	for _, s := range batch.Services {
		var sb strings.Builder
		err := tmpl.ExecuteTemplate(&sb, "service.go.tmpl", s)
		if errors.Is(err, ErrSkipThisFile) {
			continue
		}
		require.NoError(t, err)
		commands := strings.Split(sb.String(), "// start ")
		for _, m := range s.Methods {
			if slices.Contains(excludedMethods, m.KebabName()) {
				continue
			}
			i := slices.IndexFunc(
				commands,
				func(c string) bool {
					return strings.HasPrefix(c, m.KebabName()+" command")
				},
			)
			require.GreaterOrEqual(t, i, 0, "%s %s", s.Name, m.Name)
			var want []string
			for _, match := range flagRE.FindAllStringSubmatch(commands[i], -1) {
				want = append(want, match[1]+" --"+match[2])
			}
			var got []string
			for _, b := range flagBindings(m) {
				got = append(got, b.classic+" --"+b.flag)
			}
			assert.ElementsMatch(t, want, got, "%s %s", s.Name, m.Name)
			checked++
		}
	}
	assert.Positive(t, checked)
}

func testPlanner() *modularPlanner {
	str := func(goName string) *sdkgo.Field {
		return &sdkgo.Field{Go: goName, Pointer: true, Type: sdkgo.JSONTypeString}
	}
	doc := &climodDoc{
		Schemas: map[string]*sdkgo.Schema{
			"widgets/v1.CreateWidgetRequest": {Fields: map[string]*sdkgo.Field{
				"id":    str("Id"),
				"name":  str("Name"),
				"owner": str("Owner"),
				"size":  {Go: "Size", Pointer: true, Type: sdkgo.JSONTypeInteger},
				"kind": {
					Go:   "Kind",
					Type: sdkgo.JSONTypeString,
					Enum: "widgets/v1.Kind",
				},
				"jar": {
					Go:           "Lib.Jar",
					OneofVariant: "CreateWidgetRequest_Lib_Jar",
					Type:         sdkgo.JSONTypeString,
				},
				"expire_time": {
					Go:      "ExpireTime",
					Pointer: true,
					Type:    sdkgo.JSONTypeTimestamp,
				},
				"parts": {
					Go:    "Parts",
					Type:  sdkgo.JSONTypeArray,
					Items: sdkgo.JSONTypeObject,
					Ref:   "widgets/v1.Part",
				},
			}},
			"widgets/v1.Part": {
				Fields: map[string]*sdkgo.Field{"label": str("Label")},
			},
			"widgets/v1.Widget": {
				Fields: map[string]*sdkgo.Field{
					"id":   str("Id"),
					"name": str("Name"),
				},
			},
			"widgets/v1.ListWidgetsRequest": {Fields: map[string]*sdkgo.Field{}},
			"widgets/v1.ListWidgetsResponse": {
				Fields: map[string]*sdkgo.Field{
					"widgets": {
						Go:    "Widgets",
						Type:  sdkgo.JSONTypeArray,
						Items: sdkgo.JSONTypeObject,
						Ref:   "widgets/v1.Widget",
					},
				},
			},
		},
		Enums: map[string]*sdkgo.Enum{
			"widgets/v1.Kind": {
				Go:     "Kind",
				Values: []sdkgo.EnumValue{{Wire: "SMALL", Go: "Kind_Small"}},
			},
		},
		Methods: map[string]*climodMethod{
			"widgets/v1.CreateWidget": {
				JoinKey:      "POST /api/2.0/widgets/{}",
				Package:      "github.com/databricks/sdk-go/widgets/v1",
				Constructor:  "NewClient",
				Method:       "CreateWidget",
				Request:      "widgets/v1.CreateWidgetRequest",
				Response:     "widgets/v1.Widget",
				RequestJSON:  true,
				ResponseJSON: true,
			},
			"widgets/v1.ListWidgets": {
				JoinKey:      "GET /api/2.0/widgets",
				Package:      "github.com/databricks/sdk-go/widgets/v1",
				Constructor:  "NewClient",
				Method:       "ListWidgets",
				Request:      "widgets/v1.ListWidgetsRequest",
				Response:     "widgets/v1.ListWidgetsResponse",
				RequestJSON:  true,
				ResponseJSON: true,
			},
		},
	}
	classic := map[string]*clijson.SchemaJSON{
		"compute.CreateWidget": {Fields: map[string]*clijson.SchemaFieldJSON{
			"id":          {},
			"name":        {},
			"owner":       {},
			"size":        {},
			"kind":        {Ref: "compute.Kind"},
			"jar":         {},
			"expire_time": {},
			"parts":       {},
		}},
		"compute.Kind": {Enum: []string{"SMALL"}},
		"compute.Part": {
			Fields: map[string]*clijson.SchemaFieldJSON{"label": {}},
		},
		"compute.Widget": {
			Fields: map[string]*clijson.SchemaFieldJSON{"id": {}, "name": {}},
		},
		"compute.ListWidgetsResponse": {
			Fields: map[string]*clijson.SchemaFieldJSON{"widgets": {}},
		},
	}
	return newModularPlanner(doc, classic)
}

func testService() *ServiceJSON {
	return &ServiceJSON{Name: "Widgets", Package: &PackageRef{Name: "compute"}}
}

func createWidget() *MethodJSON {
	id := &FieldJSON{
		Name:     "id",
		Required: true,
		IsPath:   true,
		Entity:   &EntityJSON{IsString: true},
	}
	return &MethodJSON{
		Name: "Create", Verb: "POST", Path: "/api/2.0/widgets/{id}", CanUseJson: true,
		Request:  &EntityJSON{PascalName: "CreateWidget"},
		Response: &EntityJSON{PascalName: "Widget"},
		AllFields: []*FieldJSON{
			id,
			{Name: "name", Entity: &EntityJSON{IsString: true}},
			{
				Name:               "owner",
				Required:           true,
				IsRequestBodyField: true,
				Entity:             &EntityJSON{IsString: true},
			},
			{Name: "size", Entity: &EntityJSON{IsInt64: true}},
			{
				Name:   "kind",
				Entity: &EntityJSON{Enum: []*EnumEntryJSON{{Content: "SMALL"}}},
			},
			{Name: "jar", Entity: &EntityJSON{IsString: true}},
			{Name: "expire_time", Entity: &EntityJSON{IsTimestamp: true}},
			{Name: "parts", Entity: &EntityJSON{ArrayValue: &EntityJSON{IsObject: true}}},
		},
		RequiredPositionalArguments: []*FieldJSON{id},
	}
}

func listWidgets() *MethodJSON {
	return &MethodJSON{
		Name: "List", Verb: "GET", Path: "/api/2.0/widgets",
		Request:    &EntityJSON{PascalName: "ListWidgetsRequest"},
		Response:   &EntityJSON{PascalName: "ListWidgetsResponse"},
		Pagination: &PaginationJSON{},
	}
}

func TestPlanSetsEachFieldThroughTheMapping(t *testing.T) {
	s := testService()
	mod, reason := testPlanner().plan(s, createWidget(), newServiceImports(s))
	require.Empty(t, reason)

	assert.Equal(t, "widgets", mod.Group)
	assert.Equal(t, "widgets.NewClient", mod.Constructor)
	assert.Equal(t, "CreateWidget", mod.Method)
	assert.Equal(t, "widgets.CreateWidgetRequest", mod.Request)
	assert.Equal(t, "&createModularReq", mod.JSONTarget)
	assert.Equal(t, "widgets/v1.CreateWidgetRequest", mod.JSONSchema)
	assert.Equal(t, []string{
		"if createReq.Name != \"\" {\ncreateModularReq.Name = new(createReq.Name)\n}",
		"if createReq.Size != 0 {\ncreateModularReq.Size = new(int(createReq.Size))\n}",
		"if createReq.Kind != \"\" {\n" +
			"createModularReq.Kind = widgets.Kind(createReq.Kind)\n}",
		"if createReq.Jar != \"\" {\n" +
			"createModularReq.Lib = " +
			"&widgets.CreateWidgetRequest_Lib_Jar{Jar: createReq.Jar}\n}",
	}, mod.Flags)
	assert.Equal(t, []string{
		"if expireTimeParam != \"\" {\n" +
			"err = json.Unmarshal(" +
			"[]byte(fmt.Sprintf(\"\\\"%s\\\"\", expireTimeParam)), " +
			"&createModularReq.ExpireTime)\n" +
			"if err != nil {\n" +
			"return fmt.Errorf(\"invalid EXPIRE_TIME: %s\", expireTimeParam)\n}\n}",
	}, mod.Params)
	assert.Equal(t, []string{"createModularReq.Id = new(args[0])"}, mod.Args)
	assert.Equal(
		t,
		[]string{
			"if createModularReq.Owner == nil {\ncreateModularReq.Owner = new(\"\")\n}",
		},
		mod.Required,
	)
	assert.True(t, mod.HasResponse)
}

func TestPlanListsTheOnlyListFieldOfAResponse(t *testing.T) {
	s := testService()
	mod, reason := testPlanner().plan(s, listWidgets(), newServiceImports(s))
	require.Empty(t, reason)
	assert.Equal(t, "Widgets", mod.Items)
	assert.Equal(t, "widgets.Widget", mod.Item)
	assert.Empty(t, mod.Iterator)
}

func TestPlanUsesTheIterator(t *testing.T) {
	p := testPlanner()
	p.climod.Methods["widgets/v1.ListWidgets"].Pagination = &climodPagination{
		Iterator: "ListWidgetsIter",
		Item:     "widgets/v1.Widget",
	}
	s := testService()
	mod, reason := p.plan(s, listWidgets(), newServiceImports(s))
	require.Empty(t, reason)
	assert.Equal(t, "ListWidgetsIter", mod.Iterator)
	assert.Equal(t, "*widgets.Widget", mod.Item)
}

func TestPlanSkipsTheRequestBodyField(t *testing.T) {
	p := testPlanner()
	p.climod.Schemas["widgets/v1.CreateWidgetRequest"] = &sdkgo.Schema{
		Fields: map[string]*sdkgo.Field{
			"id": {Go: "Id", Pointer: true, Type: sdkgo.JSONTypeString},
			"widget": {
				Go:      "Widget",
				Pointer: true,
				Type:    sdkgo.JSONTypeObject,
				Ref:     "widgets/v1.Widget",
			},
		},
	}
	p.classic["compute.Widget"].Fields["name"] = &clijson.SchemaFieldJSON{}
	id := &FieldJSON{
		Name:     "id",
		Required: true,
		IsPath:   true,
		Entity:   &EntityJSON{IsString: true},
	}
	widget := &FieldJSON{
		Name:               "widget",
		Required:           true,
		IsRequestBodyField: true,
		Entity:             &EntityJSON{PascalName: "Widget", IsObject: true},
	}
	m := &MethodJSON{
		Name:             "Create",
		Verb:             "POST",
		Path:             "/api/2.0/widgets/{id}",
		CanUseJson:       true,
		Request:          &EntityJSON{PascalName: "CreateWidget"},
		RequestBodyField: widget,
		Response:         &EntityJSON{PascalName: "Widget"},
		AllFields: []*FieldJSON{
			id,
			widget,
			{
				Name:               "name",
				Required:           true,
				IsRequestBodyField: true,
				Entity:             &EntityJSON{IsString: true},
			},
		},
		RequiredPositionalArguments: []*FieldJSON{id},
	}
	s := testService()
	mod, reason := p.plan(s, m, newServiceImports(s))
	require.Empty(t, reason)
	assert.Equal(t, "createModularReq.Widget = &widgets.Widget{}", mod.Setup)
	assert.Equal(t, "createModularReq.Widget", mod.JSONTarget)
	assert.Equal(t, "widgets/v1.Widget", mod.JSONSchema)
	assert.Equal(t, []string{
		"if createModularReq.Widget.Name == nil {\n" +
			"createModularReq.Widget.Name = new(\"\")\n}",
	}, mod.Required)
}

func TestPlanReasons(t *testing.T) {
	cases := []struct {
		name    string
		change  func(*modularPlanner, *MethodJSON)
		list    bool
		classic classicOnly
	}{
		{
			name:    "no verb",
			change:  func(_ *modularPlanner, m *MethodJSON) { m.Verb = "" },
			classic: "cli.json gives no HTTP verb for /api/2.0/widgets/{id}",
		},
		{
			name: "no sdk-go method",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Path = "/api/2.0/gadgets/{id}"
			},
			classic: "no sdk-go method for POST /api/2.0/gadgets/{}",
		},
		{
			name:   "a waiter",
			change: func(_ *modularPlanner, m *MethodJSON) { m.Wait = &WaitJSON{} },
			classic: "the command waits for a state, " +
				"which the modular path doesn't do yet",
		},
		{
			name: "a request field that sdk-go lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.classic["compute.CreateWidget"].Fields
				fields["color"] = &clijson.SchemaFieldJSON{}
			},
			classic: "request field color " +
				"isn't in sdk-go's widgets/v1.CreateWidgetRequest",
		},
		{
			name: "a field of a list item that sdk-go lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.classic["compute.Part"].Fields["weight"] = &clijson.SchemaFieldJSON{}
			},
			classic: "request field parts[*].weight isn't in sdk-go's widgets/v1.Part",
		},
		{
			name: "a response field that sdk-go lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.classic["compute.Widget"].Fields["state"] = &clijson.SchemaFieldJSON{}
			},
			classic: "response field state isn't in sdk-go's widgets/v1.Widget",
		},
		{
			name: "a flag of another type",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["size"].Type = sdkgo.JSONTypeString
			},
			classic: "request field size has type integer in the classic SDK " +
				"and string in sdk-go",
		},
		{
			name: "a list without an iterator or a single list field",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.ListWidgetsResponse"].Fields
				fields["next_page_token"] = &sdkgo.Field{
					Go:      "NextPageToken",
					Pointer: true,
					Type:    sdkgo.JSONTypeString,
				}
				classicFields := p.classic["compute.ListWidgetsResponse"].Fields
				classicFields["next_page_token"] = &clijson.SchemaFieldJSON{}
			},
			list: true,
			classic: "the classic SDK lists every page, " +
				"and sdk-go's method has no iterator",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := testPlanner()
			m := createWidget()
			if c.list {
				m = listWidgets()
			}
			c.change(p, m)
			s := testService()
			mod, reason := p.plan(s, m, newServiceImports(s))
			assert.Nil(t, mod)
			assert.Equal(t, c.classic, reason)
		})
	}
}

func TestCommandGroup(t *testing.T) {
	settings := &ServiceJSON{Name: "Settings"}
	accountSettings := &ServiceJSON{Name: "AccountSettings", IsAccounts: true}
	cases := []struct {
		name    string
		service *ServiceJSON
		want    string
	}{
		{
			name:    "workspace service",
			service: &ServiceJSON{Name: "ClusterPolicies"},
			want:    "cluster-policies",
		},
		{
			name:    "account service",
			service: &ServiceJSON{Name: "AccountGroups", IsAccounts: true},
			want:    "account groups",
		},
		{
			name:    "workspace subservice",
			service: &ServiceJSON{Name: "DefaultNamespace", ParentService: settings},
			want:    "settings default-namespace",
		},
		{
			name: "account subservice",
			service: &ServiceJSON{
				Name:          "CspEnablementAccount",
				ParentService: accountSettings,
			},
			want: "account settings csp-enablement-account",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.service.commandGroup())
		})
	}
}
