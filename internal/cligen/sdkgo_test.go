package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJoinKey(t *testing.T) {
	assert.Equal(t, "GET /api/2.0/permissions/cluster-policies/{}",
		joinKey("GET", "/api/2.0/permissions/cluster-policies/{cluster_policy_id}"))
	assert.Equal(t, "PATCH /api/2.0/postgres/{=projects/*/branches/*}",
		joinKey("PATCH", "/api/2.0/postgres/{name=projects/*/branches/*}"))
	assert.Equal(t, "POST /api/2.0/policies/clusters/create",
		joinKey("POST", "/api/2.0/policies/clusters/create"))
}

func TestCommandGroup(t *testing.T) {
	settings := &ServiceJSON{Name: "Settings"}
	accountSettings := &ServiceJSON{Name: "AccountSettings", IsAccounts: true}
	testCases := []struct {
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
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.service.commandGroup())
		})
	}
}

func str(goName string) *sdkgo.Field {
	return &sdkgo.Field{Go: goName, Pointer: true, Type: sdkgo.JSONTypeString}
}

func int64Field(goName string) *sdkgo.Field {
	return &sdkgo.Field{Go: goName, Pointer: true, Type: sdkgo.JSONTypeInteger, Int64: true}
}

// testPlanner returns a planner over a widgets API, whose classic schemas are in compute.
func testPlanner() *modularPlanner {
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
			"widgets/v1.Widget": {Fields: map[string]*sdkgo.Field{
				"id":   str("Id"),
				"name": str("Name"),
			}},
			"widgets/v1.ListWidgetsRequest": {Fields: map[string]*sdkgo.Field{}},
			"widgets/v1.ListWidgetsResponse": {Fields: map[string]*sdkgo.Field{
				"widgets": {
					Go:    "Widgets",
					Type:  sdkgo.JSONTypeArray,
					Items: sdkgo.JSONTypeObject,
					Ref:   "widgets/v1.Widget",
				},
			}},
			"widgets/v1.GetWidgetRequest": {
				Fields: map[string]*sdkgo.Field{"id": str("Id")},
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
				PathParams:   []string{"id"},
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
			"widgets/v1.GetWidget": {
				JoinKey:      "GET /api/2.0/widgets/{}",
				PathParams:   []string{"id"},
				Package:      "github.com/databricks/sdk-go/widgets/v1",
				Constructor:  "NewClient",
				Method:       "GetWidget",
				Request:      "widgets/v1.GetWidgetRequest",
				Response:     "widgets/v1.Widget",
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
			"expire_time": {},
			"parts":       {ItemsRef: "compute.Part"},
		}},
		"compute.Kind": {Enum: []string{"SMALL"}},
		"compute.Part": {Fields: map[string]*clijson.SchemaFieldJSON{"label": {}}},
		"compute.Widget": {Fields: map[string]*clijson.SchemaFieldJSON{
			"id":   {},
			"name": {},
		}},
		"compute.ListWidgetsResponse": {Fields: map[string]*clijson.SchemaFieldJSON{
			"widgets": {ItemsRef: "compute.Widget"},
		}},
	}
	return newModularPlanner(doc, classic, nil)
}

func testService(methods ...*MethodJSON) *ServiceJSON {
	return &ServiceJSON{
		Name:    "Widgets",
		Package: &PackageRef{Name: "compute"},
		List: &ServiceListRefJSON{
			NamedIdMap: &NamedIdMapJSON{PascalName: "WidgetNameToIdMap"},
			NamedIDFields: &NamedIDFieldsJSON{
				NamePath: []string{"name"},
				IDPath:   []string{"id"},
			},
			Request: &PascalRef{PascalName: "ListWidgetsRequest"},
		},
		Methods: methods,
	}
}

func idField() *FieldJSON {
	return &FieldJSON{
		Name:     "id",
		Required: true,
		IsPath:   true,
		Entity:   &EntityJSON{IsString: true},
	}
}

func createWidget() *MethodJSON {
	id := idField()
	return &MethodJSON{
		Name:         "Create",
		Verb:         "POST",
		Path:         "/api/2.0/widgets/{id}",
		CanUseJson:   true,
		IsCrudCreate: true,
		Request:      &EntityJSON{PascalName: "CreateWidget"},
		Response:     &EntityJSON{PascalName: "Widget"},
		AllFields: []*FieldJSON{
			id,
			{Name: "name", Entity: &EntityJSON{IsString: true}},
			{
				Name:               "owner",
				Required:           true,
				IsRequestBodyField: true,
				Entity:             &EntityJSON{IsString: true},
			},
			{Name: "size", Entity: &EntityJSON{IsInt: true}},
			{
				Name: "kind",
				Entity: &EntityJSON{
					PascalName: "Kind",
					Enum:       []*EnumEntryJSON{{Content: "SMALL"}},
				},
			},
			{Name: "expire_time", Entity: &EntityJSON{IsTimestamp: true}},
			{Name: "parts", Entity: &EntityJSON{ArrayValue: &EntityJSON{IsObject: true}}},
		},
		RequiredPositionalArguments:    []*FieldJSON{id},
		HasRequiredPositionalArguments: true,
	}
}

func fieldNamed(m *MethodJSON, name string) *FieldJSON {
	i := slices.IndexFunc(m.AllFields, func(f *FieldJSON) bool { return f.Name == name })
	return m.AllFields[i]
}

// positionalKind makes the kind field of createWidget a required positional argument.
func positionalKind(m *MethodJSON) {
	kind := fieldNamed(m, "kind")
	kind.Required = true
	m.RequiredPositionalArguments = append(m.RequiredPositionalArguments, kind)
}

// positionalSize makes the size field of createWidget a required positional argument and
// returns it.
func positionalSize(m *MethodJSON) *FieldJSON {
	size := fieldNamed(m, "size")
	size.Required = true
	m.RequiredPositionalArguments = append(m.RequiredPositionalArguments, size)
	return size
}

// int64Size makes sdk-go hold the size field of createWidget, which cli_v1 holds in an
// int, in an int64, and returns sdk-go's field.
func int64Size(p *modularPlanner) *sdkgo.Field {
	size := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["size"]
	size.Int64 = true
	return size
}

// unscannableArgs gives createWidget two more required positional arguments of its
// request body, the message spec and the list of strings labels, which both SDKs hold.
func unscannableArgs(p *modularPlanner, m *MethodJSON) {
	spec := &FieldJSON{
		Name:               "spec",
		Required:           true,
		IsRequestBodyField: true,
		Entity:             &EntityJSON{PascalName: "Part", IsObject: true},
	}
	labels := &FieldJSON{
		Name:               "labels",
		Required:           true,
		IsRequestBodyField: true,
		Entity:             &EntityJSON{ArrayValue: &EntityJSON{IsString: true}},
	}
	m.AllFields = append(m.AllFields, spec, labels)
	m.RequiredPositionalArguments = append(m.RequiredPositionalArguments, spec, labels)

	classicFields := p.classic["compute.CreateWidget"].Fields
	classicFields["spec"] = &clijson.SchemaFieldJSON{Ref: "compute.Part"}
	classicFields["labels"] = &clijson.SchemaFieldJSON{}
	fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
	fields["spec"] = &sdkgo.Field{
		Go:      "Spec",
		Pointer: true,
		Type:    sdkgo.JSONTypeObject,
		Ref:     "widgets/v1.Part",
	}
	fields["labels"] = &sdkgo.Field{
		Go:    "Labels",
		Type:  sdkgo.JSONTypeArray,
		Items: sdkgo.JSONTypeString,
	}
}

func listWidgets() *MethodJSON {
	return &MethodJSON{
		Name:       "List",
		Verb:       "GET",
		Path:       "/api/2.0/widgets",
		Request:    &EntityJSON{PascalName: "ListWidgetsRequest"},
		Response:   &EntityJSON{PascalName: "ListWidgetsResponse"},
		Pagination: &PaginationJSON{},
	}
}

func getWidget() *MethodJSON {
	id := idField()
	return &MethodJSON{
		Name: "Get",
		Verb: "GET",
		Path: "/api/2.0/widgets/{id}",
		Request: &EntityJSON{
			PascalName:     "GetWidgetRequest",
			RequiredFields: []*FieldJSON{id},
		},
		Response:                       &EntityJSON{PascalName: "Widget"},
		AllFields:                      []*FieldJSON{id},
		RequiredPositionalArguments:    []*FieldJSON{id},
		HasRequiredPositionalArguments: true,
	}
}

func TestPlanBindsEachInput(t *testing.T) {
	p := testPlanner()
	plan, reason := p.plan(testService(), createWidgetWithoutTimestamp())
	require.Empty(t, reason)

	assert.Equal(t, "widgets", plan.Group)
	assert.Equal(t, "CreateWidget", plan.Method.Method)
	assert.Nil(t, plan.Body)
	assert.Equal(t, jsonView{
		Climod:  "widgets/v1.CreateWidgetRequest",
		Classic: "compute.CreateWidget",
	}, plan.JSONRoot)

	type flag struct {
		name, goField, goType string
		kind                  FlagKind
	}
	var flags []flag
	for _, f := range plan.Flags {
		flags = append(flags, flag{f.Name, f.Climod.Go, f.GoType, f.Kind})
	}
	require.Equal(t, []flag{
		{"name", "Name", "string", FlagPtr},
		{"size", "Size", "int", FlagPtr},
		{"kind", "Kind", "widgets/v1.Kind", FlagEnum},
	}, flags)
	assert.Equal(t, "Kind", plan.Flags[2].EnumType)
	assert.Equal(t, []string{"SMALL"}, plan.Flags[2].EnumValues)

	require.Len(t, plan.Args, 1)
	assert.Equal(t, "Id", plan.Args[0].Climod.Go)
	assert.Equal(t, "string", plan.Args[0].GoType)

	require.Len(t, plan.Required, 1)
	assert.Equal(t, "Owner", plan.Required[0].Climod.Go)
	assert.Equal(t, "string", plan.Required[0].GoType)
	assert.Nil(t, plan.List)
	assert.Nil(t, plan.Prompt)
}

// withBase64Fields gives m, a create command of p, the flag --etag and the positional
// argument script on string fields of the classic SDK that sdk-go holds as bytes, with a
// decoder for each.
func withBase64Fields(p *modularPlanner, m *MethodJSON) {
	fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
	fields["etag"] = &sdkgo.Field{Go: "Etag", Type: sdkgo.JSONTypeBytes}
	fields["script"] = &sdkgo.Field{Go: "Script", Type: sdkgo.JSONTypeBytes}
	classicFields := p.classic["compute.CreateWidget"].Fields
	classicFields["etag"] = &clijson.SchemaFieldJSON{}
	classicFields["script"] = &clijson.SchemaFieldJSON{}
	p.base64Decoders = map[string]string{
		"widgets/v1.CreateWidgetRequest.etag":   "DecodeBase64OrBase64URL",
		"widgets/v1.CreateWidgetRequest.script": "DecodeJacksonBase64",
	}
	script := &FieldJSON{
		Name:               "script",
		Required:           true,
		IsRequestBodyField: true,
		Entity:             &EntityJSON{IsString: true},
	}
	etag := &FieldJSON{Name: "etag", Entity: &EntityJSON{IsString: true}}
	m.AllFields = append(m.AllFields, etag, script)
	m.RequiredPositionalArguments = append(m.RequiredPositionalArguments, script)
}

func TestPlanDecodesBase64IntoABytesField(t *testing.T) {
	p := testPlanner()
	m := createWidgetWithoutTimestamp()
	withBase64Fields(p, m)
	plan, reason := p.plan(testService(), m)
	require.Empty(t, reason)

	etag := plan.Flags[len(plan.Flags)-1]
	assert.Equal(t, "etag", etag.Name)
	assert.Equal(t, "Etag", etag.Climod.Go)
	assert.Equal(t, FlagBase64, etag.Kind)
	assert.Equal(t, "[]byte", etag.GoType)
	assert.Equal(t, "DecodeBase64OrBase64URL", etag.Decoder)

	require.Len(t, plan.Args, 2)
	assert.Equal(t, "Script", plan.Args[1].Climod.Go)
	assert.Equal(t, "[]byte", plan.Args[1].GoType)
	assert.Equal(t, "DecodeJacksonBase64", plan.Args[1].Decoder)

	// The command sets the required owner to its zero value, as the classic SDK sends it,
	// and refuses an empty script, which sdk-go leaves out when it is nil.
	require.Len(t, plan.Required, 1)
	assert.Equal(t, "Owner", plan.Required[0].Climod.Go)
	require.Len(t, plan.RequiredBytes, 1)
	assert.Equal(t, "Script", plan.RequiredBytes[0].Climod.Go)
	assert.Equal(t, "[]byte", plan.RequiredBytes[0].GoType)
}

// TestBase64DecodersNameBytesFields checks that each key of base64Decoders names a bytes
// field of climod's cli.json and each value a decoder of libs/flags, so that a renamed
// message or function doesn't drop a command back to classic-only or break its build.
func TestBase64DecodersNameBytesFields(t *testing.T) {
	doc, err := parseClimod("../../.codegen/climod/.codegen/cli.json")
	require.NoError(t, err)
	decoders := map[string]func(string) ([]byte, error){
		"DecodeBase64OrBase64URL": flags.DecodeBase64OrBase64URL,
		"DecodeJacksonBase64":     flags.DecodeJacksonBase64,
		"DecodeProtoJSONBase64":   flags.DecodeProtoJSONBase64,
	}
	for key, decoder := range base64Decoders {
		dot := strings.LastIndex(key, ".")
		schema := doc.Schemas[key[:dot]]
		require.NotNil(t, schema, key)
		f := schema.Fields[key[dot+1:]]
		require.NotNil(t, f, key)
		assert.Equal(t, sdkgo.JSONTypeBytes, f.Type, key)
		assert.Contains(t, decoders, decoder, key)
	}
	for key := range emptyBytesTaken {
		assert.Contains(t, base64Decoders, key)
	}
}

// addScore gives createWidget a float field, score, that sdk-go holds in an optional
// float32, as it holds score_threshold of ai-search query-index. It takes --json from
// the command, since walk would give --json's reason before the flag's.
func addScore(p *modularPlanner, m *MethodJSON) *FieldJSON {
	m.CanUseJson = false
	fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
	fields["score"] = &sdkgo.Field{
		Go:      "Score",
		Pointer: true,
		Type:    sdkgo.JSONTypeNumber,
		Float32: true,
	}
	p.classic["compute.CreateWidget"].Fields["score"] = &clijson.SchemaFieldJSON{}
	score := &FieldJSON{Name: "score", Entity: &EntityJSON{IsFloat64: true}}
	m.AllFields = append(m.AllFields, score)
	return score
}

// On a command with --json, such as ai-search query-index, the --json check gives a
// float32 flag's field the reason before the flags are planned: otherwise the duration
// flag --expire-time, which walk doesn't check, would give its own reason first.
func TestPlanGivesAFloat32FlagsFieldTheJSONReason(t *testing.T) {
	p := testPlanner()
	m := createWidget()
	fieldNamed(m, "expire_time").Entity = &EntityJSON{IsDuration: true}
	fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
	fields["expire_time"].Type = sdkgo.JSONTypeDuration
	addScore(p, m)
	m.CanUseJson = true
	_, reason := p.plan(testService(), m)
	assert.Equal(t, classicOnly("request field score is a float32 in sdk-go, which rounds "+
		"some values, such as 0.30000001 to 0.3, and refuses others, such as 1e39"), reason)
}

func TestPlanKeepsAResponseFloat32(t *testing.T) {
	p := testPlanner()
	p.climod.Schemas["widgets/v1.Widget"].Fields["vector"] = &sdkgo.Field{
		Go:      "Vector",
		Type:    sdkgo.JSONTypeArray,
		Items:   sdkgo.JSONTypeNumber,
		Float32: true,
	}
	p.classic["compute.Widget"].Fields["vector"] = &clijson.SchemaFieldJSON{}
	plan, reason := p.plan(testService(), createWidgetWithoutTimestamp())
	require.Empty(t, reason)
	assert.NotNil(t, plan)
}

func TestPlanSetsAnInt64FieldFromAnInt(t *testing.T) {
	p := testPlanner()
	size := int64Size(p)
	plan, reason := p.plan(testService(), createWidgetWithoutTimestamp())
	require.Empty(t, reason)
	i := slices.IndexFunc(plan.Flags, func(f FlagPlan) bool { return f.Name == "size" })
	require.GreaterOrEqual(t, i, 0)
	assert.Equal(t, FlagIntPtr, plan.Flags[i].Kind)
	assert.Equal(t, "int64", plan.Flags[i].GoType)

	// fmt.Sscan parses a positional argument into the int64 field, a pointer or a value.
	for _, pointer := range []bool{true, false} {
		size.Pointer = pointer
		m := createWidgetWithoutTimestamp()
		positionalSize(m)
		plan, reason := p.plan(testService(), m)
		require.Empty(t, reason)
		require.Len(t, plan.Args, 2)
		assert.Equal(t, "Size", plan.Args[1].Climod.Go)
		assert.Equal(t, "int64", plan.Args[1].GoType)
	}
}

func TestPlanTakesAMessageOrAListArgumentAsUnscannable(t *testing.T) {
	p := testPlanner()
	m := createWidgetWithoutTimestamp()
	unscannableArgs(p, m)
	plan, reason := p.plan(testService(), m)
	require.Empty(t, reason)

	type arg struct {
		goField, goType string
		unscannable     bool
	}
	var args []arg
	for _, a := range plan.Args {
		args = append(args, arg{a.Climod.Go, a.GoType, a.Unscannable})
	}
	assert.Equal(t, []arg{
		{"Id", "string", false},
		{"Spec", "", true},
		{"Labels", "", true},
	}, args)

	// The request sends the message, but not the list, as an empty one when --json
	// leaves it out, as it sends a required scalar as its zero value.
	var required []string
	for _, f := range plan.Required {
		required = append(required, f.Climod.Go+" "+f.GoType)
	}
	assert.Equal(t, []string{"Owner string", "Spec widgets/v1.Part"}, required)
}

func TestPlanListsTheOnlyListFieldOfAResponse(t *testing.T) {
	plan, reason := testPlanner().plan(testService(), listWidgets())
	require.Empty(t, reason)
	assert.Equal(
		t,
		&ListPlan{ItemsField: "Widgets", Item: "widgets/v1.Widget"},
		plan.List,
	)
}

func TestPlanUsesTheIterator(t *testing.T) {
	p := testPlanner()
	p.climod.Methods["widgets/v1.ListWidgets"].Pagination = &climodPagination{
		Iterator: "ListWidgetsIter",
		Item:     "widgets/v1.Widget",
	}
	plan, reason := p.plan(testService(), listWidgets())
	require.Empty(t, reason)
	assert.Equal(
		t,
		&ListPlan{Iterator: "ListWidgetsIter", Item: "widgets/v1.Widget"},
		plan.List,
	)
}

// offsetList makes list page by startIndex and count, as sdk-go pages a SCIM list.
func offsetList(p *modularPlanner, list *MethodJSON) {
	startIndex := &FieldJSON{Name: "startIndex", Entity: &EntityJSON{IsInt64: true}}
	count := &FieldJSON{Name: "count", Entity: &EntityJSON{IsInt64: true}}
	list.AllFields = []*FieldJSON{startIndex, count}
	list.Pagination = &PaginationJSON{Offset: startIndex, Limit: count}
	p.climod.Schemas["widgets/v1.ListWidgetsRequest"].Fields = map[string]*sdkgo.Field{
		"startIndex": int64Field("StartIndex"),
		"count":      int64Field("Count"),
	}
	p.climod.Methods["widgets/v1.ListWidgets"].Pagination = &climodPagination{
		Iterator: "ListWidgetsIter",
		Item:     "widgets/v1.Widget",
		Offset:   "startIndex",
	}
}

func TestPlanStartsAnOffsetListAtTheFirstPage(t *testing.T) {
	p := testPlanner()
	list, get := listWidgets(), getWidget()
	offsetList(p, list)
	s := testService(list, get)
	want := ListPlan{
		Iterator:   "ListWidgetsIter",
		Item:       "widgets/v1.Widget",
		StartIndex: "StartIndex",
		Count:      "Count",
	}

	plan, reason := p.plan(s, list)
	require.Empty(t, reason)
	assert.Equal(t, &want, plan.List)

	// The classic prompt lists names through the same List, from its first page, which
	// the modular prompt doesn't set, so the command stays on the classic SDK.
	_, reason = p.plan(s, get)
	assert.Equal(t, classicOnly("the WidgetNameToIdMap prompt's list pages by offset, "+
		"which the modular prompt doesn't start at the first page yet"), reason)
}

func TestPlanListsNamesForThePrompt(t *testing.T) {
	get := getWidget()
	s := testService(listWidgets(), get)
	require.True(t, s.HasNamePrompt(get))

	plan, reason := testPlanner().plan(s, get)
	require.Empty(t, reason)
	require.NotNil(t, plan.Prompt)
	assert.Equal(t, "ListWidgets", plan.Prompt.Method.Method)
	assert.Equal(
		t,
		ListPlan{ItemsField: "Widgets", Item: "widgets/v1.Widget"},
		plan.Prompt.List,
	)
	assert.Equal(t, FieldPath{str("Name")}, plan.Prompt.Name)
	assert.Equal(t, FieldPath{str("Id")}, plan.Prompt.ID)
}

// nestWidgetName puts the name of sdk-go's widget in a settings message, as a job has
// it, and has the name prompt of s read it there.
func nestWidgetName(p *modularPlanner, s *ServiceJSON) {
	p.climod.Schemas["widgets/v1.Widget"].Fields["settings"] = &sdkgo.Field{
		Go:      "Settings",
		Pointer: true,
		Type:    sdkgo.JSONTypeObject,
		Ref:     "widgets/v1.WidgetSettings",
	}
	p.climod.Schemas["widgets/v1.WidgetSettings"] = &sdkgo.Schema{
		Fields: map[string]*sdkgo.Field{"name": str("Name")},
	}
	s.List.NamedIDFields.NamePath = []string{"settings", "name"}
}

func TestPlanReadsANestedPromptField(t *testing.T) {
	p := testPlanner()
	get := getWidget()
	s := testService(listWidgets(), get)
	nestWidgetName(p, s)

	plan, reason := p.plan(s, get)
	require.Empty(t, reason)
	require.NotNil(t, plan.Prompt)
	assert.Equal(t, "Settings.Name", plan.Prompt.Name.GoPath())
	assert.Equal(t, "Id", plan.Prompt.ID.GoPath())
}

// widgetField returns the field of sdk-go's widget that has the JSON name name.
func widgetField(p *modularPlanner, name string) *sdkgo.Field {
	return p.climod.Schemas["widgets/v1.Widget"].Fields[name]
}

// settingsField returns the field of nestWidgetName's settings message that has the
// JSON name name.
func settingsField(p *modularPlanner, name string) *sdkgo.Field {
	return p.climod.Schemas["widgets/v1.WidgetSettings"].Fields[name]
}

// int64WidgetID makes sdk-go hold the id of its widget in an int64, as a job holds its
// job_id.
func int64WidgetID(p *modularPlanner) {
	id := widgetField(p, "id")
	id.Type = sdkgo.JSONTypeInteger
	id.Int64 = true
}

func TestPlanTakesAnInt64PromptID(t *testing.T) {
	p := testPlanner()
	int64WidgetID(p)
	get := getWidget()
	s := testService(listWidgets(), get)
	nestWidgetName(p, s)

	plan, reason := p.plan(s, get)
	require.Empty(t, reason)
	require.NotNil(t, plan.Prompt)
	assert.Equal(t, "Settings.Name", plan.Prompt.Name.GoPath())
	assert.Equal(t, FieldPath{widgetField(p, "id")}, plan.Prompt.ID)
}

func TestPlanNeedsPromptFieldsItCanRead(t *testing.T) {
	testCases := []struct {
		name   string
		change func(*modularPlanner, *ServiceJSON)
		want   string
	}{
		{
			name: "an int id",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				widgetField(p, "id").Type = sdkgo.JSONTypeInteger
			},
			want: "id field id in sdk-go's widgets/v1.Widget is int, " +
				"not a string or int64",
		},
		{
			name: "an enum id",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				widgetField(p, "id").Enum = "widgets/v1.Kind"
			},
			want: "id field id in sdk-go's widgets/v1.Widget is an enum",
		},
		{
			name: "an int64 id in a member of a oneof",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				int64WidgetID(p)
				widgetField(p, "id").Go = "Ref.Id"
				widgetField(p, "id").OneofVariant = "Widget_Ref_Id"
			},
			want: "id field id in sdk-go's widgets/v1.Widget is a member of a oneof",
		},
		{
			name: "an id that sdk-go lacks",
			change: func(_ *modularPlanner, s *ServiceJSON) {
				s.List.NamedIDFields.IDPath = []string{"uid"}
			},
			want: "id field uid in sdk-go's widgets/v1.Widget doesn't exist",
		},
		{
			name: "an int64 name",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				widgetField(p, "name").Type = sdkgo.JSONTypeInteger
				widgetField(p, "name").Int64 = true
			},
			want: "name field name in sdk-go's widgets/v1.Widget is int64, not a string",
		},
		{
			name: "a name that sdk-go lacks",
			change: func(_ *modularPlanner, s *ServiceJSON) {
				s.List.NamedIDFields.NamePath = []string{"title"}
			},
			want: "name field title in sdk-go's widgets/v1.Widget doesn't exist",
		},
		{
			name: "a name that is a list",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				f := widgetField(p, "name")
				f.Type = sdkgo.JSONTypeArray
				f.Items = sdkgo.JSONTypeString
			},
			want: "name field name in sdk-go's widgets/v1.Widget is a list",
		},
		{
			name: "a name that is a member of a oneof",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				f := widgetField(p, "name")
				f.Go = "Label.Name"
				f.OneofVariant = "Widget_Label_Name"
			},
			want: "name field name in sdk-go's widgets/v1.Widget is a member of a oneof",
		},
		{
			name: "a name that is a map",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				f := widgetField(p, "name")
				f.Type = sdkgo.JSONTypeMap
				f.Items = sdkgo.JSONTypeString
			},
			want: "name field name in sdk-go's widgets/v1.Widget is a map",
		},
		{
			name: "a name that is an enum",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				widgetField(p, "name").Enum = "widgets/v1.Kind"
			},
			want: "name field name in sdk-go's widgets/v1.Widget is an enum",
		},
		{
			name: "a name that is a Struct",
			change: func(p *modularPlanner, _ *ServiceJSON) {
				widgetField(p, "name").Type = sdkgo.JSONTypeObject
			},
			want: "name field name in sdk-go's widgets/v1.Widget is a Struct",
		},
		{
			name: "a message for a name",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				s.List.NamedIDFields.NamePath = []string{"settings"}
			},
			want: "name field settings in sdk-go's widgets/v1.Widget is a message, " +
				"not a string",
		},
		{
			name: "a name in a message that sdk-go lacks",
			change: func(_ *modularPlanner, s *ServiceJSON) {
				s.List.NamedIDFields.NamePath = []string{"settings", "name"}
			},
			want: "name path settings.name stops at settings in sdk-go's " +
				"widgets/v1.Widget, which doesn't exist",
		},
		{
			name: "a nested name that sdk-go lacks",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				delete(p.climod.Schemas["widgets/v1.WidgetSettings"].Fields, "name")
			},
			want: "name path settings.name stops at name in sdk-go's " +
				"widgets/v1.WidgetSettings, which doesn't exist",
		},
		{
			name: "a name in a list of messages",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				f := widgetField(p, "settings")
				f.Type = sdkgo.JSONTypeArray
				f.Items = sdkgo.JSONTypeObject
			},
			want: "name path settings.name stops at settings in sdk-go's " +
				"widgets/v1.Widget, which is a list",
		},
		{
			name: "a nested name that is a list",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				f := settingsField(p, "name")
				f.Type = sdkgo.JSONTypeArray
				f.Items = sdkgo.JSONTypeString
			},
			want: "name path settings.name stops at name in sdk-go's " +
				"widgets/v1.WidgetSettings, which is a list",
		},
		{
			name: "a name in a member of a oneof",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				f := widgetField(p, "settings")
				f.Go = "Config.Settings"
				f.OneofVariant = "Widget_Config_Settings"
			},
			want: "name path settings.name stops at settings in sdk-go's " +
				"widgets/v1.Widget, which is a member of a oneof",
		},
		{
			name: "a name in a map",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				f := widgetField(p, "settings")
				f.Type = sdkgo.JSONTypeMap
				f.Items = sdkgo.JSONTypeObject
			},
			want: "name path settings.name stops at settings in sdk-go's " +
				"widgets/v1.Widget, which is a map",
		},
		{
			name: "a name in a Struct",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				widgetField(p, "settings").Ref = ""
			},
			want: "name path settings.name stops at settings in sdk-go's " +
				"widgets/v1.Widget, which is a Struct",
		},
		{
			name: "a nested name that is a member of a oneof",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				f := settingsField(p, "name")
				f.Go = "Label.Name"
				f.OneofVariant = "WidgetSettings_Label_Name"
			},
			want: "name path settings.name stops at name in sdk-go's " +
				"widgets/v1.WidgetSettings, which is a member of a oneof",
		},
		{
			name: "a nested name that isn't a string",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				settingsField(p, "name").Type = sdkgo.JSONTypeInteger
			},
			want: "name path settings.name stops at name in sdk-go's " +
				"widgets/v1.WidgetSettings, which is int, not a string",
		},
		{
			name: "a nested name that is a map",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				f := settingsField(p, "name")
				f.Type = sdkgo.JSONTypeMap
				f.Items = sdkgo.JSONTypeString
			},
			want: "name path settings.name stops at name in sdk-go's " +
				"widgets/v1.WidgetSettings, which is a map",
		},
		{
			name: "a nested name that is an enum",
			change: func(p *modularPlanner, s *ServiceJSON) {
				nestWidgetName(p, s)
				settingsField(p, "name").Enum = "widgets/v1.Kind"
			},
			want: "name path settings.name stops at name in sdk-go's " +
				"widgets/v1.WidgetSettings, which is an enum",
		},
		{
			name: "a name in a field that isn't a message",
			change: func(_ *modularPlanner, s *ServiceJSON) {
				s.List.NamedIDFields.NamePath = []string{"id", "name"}
			},
			want: "name path id.name stops at id in sdk-go's widgets/v1.Widget, " +
				"which is string, not a message",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			get := getWidget()
			s := testService(listWidgets(), get)
			tc.change(p, s)
			_, reason := p.plan(s, get)
			want := classicOnly("the WidgetNameToIdMap prompt's " + tc.want)
			assert.Equal(t, want, reason)
		})
	}
}

func TestResolveNeedsBothPromptPaths(t *testing.T) {
	testCases := []struct {
		name   string
		change func(*ServiceListRefJSON)
	}{
		{
			name:   "no named_id_fields",
			change: func(l *ServiceListRefJSON) { l.NamedIDFields = nil },
		},
		{
			name:   "no name_path",
			change: func(l *ServiceListRefJSON) { l.NamedIDFields.NamePath = nil },
		},
		{
			name:   "no id_path",
			change: func(l *ServiceListRefJSON) { l.NamedIDFields.IDPath = nil },
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := testService()
			tc.change(s.List)
			err := (&CommandsBlock{Services: []*ServiceJSON{s}}).Resolve()
			assert.EqualError(t, err, "service Widgets: named_id_map WidgetNameToIdMap "+
				"needs named_id_fields with a name_path and an id_path")
		})
	}
	valid := &CommandsBlock{Services: []*ServiceJSON{testService()}}
	require.NoError(t, valid.Resolve())
}

// The classic item type has another name than sdk-go's, so only items_ref pairs them.
func TestPlanPairsListItemsByItemsRef(t *testing.T) {
	p := testPlanner()
	p.classic["compute.WidgetPart"] = p.classic["compute.Part"]
	delete(p.classic, "compute.Part")
	p.classic["compute.CreateWidget"].Fields["parts"].ItemsRef = "compute.WidgetPart"
	_, reason := p.plan(testService(), createWidgetWithoutTimestamp())
	assert.Empty(t, reason)
}

// widgetMessageField returns a request field that holds a widget.
func widgetMessageField() *sdkgo.Field {
	return &sdkgo.Field{
		Go:      "Widget",
		Pointer: true,
		Type:    sdkgo.JSONTypeObject,
		Ref:     "widgets/v1.Widget",
	}
}

// bodyPlanner returns testPlanner, whose CreateWidgetRequest holds the id and a widget,
// the body of createWidgetWithBody.
func bodyPlanner() *modularPlanner {
	p := testPlanner()
	p.climod.Schemas["widgets/v1.CreateWidgetRequest"] = &sdkgo.Schema{
		Fields: map[string]*sdkgo.Field{"id": str("Id"), "widget": widgetMessageField()},
	}
	p.classic["compute.Widget"].Fields["name"] = &clijson.SchemaFieldJSON{}
	return p
}

// createWidgetWithBody is a create method whose request body field is a widget.
func createWidgetWithBody() *MethodJSON {
	id := idField()
	widget := &FieldJSON{
		Name:               "widget",
		Required:           true,
		IsRequestBodyField: true,
		Entity:             &EntityJSON{PascalName: "Widget", IsObject: true},
	}
	return &MethodJSON{
		Name:             "Create",
		Verb:             "POST",
		Path:             "/api/2.0/widgets/{id}",
		CanUseJson:       true,
		IsCrudCreate:     true,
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
		RequiredPositionalArguments:    []*FieldJSON{id},
		HasRequiredPositionalArguments: true,
	}
}

func TestPlanSkipsTheRequestBodyField(t *testing.T) {
	plan, reason := bodyPlanner().plan(testService(), createWidgetWithBody())
	require.Empty(t, reason)
	require.NotNil(t, plan.Body)
	assert.Equal(t, "Widget", plan.Body.Climod.Go)
	assert.Equal(t, jsonView{Climod: "widgets/v1.Widget", Classic: "compute.Widget"},
		plan.JSONRoot)
	require.Len(t, plan.Required, 1)
	assert.True(t, plan.Required[0].InBody)
	assert.Equal(t, "Name", plan.Required[0].Climod.Go)
}

// --json leaves out each field of sdk-go's messages that the classic ones lack, such as
// an account request's account_id, which the classic client takes from its config.
func TestPlanOmitsTheFieldsThatTheClassicMessagesLack(t *testing.T) {
	p := testPlanner()
	p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["account_id"] = str("AccountId")
	p.climod.Schemas["widgets/v1.Part"].Fields["create_time"] = str("CreateTime")
	plan, reason := p.plan(testService(), createWidgetWithoutTimestamp())
	require.Empty(t, reason)
	root := jsonView{Climod: "widgets/v1.CreateWidgetRequest", Classic: "compute.CreateWidget"}
	part := jsonView{Climod: "widgets/v1.Part", Classic: "compute.Part"}
	assert.Equal(t, root, plan.JSONRoot)
	assert.Equal(t, map[jsonView]*jsonViewFields{
		root: {Omits: []string{"account_id"}, Refs: map[string]jsonView{"parts": part}},
		part: {Omits: []string{"create_time"}, Refs: map[string]jsonView{}},
	}, plan.JSONViews)
}

// The classic request tags its query fields `json:"-"`, though the classic schema names
// them, so --json leaves out each one and the views that only they reach.
func TestPlanOmitsTheQueryFieldsOfTheRequest(t *testing.T) {
	m := createWidgetWithoutTimestamp()
	fieldNamed(m, "name").IsQuery = true
	fieldNamed(m, "parts").IsQuery = true
	plan, reason := testPlanner().plan(testService(), m)
	require.Empty(t, reason)
	assert.Equal(t, map[jsonView]*jsonViewFields{
		plan.JSONRoot: {Omits: []string{"name", "parts"}, Refs: map[string]jsonView{}},
	}, plan.JSONViews)
}

// A message that a query field and a kept field both hold keeps its view for the kept
// field.
func TestPlanKeepsAMessageThatAKeptFieldAlsoHolds(t *testing.T) {
	p := testPlanner()
	p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["spare"] = &sdkgo.Field{
		Go:    "Spare",
		Type:  sdkgo.JSONTypeArray,
		Items: sdkgo.JSONTypeObject,
		Ref:   "widgets/v1.Part",
	}
	p.classic["compute.CreateWidget"].Fields["spare"] = &clijson.SchemaFieldJSON{
		ItemsRef: "compute.Part",
	}
	m := createWidgetWithoutTimestamp()
	fieldNamed(m, "parts").IsQuery = true
	plan, reason := p.plan(testService(), m)
	require.Empty(t, reason)
	part := jsonView{Climod: "widgets/v1.Part", Classic: "compute.Part"}
	assert.Equal(t, map[jsonView]*jsonViewFields{
		plan.JSONRoot: {Omits: []string{"parts"}, Refs: map[string]jsonView{"spare": part}},
		part:          {Refs: map[string]jsonView{}},
	}, plan.JSONViews)
}

// A request whose --json decodes its body field sends no query field in that message, so
// the message keeps a field named after one.
func TestPlanKeepsABodyFieldNamedAfterAQueryField(t *testing.T) {
	m := createWidgetWithBody()
	fieldNamed(m, "name").IsQuery = true
	plan, reason := bodyPlanner().plan(testService(), m)
	require.Empty(t, reason)
	assert.Empty(t, plan.JSONViews[plan.JSONRoot].Omits)
}

// A request can hold one sdk-go message where the classic request holds two messages
// with different fields: --json sees the message through each of them.
func TestPlanSeesAMessageThroughEachClassicMessage(t *testing.T) {
	p := testPlanner()
	p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["spare"] = &sdkgo.Field{
		Go:    "Spare",
		Type:  sdkgo.JSONTypeArray,
		Items: sdkgo.JSONTypeObject,
		Ref:   "widgets/v1.Part",
	}
	p.classic["compute.CreateWidget"].Fields["spare"] = &clijson.SchemaFieldJSON{
		ItemsRef: "compute.SparePart",
	}
	p.classic["compute.SparePart"] = &clijson.SchemaJSON{}
	plan, reason := p.plan(testService(), createWidgetWithoutTimestamp())
	require.Empty(t, reason)
	root := plan.JSONViews[plan.JSONRoot]
	part := jsonView{Climod: "widgets/v1.Part", Classic: "compute.Part"}
	spare := jsonView{Climod: "widgets/v1.Part", Classic: "compute.SparePart"}
	assert.Equal(t, map[string]jsonView{"parts": part, "spare": spare}, root.Refs)
	assert.Empty(t, plan.JSONViews[part].Omits)
	assert.Equal(t, []string{"label"}, plan.JSONViews[spare].Omits)
}

// A message that no classic schema describes keeps all of its fields, beside a view of
// the same message that leaves one out.
func TestPlanKeepsTheFieldsOfAMessageThatNoClassicSchemaDescribes(t *testing.T) {
	plan := func(classicPartLacksLabel bool) (*ModularPlan, classicOnly) {
		p := testPlanner()
		p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["blob"] = &sdkgo.Field{
			Go:   "Blob",
			Type: sdkgo.JSONTypeObject,
			Ref:  "widgets/v1.Part",
		}
		p.classic["compute.CreateWidget"].Fields["blob"] = &clijson.SchemaFieldJSON{}
		if classicPartLacksLabel {
			p.classic["compute.Part"] = &clijson.SchemaJSON{}
		}
		return p.plan(testService(), createWidgetWithoutTimestamp())
	}

	whole := jsonView{Climod: "widgets/v1.Part"}
	got, reason := plan(false)
	require.Empty(t, reason)
	assert.Equal(t, whole, got.JSONViews[got.JSONRoot].Refs["blob"])
	assert.Empty(t, got.JSONViews[whole].Omits)

	got, reason = plan(true)
	require.Empty(t, reason)
	assert.Empty(t, got.JSONViews[whole].Omits)
	part := jsonView{Climod: "widgets/v1.Part", Classic: "compute.Part"}
	assert.Equal(t, []string{"label"}, got.JSONViews[part].Omits)
}

// Create's --json reaches widgets/v1.Part through a classic message with label, and
// replace's decodes into it as one without label, as the jobs commands reach
// jobs/v2.NotificationSettings through classic messages with other fields. Both commands
// stay modular, the group's mapping holds one schema of the message for each, and replace
// decodes with the key of its own view.
func TestPlanModularGroupsKeepsEachCommandsFieldsOfAMessage(t *testing.T) {
	p := testPlanner()
	cm := &climodMethod{
		JoinKey:      "PUT /api/2.0/widgets/{}",
		PathParams:   []string{"id"},
		Package:      "github.com/databricks/sdk-go/widgets/v1",
		Constructor:  "NewClient",
		Method:       "ReplaceWidget",
		Request:      "widgets/v1.ReplaceWidgetRequest",
		Response:     "widgets/v1.Widget",
		RequestJSON:  true,
		ResponseJSON: true,
	}
	p.climod.Methods["widgets/v1.ReplaceWidget"] = cm
	p.byKey[cm.JoinKey] = cm
	p.climod.Schemas[cm.Request] = &sdkgo.Schema{Fields: map[string]*sdkgo.Field{
		"id": str("Id"),
		"part": {
			Go:      "Part",
			Pointer: true,
			Type:    sdkgo.JSONTypeObject,
			Ref:     "widgets/v1.Part",
		},
	}}
	p.classic["compute.ReplacePart"] = &clijson.SchemaJSON{}
	id := idField()
	part := &FieldJSON{
		Name:               "part",
		Required:           true,
		IsRequestBodyField: true,
		Entity:             &EntityJSON{PascalName: "ReplacePart", IsObject: true},
	}
	replace := &MethodJSON{
		Name:                        "Replace",
		Verb:                        "PUT",
		Path:                        "/api/2.0/widgets/{id}",
		CanUseJson:                  true,
		Request:                     &EntityJSON{PascalName: "ReplaceWidget"},
		RequestBodyField:            part,
		Response:                    &EntityJSON{PascalName: "Widget"},
		AllFields:                   []*FieldJSON{id, part},
		RequiredPositionalArguments: []*FieldJSON{id},
	}
	create := createWidgetWithoutTimestamp()
	s := testService(create, replace)
	tmpl := serviceTemplate()
	files, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}}, p,
		map[string]bool{"widgets": true}, tmpl)
	require.NoError(t, err)
	require.NotNil(t, create.Modular)
	require.NotNil(t, replace.Modular)
	assert.Equal(t, "widgets/v1.CreateWidgetRequest", create.Modular.JSONKey)
	assert.Equal(t, "widgets/v1.Part as compute.ReplacePart", replace.Modular.JSONKey)

	mapping := string(files["cmd/workspace/widgets/climod.go"])
	// Create's parts refer to the schema of its view of widgets/v1.Part, aligned by gofmt to
	// expire_time.
	assert.Contains(t, mapping, "\t\t\t\"parts\":       {Go: \"Parts\", Type: \"array\", "+
		"Items: \"object\", Ref: \"widgets/v1.Part as compute.Part\"},\n")
	assert.Contains(t, mapping, "\t\t\"widgets/v1.Part as compute.Part\": "+
		"{Fields: map[string]*sdkgo.Field{\n"+
		"\t\t\t\"label\": {Go: \"Label\", Pointer: true, Type: \"string\"},\n\t\t}},\n")
	assert.Contains(t, mapping, "\t\t\"widgets/v1.Part as compute.ReplacePart\": "+
		"{Fields: map[string]*sdkgo.Field{}},\n")
	assert.NotContains(t, mapping, `"widgets/v1.Part":`)
	assert.NotContains(t, mapping, `"widgets/v1.ReplaceWidgetRequest":`)

	var sb strings.Builder
	require.NoError(t, tmpl.ExecuteTemplate(&sb, "service.go.tmpl", s))
	src := sb.String()
	assert.Contains(t, src, `&climodMapping, "widgets/v1.CreateWidgetRequest")`)
	assert.Contains(t, src, `&climodMapping, "widgets/v1.Part as compute.ReplacePart")`)
}

// viewAsA and viewAsB return the views of climod as two classic schemas.
func viewAsA(climod string) jsonView { return jsonView{Climod: climod, Classic: "pkg.A"} }
func viewAsB(climod string) jsonView { return jsonView{Climod: climod, Classic: "pkg.B"} }

func TestJSONKeys(t *testing.T) {
	views := map[jsonView]*jsonViewFields{
		// A message that the group sees in one way keeps its climod key.
		viewAsA("v1.Single"): {Omits: []string{"x"}},
		{Climod: "v1.Whole"}: {},
		// Otherwise each view takes a key of its own, even beside one with the same fields.
		viewAsA("v1.Part"):  {Omits: []string{"size"}},
		viewAsB("v1.Part"):  {Omits: []string{"size"}},
		{Climod: "v1.Part"}: {},
	}
	assert.Equal(t, map[jsonView]string{
		viewAsA("v1.Single"): "v1.Single",
		{Climod: "v1.Whole"}: "v1.Whole",
		viewAsA("v1.Part"):   "v1.Part as pkg.A",
		viewAsB("v1.Part"):   "v1.Part as pkg.B",
		{Climod: "v1.Part"}:  "v1.Part whole",
	}, jsonKeys(views))
}

// requireSpec gives createWidget's request a required field spec, which climod
// describes as f.
func requireSpec(p *modularPlanner, m *MethodJSON, f *sdkgo.Field) {
	p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["spec"] = f
	m.AllFields = append(m.AllFields, &FieldJSON{
		Name:               "spec",
		Required:           true,
		IsRequestBodyField: true,
		Entity:             &EntityJSON{PascalName: "Part", IsObject: true},
	})
}

func specMessage() *sdkgo.Field {
	return &sdkgo.Field{
		Go:      "Spec",
		Pointer: true,
		Type:    sdkgo.JSONTypeObject,
		Ref:     "widgets/v1.Part",
	}
}

// The classic SDK sends a required message that nothing sets as its zero value, so the
// plan has the modular command send an empty message. A Struct, a message held by value
// and a member of a oneof get none.
func TestPlanRequiredMessages(t *testing.T) {
	structField := specMessage()
	structField.Ref = ""
	valueField := specMessage()
	valueField.Pointer = false
	oneofMember := specMessage()
	oneofMember.Go = "Shape.Spec"
	oneofMember.OneofVariant = "CreateWidgetRequest_Shape_Spec"
	testCases := []struct {
		name  string
		field *sdkgo.Field
		want  []string
	}{
		{
			name:  "message",
			field: specMessage(),
			want:  []string{"Owner string", "Spec widgets/v1.Part"},
		},
		{
			name:  "struct",
			field: structField,
			want:  []string{"Owner string"},
		},
		{
			name:  "message held by value",
			field: valueField,
			want:  []string{"Owner string"},
		},
		{
			name:  "oneof member",
			field: oneofMember,
			want:  []string{"Owner string"},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			m := createWidgetWithoutTimestamp()
			requireSpec(p, m, tc.field)
			plan, reason := p.plan(testService(), m)
			require.Empty(t, reason)
			var required []string
			for _, r := range plan.Required {
				required = append(required, r.Climod.Go+" "+r.GoType)
			}
			assert.Equal(t, tc.want, required)
		})
	}
}

// sdk-go's request also has a field named id, which the path doesn't set and which only
// a --json flag could set.
func TestPlanBindsAPathParameterByPosition(t *testing.T) {
	p := testPlanner()
	p.climod.Methods["widgets/v1.CreateWidget"].PathParams = []string{"id_arg"}
	p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["id_arg"] = str("IdArg")
	m := createWidgetWithoutTimestamp()
	m.CanUseJson = false
	plan, reason := p.plan(testService(), m)
	require.Empty(t, reason)
	require.Len(t, plan.Args, 1)
	assert.Equal(t, "IdArg", plan.Args[0].Climod.Go)
	assert.False(t, plan.Args[0].InBody)
	assert.Empty(t, plan.Args[0].Parents)
}

// The classic body keeps the field of the path parameter, as cli.json's BudgetPolicy
// keeps policy_id.
func TestPlanBindsAPathParameterInTheBody(t *testing.T) {
	p := bodyPlanner()
	p.climod.Methods["widgets/v1.CreateWidget"].PathParams = []string{"widget.id"}
	plan, reason := p.plan(testService(), createWidgetWithBody())
	require.Empty(t, reason)
	require.Len(t, plan.Args, 1)
	assert.Equal(t, "Id", plan.Args[0].Climod.Go)
	assert.True(t, plan.Args[0].InBody)
	assert.Empty(t, plan.Args[0].Parents)
}

func TestPlanReasonsOfAPathParameterInTheBody(t *testing.T) {
	testCases := []struct {
		name    string
		change  func(*modularPlanner, *MethodJSON)
		classic classicOnly
	}{
		{
			// As --clean-room-name of clean-room-assets create does.
			name: "a flag that sets the field",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.AllFields = append(m.AllFields, &FieldJSON{
					Name:               "id",
					IsRequestBodyField: true,
					Entity:             &EntityJSON{IsString: true},
				})
			},
			classic: "path parameter id is widget.id in sdk-go, " +
				"which flag --id also sets",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := bodyPlanner()
			p.climod.Methods["widgets/v1.CreateWidget"].PathParams = []string{"widget.id"}
			m := createWidgetWithBody()
			tc.change(p, m)
			plan, reason := p.plan(testService(), m)
			assert.Nil(t, plan)
			assert.Equal(t, tc.classic, reason)
		})
	}
}

// A field of the --json message named after a path parameter, which the classic schema
// lacks, is left out of --json however sdk-go binds the path parameter, and the argument
// sets the path parameter.
func TestPlanOmitsAJSONFieldNamedAfterAPathParameter(t *testing.T) {
	testCases := []struct {
		name    string
		planner func() *modularPlanner
		method  func() *MethodJSON
		omits   []string
		argGo   string
		inBody  bool
	}{
		{
			name: "a path parameter that keeps its name",
			planner: func() *modularPlanner {
				p := bodyPlanner()
				delete(p.classic["compute.Widget"].Fields, "id")
				return p
			},
			method: createWidgetWithBody,
			omits:  []string{"id"},
			argGo:  "Id",
		},
		{
			name: "a path parameter that sdk-go renames",
			planner: func() *modularPlanner {
				p := testPlanner()
				p.climod.Methods["widgets/v1.CreateWidget"].PathParams = []string{"id_arg"}
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["id_arg"] = str("IdArg")
				// As cli.json does, the classic schema leaves the path parameter out.
				delete(p.classic["compute.CreateWidget"].Fields, "id")
				return p
			},
			method: createWidgetWithoutTimestamp,
			omits:  []string{"id", "id_arg"},
			argGo:  "IdArg",
		},
		{
			name: "a path parameter that sdk-go nests in the body",
			planner: func() *modularPlanner {
				p := bodyPlanner()
				p.climod.Methods["widgets/v1.CreateWidget"].PathParams = []string{"widget.id"}
				delete(p.classic["compute.Widget"].Fields, "id")
				return p
			},
			method: createWidgetWithBody,
			omits:  []string{"id"},
			argGo:  "Id",
			inBody: true,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			plan, reason := tc.planner().plan(testService(), tc.method())
			require.Empty(t, reason)
			assert.Equal(t, tc.omits, plan.JSONViews[plan.JSONRoot].Omits)
			require.Len(t, plan.Args, 1)
			assert.Equal(t, tc.argGo, plan.Args[0].Climod.Go)
			assert.Equal(t, tc.inBody, plan.Args[0].InBody)
		})
	}
}

// nestWidgetID makes sdk-go's CreateWidgetRequest hold the id of the path in a widget,
// which isn't cli_v1's request body field. Neither request has an id of its own then.
func nestWidgetID(p *modularPlanner) {
	fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
	fields["widget"] = widgetMessageField()
	delete(fields, "id")
	delete(p.classic["compute.CreateWidget"].Fields, "id")
	p.climod.Methods["widgets/v1.CreateWidget"].PathParams = []string{"widget.id"}
}

func TestPlanBindsAPathParameterInAMessage(t *testing.T) {
	p := testPlanner()
	nestWidgetID(p)
	plan, reason := p.plan(testService(), createWidgetWithoutTimestamp())
	require.Empty(t, reason)
	require.Len(t, plan.Args, 1)
	assert.Equal(t, "Id", plan.Args[0].Climod.Go)
	assert.False(t, plan.Args[0].InBody)
	assert.Equal(t, []*sdkgo.Field{widgetMessageField()}, plan.Args[0].Parents)
}

// cli_v1 has no field for a path parameter that the client fills, an account_id, and
// any other path parameter needs one.
func TestPlanNeedsAFieldForAPathParameterOtherThanAnAccountID(t *testing.T) {
	testCases := []struct {
		name    string
		sdkGo   string
		classic classicOnly
	}{
		{
			name:  "a nested account_id",
			sdkGo: "widget.account_id",
		},
		{
			name:    "another path parameter",
			sdkGo:   "widget.owner_id",
			classic: "no input of the command sets path parameter account_id",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			method := p.climod.Methods["widgets/v1.CreateWidget"]
			method.JoinKey = "POST /api/2.0/accounts/{}/widgets/{}"
			method.PathParams = []string{tc.sdkGo, "id"}
			m := createWidgetWithoutTimestamp()
			m.Path = "/api/2.0/accounts/{account_id}/widgets/{id}"
			p = newModularPlanner(p.climod, p.classic, nil)
			plan, reason := p.plan(testService(), m)
			assert.Equal(t, tc.classic, reason)
			if tc.classic == "" {
				require.Len(t, plan.Args, 1)
				assert.Equal(t, "Id", plan.Args[0].Climod.Go)
			}
		})
	}
}

func TestPlanReasons(t *testing.T) {
	testCases := []struct {
		name    string
		change  func(*modularPlanner, *MethodJSON)
		list    bool
		classic classicOnly
	}{
		{
			name: "no sdk-go method",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Path = "/api/2.0/gadgets/{id}"
			},
			classic: "no sdk-go method for POST /api/2.0/gadgets/{}",
		},
		{
			name: "an unexported sdk-go method",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Methods["widgets/v1.CreateWidget"].Method = "createWidget"
			},
			classic: "sdk-go's method createWidget is unexported",
		},
		{
			name:    "a wait that sdk-go's method doesn't have",
			change:  func(_ *modularPlanner, m *MethodJSON) { m.Wait = &WaitJSON{} },
			classic: "the command waits for a state, which sdk-go's method doesn't",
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
			name: "a list item that cli.json names no schema for",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.classic["compute.CreateWidget"].Fields["parts"].ItemsRef = ""
			},
			classic: "cli.json names no schema for the items of request field parts",
		},
		{
			name: "a list of messages that sdk-go holds as a list of strings",
			change: func(p *modularPlanner, _ *MethodJSON) {
				parts := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["parts"]
				parts.Items = sdkgo.JSONTypeString
				parts.Ref = ""
			},
			classic: "the items of request field parts are messages in the classic SDK " +
				"and not in sdk-go",
		},
		{
			name: "a flag's enum that climod lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				delete(p.climod.Enums, "widgets/v1.Kind")
			},
			classic: "climod has no enum widgets/v1.Kind for request field kind",
		},
		{
			name: "a positional argument that sdk-go holds as an optional enum",
			change: func(p *modularPlanner, m *MethodJSON) {
				positionalKind(m)
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["kind"].Pointer = true
			},
			classic: "positional argument kind: request field kind has type enum " +
				"in the classic SDK and optional enum in sdk-go",
		},
		{
			name: "a positional argument's enum that climod lacks",
			change: func(p *modularPlanner, m *MethodJSON) {
				positionalKind(m)
				delete(p.climod.Enums, "widgets/v1.Kind")
			},
			classic: "positional argument kind: " +
				"climod has no enum widgets/v1.Kind for request field kind",
		},
		{
			name: "a list argument that sdk-go holds as a string",
			change: func(p *modularPlanner, m *MethodJSON) {
				unscannableArgs(p, m)
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["labels"] = str("Labels")
			},
			classic: "positional argument labels: request field labels has type list " +
				"in the classic SDK and string in sdk-go",
		},
		{
			name: "a message argument of a command without --json",
			change: func(p *modularPlanner, m *MethodJSON) {
				unscannableArgs(p, m)
				m.CanUseJson = false
			},
			classic: "positional argument spec: request field spec is a message, " +
				unscannableOutsideJSON,
		},
		{
			name: "a list argument outside the request body",
			change: func(p *modularPlanner, m *MethodJSON) {
				unscannableArgs(p, m)
				labels := fieldNamed(m, "labels")
				labels.IsRequestBodyField = false
				labels.IsQuery = true
			},
			classic: "positional argument labels: request field labels is a list, " +
				unscannableOutsideJSON,
		},
		{
			name: "a message argument with a name prompt",
			change: func(p *modularPlanner, m *MethodJSON) {
				unscannableArgs(p, m)
				spec := fieldNamed(m, "spec")
				m.IsCrudCreate = false
				m.RequiredPositionalArguments = []*FieldJSON{spec}
				m.Request.RequiredFields = []*FieldJSON{spec}
			},
			classic: "positional argument spec: request field spec is a message, " +
				unscannableOutsideJSON,
		},
		{
			name: "a response field that sdk-go lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.classic["compute.Widget"].Fields["state"] = &clijson.SchemaFieldJSON{}
			},
			classic: "response field state isn't in sdk-go's widgets/v1.Widget",
		},
		{
			name: "a flag of another Go type",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["size"].Type = sdkgo.JSONTypeNumber
			},
			classic: "request field size has type int in the classic SDK " +
				"and float64 in sdk-go",
		},
		{
			name: "an int64 flag that sdk-go holds in an int",
			change: func(_ *modularPlanner, m *MethodJSON) {
				fieldNamed(m, "size").Entity = &EntityJSON{IsInt64: true}
			},
			classic: "request field size has type int64 in the classic SDK " +
				"and int in sdk-go",
		},
		{
			name: "an int flag that sets an int64 value field",
			change: func(p *modularPlanner, _ *MethodJSON) {
				size := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["size"]
				size.Int64 = true
				size.Pointer = false
			},
			classic: "flag --size is an int that sets an int64 value field, " +
				"which the modular path doesn't do yet",
		},
		{
			name: "an int64 positional argument that sdk-go holds in an int",
			change: func(_ *modularPlanner, m *MethodJSON) {
				positionalSize(m).Entity = &EntityJSON{IsInt64: true}
			},
			classic: "positional argument size: request field size has type int64 " +
				"in the classic SDK and int in sdk-go",
		},
		{
			name: "a float flag that sdk-go holds in a float32",
			change: func(p *modularPlanner, m *MethodJSON) {
				addScore(p, m)
			},
			classic: "request field score is a float32 in sdk-go, which rounds some " +
				"values, such as 0.30000001 to 0.3, and refuses others, such as 1e39",
		},
		{
			name: "a float positional argument that sdk-go holds in a float32",
			change: func(p *modularPlanner, m *MethodJSON) {
				score := addScore(p, m)
				score.Required = true
				m.RequiredPositionalArguments = append(m.RequiredPositionalArguments, score)
			},
			classic: "positional argument score: request field score is a float32 in " +
				"sdk-go, which rounds some values, such as 0.30000001 to 0.3, " +
				"and refuses others, such as 1e39",
		},
		{
			name: "an integer flag that sdk-go holds in a float32",
			change: func(p *modularPlanner, m *MethodJSON) {
				addScore(p, m).Entity = &EntityJSON{IsInt: true}
			},
			classic: "request field score has type int in the classic SDK " +
				"and float32 in sdk-go",
		},
		{
			// walk can't see the classic int, so --json gives the float32's reason, which
			// fits it too: the classic int refuses 0.30000001, which sdk-go rounds.
			name: "an integer flag that sdk-go holds in a float32, of a command with --json",
			change: func(p *modularPlanner, m *MethodJSON) {
				addScore(p, m).Entity = &EntityJSON{IsInt: true}
				m.CanUseJson = true
			},
			classic: "request field score is a float32 in sdk-go, which rounds some " +
				"values, such as 0.30000001 to 0.3, and refuses others, such as 1e39",
		},
		{
			name: "a float32 of a message that only --json sets",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Schemas["widgets/v1.Spec"] = &sdkgo.Schema{
					Fields: map[string]*sdkgo.Field{
						"weight": {
							Go:      "Weight",
							Pointer: true,
							Type:    sdkgo.JSONTypeNumber,
							Float32: true,
						},
					},
				}
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["spec"] = &sdkgo.Field{
					Go:      "Spec",
					Pointer: true,
					Type:    sdkgo.JSONTypeObject,
					Ref:     "widgets/v1.Spec",
				}
				p.classic["compute.Spec"] = &clijson.SchemaJSON{
					Fields: map[string]*clijson.SchemaFieldJSON{"weight": {}},
				}
				classicFields := p.classic["compute.CreateWidget"].Fields
				classicFields["spec"] = &clijson.SchemaFieldJSON{Ref: "compute.Spec"}
			},
			classic: "request field spec.weight is a float32 in sdk-go, which rounds some " +
				"values, such as 0.30000001 to 0.3, and refuses others, such as 1e39",
		},
		{
			name: "a list of float32s that only --json sets",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["vector"] = &sdkgo.Field{
					Go:      "Vector",
					Type:    sdkgo.JSONTypeArray,
					Items:   sdkgo.JSONTypeNumber,
					Float32: true,
				}
				p.classic["compute.CreateWidget"].Fields["vector"] = &clijson.SchemaFieldJSON{}
			},
			classic: "the items of request field vector are float32s in sdk-go, which " +
				"round some values, such as 0.30000001 to 0.3, and refuse others, " +
				"such as 1e39",
		},
		{
			name: "a flag that sdk-go holds as bytes without a decoder",
			change: func(p *modularPlanner, m *MethodJSON) {
				m.CanUseJson = false
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["name"] = &sdkgo.Field{Go: "Name", Type: sdkgo.JSONTypeBytes}
			},
			classic: "request field name is a string in the classic SDK, which sends " +
				"the text as given, and bytes in sdk-go, which sends them as canonical base64, " +
				"and cligen doesn't know which base64 text its server takes",
		},
		{
			name: "a positional argument that sdk-go holds as bytes without a decoder",
			change: func(p *modularPlanner, m *MethodJSON) {
				m.CanUseJson = false
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["id"] = &sdkgo.Field{Go: "Id", Type: sdkgo.JSONTypeBytes}
			},
			classic: "positional argument id: request field id is a string in the " +
				"classic SDK, which sends the text as given, and bytes in sdk-go, " +
				"which sends them as canonical base64, " +
				"and cligen doesn't know which base64 text its server takes",
		},
		{
			name: "a --json field that sdk-go holds as bytes without a decoder",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.Part"].Fields
				fields["label"] = &sdkgo.Field{Go: "Label", Type: sdkgo.JSONTypeBytes}
			},
			classic: "--json field parts[*].label is bytes in sdk-go, " +
				"and cligen doesn't know which base64 text its server takes",
		},
		{
			name: "a --json bytes field whose server takes an empty value",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.Part"].Fields
				fields["label"] = &sdkgo.Field{Go: "Label", Type: sdkgo.JSONTypeBytes}
				p.base64Decoders = map[string]string{
					"widgets/v1.Part.label": "DecodeProtoJSONBase64",
				}
				p.emptyBytesTaken = map[string]bool{"widgets/v1.Part.label": true}
			},
			classic: "--json field parts[*].label is bytes in sdk-go, " +
				"which doesn't send an empty one that its server takes",
		},
		{
			name: "a --json list of bytes",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.Part"].Fields
				fields["label"] = &sdkgo.Field{
					Go:    "Label",
					Type:  sdkgo.JSONTypeArray,
					Items: sdkgo.JSONTypeBytes,
				}
				p.base64Decoders = map[string]string{
					"widgets/v1.Part.label": "DecodeJacksonBase64",
				}
			},
			classic: "--json field parts[*].label is bytes in sdk-go, " +
				"and cligen doesn't know which base64 text its server takes",
		},
		{
			name: "an int that sdk-go holds as bytes",
			change: func(p *modularPlanner, m *MethodJSON) {
				m.CanUseJson = false
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["size"] = &sdkgo.Field{Go: "Size", Type: sdkgo.JSONTypeBytes}
			},
			classic: "request field size has type int in the classic SDK and bytes in sdk-go",
		},
		{
			name: "a flag on a member of a oneof",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["name"] = &sdkgo.Field{
					Go:           "Label.Name",
					OneofVariant: "CreateWidgetRequest_Label_Name",
					Type:         sdkgo.JSONTypeString,
				}
			},
			classic: "flag --name sets a member of a oneof",
		},
		{
			name: "an optional enum",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["kind"].Pointer = true
			},
			classic: "request field kind has type enum in the classic SDK " +
				"and optional enum in sdk-go",
		},
		{
			name: "a path parameter that sdk-go's path lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Methods["widgets/v1.CreateWidget"].PathParams = nil
			},
			classic: "path parameter id isn't in sdk-go's path",
		},
		{
			name: "a path parameter whose sdk-go field the request lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				method := p.climod.Methods["widgets/v1.CreateWidget"]
				method.PathParams = []string{"id_arg"}
			},
			classic: "path parameter id is id_arg in sdk-go, " +
				"which isn't in sdk-go's widgets/v1.CreateWidgetRequest",
		},
		{
			name: "a path parameter nested in a field that isn't a message",
			change: func(p *modularPlanner, _ *MethodJSON) {
				method := p.climod.Methods["widgets/v1.CreateWidget"]
				method.PathParams = []string{"name.id"}
			},
			classic: "path parameter id is name.id in sdk-go, " +
				"and name isn't a message field of sdk-go's widgets/v1.CreateWidgetRequest",
		},
		{
			name: "a nested path parameter whose sdk-go field the message lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				nestWidgetID(p)
				p.climod.Methods["widgets/v1.CreateWidget"].PathParams = []string{"widget.key"}
			},
			classic: "path parameter id is widget.key in sdk-go, " +
				"which isn't in sdk-go's widgets/v1.Widget",
		},
		{
			name: "a flag's enum that sdk-go holds as a string",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["kind"].Enum = ""
			},
			classic: "request field kind has type enum in the classic SDK " +
				"and string in sdk-go",
		},
		{
			name: "an enum that sdk-go holds as a number",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["kind"] = &sdkgo.Field{Go: "Kind", Type: sdkgo.JSONTypeInteger}
			},
			classic: "request field kind is an enum in the classic SDK " +
				"and int in sdk-go",
		},
		{
			name: "a message that sdk-go holds as a string",
			change: func(p *modularPlanner, _ *MethodJSON) {
				classicFields := p.classic["compute.CreateWidget"].Fields
				classicFields["spec"] = &clijson.SchemaFieldJSON{Ref: "compute.Part"}
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["spec"] = str("Spec")
			},
			classic: "request field spec is a message in the classic SDK " +
				"and string in sdk-go",
		},
		{
			name: "a list without an iterator or a single list field",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.ListWidgetsResponse"].Fields
				fields["next_page_token"] = str("NextPageToken")
				classicFields := p.classic["compute.ListWidgetsResponse"].Fields
				classicFields["next_page_token"] = &clijson.SchemaFieldJSON{}
			},
			list: true,
			classic: "sdk-go's method has no iterator, " +
				"and its response isn't one list of items",
		},
		{
			name: "a list that the classic SDK pages through without an sdk-go iterator",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.Pagination = &PaginationJSON{Token: &TokenJSON{}}
			},
			list: true,
			classic: "the classic SDK lists every page, " +
				"and sdk-go's method has no iterator",
		},
		{
			name: "an offset list without a page size",
			change: func(p *modularPlanner, m *MethodJSON) {
				offsetList(p, m)
				m.Pagination.Limit = nil
			},
			list: true,
			classic: "sdk-go pages by startIndex, which the modular path pages like " +
				"the classic SDK only for SCIM's startIndex and count",
		},
		{
			name: "an offset list that isn't SCIM's",
			change: func(p *modularPlanner, m *MethodJSON) {
				offsetList(p, m)
				p.climod.Methods["widgets/v1.ListWidgets"].Pagination.Offset = "offset"
			},
			list: true,
			classic: "sdk-go pages by offset, which the modular path pages like " +
				"the classic SDK only for SCIM's startIndex and count",
		},
		{
			name: "an offset that sdk-go doesn't hold in a pointer",
			change: func(p *modularPlanner, m *MethodJSON) {
				offsetList(p, m)
				fields := p.climod.Schemas["widgets/v1.ListWidgetsRequest"].Fields
				fields["startIndex"].Pointer = false
			},
			list: true,
			classic: "page field startIndex isn't an optional int64 " +
				"in sdk-go's widgets/v1.ListWidgetsRequest",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			m := createWidgetWithoutTimestamp()
			if tc.list {
				m = listWidgets()
			}
			tc.change(p, m)
			plan, reason := p.plan(testService(), m)
			assert.Nil(t, plan)
			assert.Equal(t, tc.classic, reason)
		})
	}
}

// A classic enum and a string of sdk-go carry the same JSON, in --json and in the output.
func TestPlanTakesAClassicEnumThatSdkGoHoldsAsAString(t *testing.T) {
	p := testPlanner()
	p.classic["compute.Shape"] = &clijson.SchemaJSON{Enum: []string{"ROUND"}}
	p.classic["compute.Part"].Fields["shape"] = &clijson.SchemaFieldJSON{Ref: "compute.Shape"}
	p.climod.Schemas["widgets/v1.Part"].Fields["shape"] = str("Shape")
	p.classic["compute.Widget"].Fields["shape"] = &clijson.SchemaFieldJSON{Ref: "compute.Shape"}
	p.climod.Schemas["widgets/v1.Widget"].Fields["shape"] = str("Shape")

	_, reason := p.plan(testService(), createWidgetWithoutTimestamp())
	assert.Empty(t, reason)
	get := getWidget()
	_, reason = p.plan(testService(listWidgets(), get), get)
	assert.Empty(t, reason)
}

// unscannableOutsideJSON ends the reason of a message or a list argument that --json
// doesn't skip.
const unscannableOutsideJSON = "which the modular path plans only as a request body " +
	"field of a command with --json and no name prompt"

func TestCoverageLines(t *testing.T) {
	s := testService(createWidget(), listWidgets())
	missing := &MethodJSON{Name: "Delete", Verb: "DELETE", Path: "/api/2.0/widgets/{id}"}
	s.Methods = append(s.Methods, missing)
	got := coverage([]*ServiceJSON{s}, testPlanner())
	assert.Equal(t, []string{
		"widgets create: modular",
		"widgets delete: classic-only: no sdk-go method for DELETE /api/2.0/widgets/{}",
		"widgets list: modular",
	}, got)
}

func TestWriteCoverageCreatesTheDirectory(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, writeCoverage(dir, []string{"widgets list: modular"}))
	b, err := os.ReadFile(filepath.Join(dir, coverageFile))
	require.NoError(t, err)
	assert.Equal(t, "widgets list: modular\n", string(b))
}

func TestPlanNeedsAModularOverrideHook(t *testing.T) {
	dir := t.TempDir()
	s := testService(createWidget(), listWidgets())
	groupDir := filepath.Join(dir, filepath.Dir(filepath.FromSlash(serviceFilename(s))))
	require.NoError(t, os.MkdirAll(groupDir, 0o755))
	overrides := "package widgets\n\nfunc init() {\n" +
		"\tlistOverrides = append(listOverrides, listOverride)\n" +
		"\tcmdOverrides = append(cmdOverrides, cmdOverride)\n}\n"
	file := filepath.Join(groupDir, "overrides.go")
	require.NoError(t, os.WriteFile(file, []byte(overrides), 0o644))

	hooks, err := findOverrideHooks(dir, []*ServiceJSON{s})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"list": "overrides.go"}, hooks[s])

	p := testPlanner()
	p.hooks = hooks
	_, reason := p.plan(s, listWidgets())
	assert.Equal(t, classicOnly(
		"the override hook in overrides.go has no modular counterpart"), reason)
	_, reason = p.plan(s, createWidgetWithoutTimestamp())
	assert.Empty(t, reason)
}

// The classic SDK's Jobs.Get reads every page of a job, which sdk-go's GetJob doesn't.
func TestPlanKeepsAReadThatTheClassicSDKPagesClassic(t *testing.T) {
	m := getWidget()
	m.Path = "/api/2.2/jobs/get"
	_, reason := testPlanner().plan(testService(), m)
	assert.Equal(t, classicPagedReads["GET /api/2.2/jobs/get"], reason)
	assert.Contains(t, string(reason), "Jobs.Get merges every page")
}

// createWidgetWithoutTimestamp is createWidget without its timestamp field.
func createWidgetWithoutTimestamp() *MethodJSON {
	m := createWidget()
	m.AllFields = slices.DeleteFunc(m.AllFields, func(f *FieldJSON) bool {
		return f.Entity.IsTimestamp
	})
	return m
}

func TestPlanParsesATimestampFlag(t *testing.T) {
	plan, reason := testPlanner().plan(testService(), createWidget())
	require.Empty(t, reason)
	i := slices.IndexFunc(plan.Flags, func(f FlagPlan) bool { return f.Name == "expire-time" })
	require.GreaterOrEqual(t, i, 0)
	flag := plan.Flags[i]
	assert.Equal(t, FlagTimestamp, flag.Kind)
	assert.Equal(t, sdkGoTime, flag.GoType)
	assert.Equal(t, "ExpireTime", flag.Climod.Go)
}

func TestPlanLeavesAWellKnownInputClassicOnly(t *testing.T) {
	testCases := []struct {
		name    string
		change  func(*modularPlanner, *MethodJSON)
		classic classicOnly
	}{
		{
			name: "a timestamp in a positional argument",
			change: func(_ *modularPlanner, m *MethodJSON) {
				expireTime := fieldNamed(m, "expire_time")
				expireTime.Required = true
				m.RequiredPositionalArguments = append(m.RequiredPositionalArguments, expireTime)
			},
			classic: "positional argument expire_time: request field expire_time " +
				"is a timestamp, which the modular path doesn't parse yet",
		},
		{
			name: "a timestamp flag on a command without positional arguments",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.RequiredPositionalArguments = nil
				m.HasRequiredPositionalArguments = false
			},
			classic: "flag --expire-time is a timestamp, " +
				"which a command without positional arguments drops",
		},
		{
			name: "a duration flag",
			change: func(p *modularPlanner, m *MethodJSON) {
				fieldNamed(m, "expire_time").Entity = &EntityJSON{IsDuration: true}
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["expire_time"].Type = sdkgo.JSONTypeDuration
			},
			classic: "flag --expire-time is a duration, which the modular path doesn't parse yet",
		},
		{
			name: "a field mask flag",
			change: func(p *modularPlanner, m *MethodJSON) {
				fieldNamed(m, "expire_time").Entity = &EntityJSON{IsFieldMask: true}
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["expire_time"].Type = sdkgo.JSONTypeFieldMask
			},
			classic: "flag --expire-time is a field_mask, " +
				"which the modular path doesn't parse yet",
		},
		{
			name: "a timestamp flag that sdk-go holds as a string",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["expire_time"].Type = sdkgo.JSONTypeString
			},
			classic: "request field expire_time has type timestamp in the classic SDK " +
				"and string in sdk-go",
		},
		{
			name: "a timestamp flag on a member of a oneof",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["expire_time"].OneofVariant = "CreateWidgetRequest_Expiry_ExpireTime"
			},
			classic: "flag --expire-time sets a member of a oneof",
		},
		{
			// The classic SDK sends the flag's text as given, and sdk-go would send the
			// instant that it parses from the text in its own form.
			name: "a string flag that sdk-go holds as a timestamp",
			change: func(_ *modularPlanner, m *MethodJSON) {
				fieldNamed(m, "expire_time").Entity = &EntityJSON{IsString: true}
			},
			classic: "request field expire_time is a string in the classic SDK, " +
				"which sends the text as given, and a timestamp in sdk-go, " +
				"which sends it in UTC with 0, 3, 6 or 9 fractional digits",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			m := createWidget()
			tc.change(p, m)
			plan, reason := p.plan(testService(), m)
			assert.Nil(t, plan)
			assert.Equal(t, tc.classic, reason)
		})
	}
}

func TestPlanChecksThePromptsListMethod(t *testing.T) {
	p := testPlanner()
	p.climod.Methods["widgets/v1.ListWidgets"].ResponseJSON = false
	get := getWidget()
	_, reason := p.plan(testService(listWidgets(), get), get)
	assert.Equal(t, classicOnly("the WidgetNameToIdMap prompt's list method: "+
		"sdk-go's widgets/v1.ListWidgetsResponse has no JSON methods"), reason)
}

// startWidget makes createWidget start a long-running operation that returns the widget
// once it completes, on both SDKs, as postgres create-project does, and returns the
// get-operation method of the widgets service, which the legacy command calls with
// --no-wait.
func startWidget(p *modularPlanner, m *MethodJSON) *MethodJSON {
	m.Response = &EntityJSON{PascalName: "Operation"}
	m.LongRunningOperation = &LROJSON{
		GetOperation: &LROMethodRef{
			KebabName:  "get-operation",
			PascalName: "GetOperation",
			Request:    &PascalRef{PascalName: "GetOperationRequest"},
		},
		ResponseType: &EntityRef{},
	}
	cm := p.climod.Methods["widgets/v1.CreateWidget"]
	cm.Response = "widgets/v1.Operation"
	cm.LongRunningOperation = &climodOperation{Result: "widgets/v1.Widget"}

	getCm := &climodMethod{
		JoinKey:      "GET /api/2.0/widgets/{=operations/*}",
		PathParams:   []string{"name"},
		Package:      "github.com/databricks/sdk-go/widgets/v1",
		Constructor:  "NewClient",
		Method:       "GetOperation",
		Request:      "widgets/v1.GetOperationRequest",
		Response:     "widgets/v1.Operation",
		RequestJSON:  true,
		ResponseJSON: true,
	}
	p.climod.Methods["widgets/v1.GetOperation"] = getCm
	p.byKey[getCm.JoinKey] = getCm
	p.climod.Schemas["widgets/v1.GetOperationRequest"] = &sdkgo.Schema{
		Fields: map[string]*sdkgo.Field{"name": str("Name")},
	}
	p.climod.Schemas["widgets/v1.Operation"] = &sdkgo.Schema{Fields: map[string]*sdkgo.Field{
		"done": {Go: "Done", Pointer: true, Type: sdkgo.JSONTypeBoolean},
		"error": {
			Go:           "Result.Error",
			OneofVariant: "Operation_Result_Error",
			Type:         sdkgo.JSONTypeObject,
			Ref:          "widgets/v1.ApiError",
		},
		"metadata": {Go: "Metadata", Type: sdkgo.JSONTypeAny},
		"name":     str("Name"),
		"response": {
			Go:           "Result.Response",
			OneofVariant: "Operation_Result_Response",
			Type:         sdkgo.JSONTypeAny,
		},
	}}
	p.climod.Schemas["widgets/v1.ApiError"] = &sdkgo.Schema{
		Fields: map[string]*sdkgo.Field{"message": str("Message")},
	}
	p.classic["compute.Operation"] = &clijson.SchemaJSON{
		Fields: map[string]*clijson.SchemaFieldJSON{
			"done":     {},
			"error":    {Ref: "compute.ApiError"},
			"metadata": {},
			"name":     {},
			"response": {},
		},
	}
	p.classic["compute.ApiError"] = &clijson.SchemaJSON{
		Fields: map[string]*clijson.SchemaFieldJSON{"message": {}},
	}

	name := &FieldJSON{
		Name:     "name",
		Required: true,
		IsPath:   true,
		Entity:   &EntityJSON{IsString: true},
	}
	return &MethodJSON{
		Name: "GetOperation",
		Verb: "GET",
		Path: "/api/2.0/widgets/{name=operations/*}",
		Request: &EntityJSON{
			PascalName:     "GetOperationRequest",
			RequiredFields: []*FieldJSON{name},
		},
		Response:                       &EntityJSON{PascalName: "Operation"},
		AllFields:                      []*FieldJSON{name},
		RequiredPositionalArguments:    []*FieldJSON{name},
		HasRequiredPositionalArguments: true,
	}
}

// startNothing makes the operation that startWidget gives createWidget return nothing,
// on both SDKs, as postgres delete-project does.
func startNothing(p *modularPlanner, m *MethodJSON) {
	m.LongRunningOperation.ResponseType.IsEmptyResponse = true
	p.climod.Methods["widgets/v1.CreateWidget"].LongRunningOperation.Result = ""
}

func TestPlanGetsAndWaitsForALongRunningOperation(t *testing.T) {
	testCases := []struct {
		name   string
		change func(*modularPlanner, *MethodJSON)
		result string
	}{
		{
			name:   "an operation that returns a message",
			change: func(*modularPlanner, *MethodJSON) {},
			result: "widgets/v1.Widget",
		},
		{
			name:   "an operation that returns nothing",
			change: startNothing,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			m := createWidgetWithoutTimestamp()
			get := startWidget(p, m)
			tc.change(p, m)
			plan, reason := p.plan(testService(get, m), m)
			require.Empty(t, reason)
			assert.Nil(t, plan.Wait)
			assert.Nil(t, plan.List)
			assert.Equal(t, &OperationPlan{
				Get:    p.climod.Methods["widgets/v1.GetOperation"],
				Name:   p.climod.Schemas["widgets/v1.GetOperationRequest"].Fields["name"],
				Result: tc.result,
			}, plan.Operation)
		})
	}
}

// TestPlanBindsTheOperationNameByPosition checks that the operation's name sets the field
// that sdk-go's get method binds to the position of the classic path parameter name.
func TestPlanBindsTheOperationNameByPosition(t *testing.T) {
	p := testPlanner()
	m := createWidgetWithoutTimestamp()
	get := startWidget(p, m)
	p.climod.Methods["widgets/v1.GetOperation"].PathParams = []string{"name_arg"}
	fields := p.climod.Schemas["widgets/v1.GetOperationRequest"].Fields
	fields["name_arg"] = str("NameArg")

	plan, reason := p.plan(testService(get, m), m)
	require.Empty(t, reason)
	assert.Equal(t, fields["name_arg"], plan.Operation.Name)

	get.AllFields = nil
	_, reason = p.plan(testService(get, m), m)
	assert.Equal(t, classicOnly("the operation's get method: "+
		"no input of the command sets path parameter name"), reason)
}

func TestPlanReasonsOfALongRunningOperation(t *testing.T) {
	const noName = classicOnly("sdk-go's widgets/v1.GetOperationRequest has no optional " +
		"string field for the operation's name")
	testCases := []struct {
		name    string
		change  func(*modularPlanner, *MethodJSON)
		classic classicOnly
	}{
		{
			name: "an operation that only the classic SDK waits for",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Methods["widgets/v1.CreateWidget"].LongRunningOperation = nil
			},
			classic: "the classic SDK waits for a long-running operation, " +
				"which sdk-go's method doesn't start",
		},
		{
			name: "an operation that only sdk-go starts",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.LongRunningOperation = nil
			},
			classic: "sdk-go's method starts a long-running operation, " +
				"which the classic SDK doesn't wait for",
		},
		{
			name: "an operation that returns nothing only in the classic SDK",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.LongRunningOperation.ResponseType.IsEmptyResponse = true
			},
			classic: "the operation returns nothing in the classic SDK " +
				"and widgets/v1.Widget in sdk-go",
		},
		{
			name: "an operation that returns nothing only in sdk-go",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Methods["widgets/v1.CreateWidget"].LongRunningOperation.Result = ""
			},
			classic: "the operation returns a message in the classic SDK and nothing in sdk-go",
		},
		{
			name: "a result field that sdk-go lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.classic["compute.Widget"].Fields["state"] = &clijson.SchemaFieldJSON{}
			},
			classic: "result field state isn't in sdk-go's widgets/v1.Widget",
		},
		{
			name: "a result without a classic message of its name",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Schemas["widgets/v1.Gadget"] = p.climod.Schemas["widgets/v1.Widget"]
				p.climod.Methods["widgets/v1.CreateWidget"].LongRunningOperation.Result = "widgets/v1.Gadget"
			},
			classic: "cli.json has no schema compute.Gadget for the result",
		},
		{
			// A command's inputs are planned before its operation, so the next reason
			// that holds it back is theirs.
			name: "a flag of another Go type",
			change: func(p *modularPlanner, _ *MethodJSON) {
				fields := p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields
				fields["size"].Type = sdkgo.JSONTypeNumber
			},
			classic: "request field size has type int in the classic SDK " +
				"and float64 in sdk-go",
		},
		{
			name: "a get method that the service lacks",
			change: func(_ *modularPlanner, m *MethodJSON) {
				m.LongRunningOperation.GetOperation.PascalName = "GetWidgetOperation"
			},
			classic: "the operation's get method GetWidgetOperation isn't in cli.json",
		},
		{
			name: "a get method without an sdk-go method",
			change: func(p *modularPlanner, _ *MethodJSON) {
				delete(p.byKey, "GET /api/2.0/widgets/{=operations/*}")
			},
			classic: "the operation's get method: " +
				"no sdk-go method for GET /api/2.0/widgets/{=operations/*}",
		},
		{
			// sdk-go releases before the one that exports it keep the get method of an
			// operation unexported.
			name: "an unexported get method",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Methods["widgets/v1.GetOperation"].Method = "getOperation"
			},
			classic: "the operation's get method: sdk-go's method getOperation is unexported",
		},
		{
			name: "a get request without a name",
			change: func(p *modularPlanner, _ *MethodJSON) {
				delete(p.climod.Schemas["widgets/v1.GetOperationRequest"].Fields, "name")
			},
			classic: noName,
		},
		{
			name: "a get request whose name is in a message",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Methods["widgets/v1.GetOperation"].PathParams = []string{"operation.name"}
			},
			classic: noName,
		},
		{
			name: "a get request whose name isn't a string",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Schemas["widgets/v1.GetOperationRequest"].Fields["name"] = int64Field("Name")
			},
			classic: noName,
		},
		{
			name: "a get request whose name is held by value",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Schemas["widgets/v1.GetOperationRequest"].Fields["name"].Pointer = false
			},
			classic: noName,
		},
		{
			name: "a get request whose name is a member of a oneof",
			change: func(p *modularPlanner, _ *MethodJSON) {
				name := p.climod.Schemas["widgets/v1.GetOperationRequest"].Fields["name"]
				name.OneofVariant = "GetOperationRequest_Target_Name"
			},
			classic: noName,
		},
		{
			name: "an operation without JSON methods",
			change: func(p *modularPlanner, _ *MethodJSON) {
				p.climod.Methods["widgets/v1.GetOperation"].ResponseJSON = false
			},
			classic: "sdk-go's widgets/v1.Operation has no JSON methods",
		},
		{
			name: "an operation field that sdk-go lacks",
			change: func(p *modularPlanner, _ *MethodJSON) {
				delete(p.climod.Schemas["widgets/v1.Operation"].Fields, "metadata")
			},
			classic: "operation field metadata isn't in sdk-go's widgets/v1.Operation",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			m := createWidgetWithoutTimestamp()
			get := startWidget(p, m)
			tc.change(p, m)
			plan, reason := p.plan(testService(get, m), m)
			assert.Nil(t, plan)
			assert.Equal(t, tc.classic, reason)
		})
	}
}
