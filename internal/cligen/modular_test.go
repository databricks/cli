package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"text/template"

	"github.com/databricks/cli/libs/sdkgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serviceTemplate() *template.Template {
	return parseTemplate("service", "templates/service.go.tmpl")
}

func TestServiceImportsNameEachPackage(t *testing.T) {
	s := &ServiceJSON{Name: "Settings", Package: &PackageRef{Name: "compute"}}
	s.Subservices = []*ServiceJSON{{Name: "Widgets", ParentService: s}}
	imports, err := newServiceImports(serviceTemplate(), s)
	require.NoError(t, err)
	assert.Equal(t, "clusterpolicies.Policy", imports.qualify("clusterpolicies/v2.Policy"))
	assert.Equal(t, "clusterpolicies.ListPoliciesRequest",
		imports.qualify("clusterpolicies/v2.ListPoliciesRequest"))
	// The classic package, the template's imports and the subservices keep their names.
	assert.Equal(t, "computev1", imports.alias("compute/v1"))
	assert.Equal(t, "flagsv3", imports.alias("flags/v3"))
	assert.Equal(t, "sdktimev1", imports.alias("sdktime/v1"))
	assert.Equal(t, "widgetsv1", imports.alias("widgets/v1"))
	assert.Equal(t, []ModularImport{
		{Alias: "clusterpolicies", Path: "github.com/databricks/sdk-go/clusterpolicies/v2"},
		{Alias: "computev1", Path: "github.com/databricks/sdk-go/compute/v1"},
		{Alias: "flagsv3", Path: "github.com/databricks/sdk-go/flags/v3"},
		{Alias: "sdktimev1", Path: "github.com/databricks/sdk-go/sdktime/v1"},
		{Alias: "widgetsv1", Path: "github.com/databricks/sdk-go/widgets/v1"},
	}, imports.list())
}

// TestFieldLiteralWritesEveryField checks that fieldLiteral writes each field of
// sdkgo.Field, so that climod.go holds all of climod's mapping of a field.
func TestFieldLiteralWritesEveryField(t *testing.T) {
	var f sdkgo.Field
	want := map[string]string{}
	v := reflect.ValueOf(&f).Elem()
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		switch fv := v.Field(i); fv.Kind() {
		case reflect.String:
			fv.SetString(name + "Value")
			want[name] = name + "Value"
		case reflect.Bool:
			fv.SetBool(true)
			want[name] = "true"
		case reflect.Func:
			// Base64 isn't in climod's mapping: renderMapping writes it from base64Decoders.
			continue
		default:
			t.Fatalf("sdkgo.Field.%s is a %s, which this test can't set", name, fv.Kind())
		}
	}

	expr, err := parser.ParseExpr("sdkgo.Field{" + fieldLiteral(&f) + "}")
	require.NoError(t, err)
	got := map[string]string{}
	for _, elt := range expr.(*ast.CompositeLit).Elts {
		kv := elt.(*ast.KeyValueExpr)
		switch lit := kv.Value.(type) {
		case *ast.BasicLit:
			s, err := strconv.Unquote(lit.Value)
			require.NoError(t, err)
			got[kv.Key.(*ast.Ident).Name] = s
		case *ast.Ident:
			got[kv.Key.(*ast.Ident).Name] = lit.Name
		}
	}
	assert.Equal(t, want, got)
}

func TestValuePointer(t *testing.T) {
	assert.Equal(t, "item.Name", valuePointer("item", str("Name")))
	value := &sdkgo.Field{Go: "Name", Type: sdkgo.JSONTypeString}
	assert.Equal(t, "&item.Name", valuePointer("item", value))
}

func TestReadValue(t *testing.T) {
	settings := &sdkgo.Field{Go: "Settings", Pointer: true, Type: sdkgo.JSONTypeObject}
	summary := &sdkgo.Field{Go: "Summary", Type: sdkgo.JSONTypeObject}
	assert.Equal(t, ModularValueJSON{Value: "item.Name"},
		readValue("item", FieldPath{str("Name")}))
	assert.Equal(t,
		ModularValueJSON{Nils: []string{"item.Settings"}, Value: "item.Settings.Name"},
		readValue("item", FieldPath{settings, str("Name")}))
	assert.Equal(t, ModularValueJSON{Value: "item.Summary.Name"},
		readValue("item", FieldPath{summary, str("Name")}))
}

// testServiceWithLegacyGet is testService whose name prompt reads a field that sdk-go's
// widget lacks, which leaves the get command without a modular plan.
func testServiceWithLegacyGet(methods ...*MethodJSON) *ServiceJSON {
	s := testService(methods...)
	s.List.NamedIDFields.NamePath = []string{"title"}
	return s
}

func TestPlanModularGroups(t *testing.T) {
	create, list, get := createWidgetWithoutTimestamp(), listWidgets(), getWidget()
	s := testServiceWithLegacyGet(create, list, get)

	files, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}},
		testPlanner(), map[string]bool{"widgets": true}, serviceTemplate())
	require.NoError(t, err)

	assert.Equal(t, []ModularImport{
		{Alias: "widgets", Path: "github.com/databricks/sdk-go/widgets/v1"},
	}, s.ModularImports)

	mod := create.Modular
	require.NotNil(t, mod)
	assert.Equal(t, "widgets.CreateWidgetRequest", create.ModularRequest)
	assert.Equal(t, "widgets.NewClient", mod.New)
	assert.Equal(t, "createReq", mod.Req)
	assert.Equal(t, "&createReq", mod.JSONTarget)
	var flags []string
	for _, f := range mod.Flags {
		flags = append(flags, f.Name+" "+f.Kind+" "+f.Target+" "+f.GoType)
	}
	assert.Equal(t, []string{
		"name ptr createReq.Name string",
		"size ptr createReq.Size int",
		"kind enum createReq.Kind widgets.Kind",
	}, flags)
	require.Len(t, mod.Args, 1)
	assert.Equal(t, "createReq.Id", mod.Args[0].Target)
	assert.True(t, mod.Args[0].Pointer)
	require.Len(t, mod.Required, 1)
	assert.Equal(t, "createReq.Owner", mod.Required[0].Target)
	assert.Equal(t, "string", mod.Required[0].GoType)

	require.NotNil(t, list.Modular)
	assert.Equal(t, &ModularListJSON{
		Method:   "ListWidgets",
		Items:    "Widgets",
		Response: "widgets.ListWidgetsResponse",
		Item:     "widgets.Widget",
	}, list.Modular.List)

	// The get command's name prompt reads a field that sdk-go lacks, so it stays legacy,
	// and still gets its modular override hooks.
	assert.Nil(t, get.Modular)
	assert.Equal(t, "widgets.GetWidgetRequest", get.ModularRequest)

	// Only create has --json, so the mapping holds its request and the messages and
	// enums of its fields.
	require.Contains(t, files, "cmd/workspace/widgets/climod.go")
	mapping := string(files["cmd/workspace/widgets/climod.go"])
	assert.Contains(t, mapping, "package widgets\n")
	assert.Contains(t, mapping, `"widgets/v1.CreateWidgetRequest": {Fields: map[string]*sdkgo.Field{`)
	assert.Contains(t, mapping, `"widgets/v1.Part": {Fields: map[string]*sdkgo.Field{`)
	assert.Contains(t, mapping, `"kind":        {Go: "Kind", Type: "string", Enum: "widgets/v1.Kind"},`)
	assert.Contains(t, mapping, `"widgets/v1.Kind": {Go: "Kind", Values: []sdkgo.EnumValue{`)
	assert.NotContains(t, mapping, "ListWidgetsResponse")
	// No field has a base64 decoder.
	assert.NotContains(t, mapping, "libs/flags")
}

func TestPlanModularGroupsGivesBytesFieldsTheirDecoders(t *testing.T) {
	p := testPlanner()
	create := createWidgetWithoutTimestamp()
	withBase64Fields(p, create)
	files, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{testService(create)}},
		p, map[string]bool{"widgets": true}, serviceTemplate())
	require.NoError(t, err)

	mapping := string(files["cmd/workspace/widgets/climod.go"])
	assert.Contains(t, mapping, `"github.com/databricks/cli/libs/flags"`)
	assert.Contains(t, mapping,
		`{Go: "Etag", Type: "bytes", Base64: flags.DecodeBase64OrBase64URL},`)
	assert.Contains(t, mapping,
		`{Go: "Script", Type: "bytes", Base64: flags.DecodeJacksonBase64},`)
}

func TestPlanModularGroupsSkipsOtherGroups(t *testing.T) {
	create := createWidgetWithoutTimestamp()
	s := testService(create)
	files, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}},
		testPlanner(), map[string]bool{"clusters": true}, serviceTemplate())
	require.NoError(t, err)
	assert.Empty(t, files)
	assert.Nil(t, create.Modular)
	assert.Empty(t, create.ModularRequest)
	assert.Empty(t, s.ModularImports)
}

// renderService plans service s with p for groups and returns its rendered command file.
func renderService(
	t *testing.T, s *ServiceJSON, p *modularPlanner, groups map[string]bool,
) string {
	tmpl := serviceTemplate()
	_, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}}, p, groups, tmpl)
	require.NoError(t, err)
	var sb strings.Builder
	require.NoError(t, tmpl.ExecuteTemplate(&sb, "service.go.tmpl", s))
	src, err := formatSource([]byte(stripTrailingWhitespace(sb.String())))
	require.NoError(t, err)
	return string(src)
}

// renderWidgets renders the create, list and get commands of the widgets service for
// groups.
func renderWidgets(t *testing.T, groups map[string]bool) string {
	s := testServiceWithLegacyGet(createWidgetWithoutTimestamp(), listWidgets(), getWidget())
	return renderService(t, s, testPlanner(), groups)
}

// funcSource returns the declaration of the top-level function that starts with decl.
func funcSource(t *testing.T, src, decl string) string {
	start := strings.Index(src, "\n"+decl+" {\n")
	require.GreaterOrEqual(t, start, 0, "no %q in the rendered file", decl)
	end := strings.Index(src[start:], "\n}\n")
	require.GreaterOrEqual(t, end, 0)
	return src[start+1 : start+end+3]
}

func TestServiceTemplateRendersModularConstructors(t *testing.T) {
	src := renderWidgets(t, map[string]bool{"widgets": true})

	assert.Contains(t, src, `widgets "github.com/databricks/sdk-go/widgets/v1"`)
	assert.Contains(t, src, "cmd.AddCommand(newCreate(ctx))\n")
	assert.Contains(t, src, "cmd.AddCommand(newList(ctx))\n")
	assert.Contains(t, src, "cmd.AddCommand(newGet())\n")

	assert.Equal(t, `func newCreate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "widgets", newCreateLegacy, newCreateModular)
}
`, funcSource(t, src, "func newCreate(ctx context.Context) *cobra.Command"))
	assert.Contains(t, src, "var createModularOverrides []func(\n"+
		"\t*cobra.Command,\n\t*widgets.CreateWidgetRequest,\n)\n")

	create := funcSource(t, src, "func newCreateModular() *cobra.Command")
	for _, line := range []string{
		"var createReq widgets.CreateWidgetRequest",
		`cmd.Flags().Var(&createJson, "json", ` +
			"`either inline JSON string or @path/to/file.json with request body`)",
		`flags.PtrVar(cmd.Flags(), &createReq.Name, "name", ` + "``)",
		`flags.PtrVar(cmd.Flags(), &createReq.Size, "size", ` + "``)",
		`flags.EnumVar(cmd.Flags(), &createReq.Kind, "kind", "Kind", ` +
			"`Supported values: [SMALL]`, \"SMALL\")",
		`cmd.Use = "create ID"`,
		"c, err := sdkgo.NewClient(ctx, w.Config, widgets.NewClient)",
		"diags := sdkgo.UnmarshalJSONFlag(&createJson, &createReq, &climodMapping, " +
			`"widgets/v1.CreateWidgetRequest")`,
		"createReq.Id = &args[0]",
		"createReq.Owner = new(string)",
		"response, err := c.CreateWidget(ctx, createReq)",
		"return cmdio.Render(cmdio.WithSortedKeys(ctx), response)",
		"for _, fn := range createModularOverrides {",
	} {
		assert.Contains(t, create, "\t"+line+"\n")
	}
	assert.NotContains(t, create, "compute.")
	// The only required field is a scalar, so nothing points to a required message.
	assert.NotContains(t, create, "A required message")

	list := funcSource(t, src, "func newListModular() *cobra.Command")
	for _, line := range []string{
		"items := func(",
		"yield func(*widgets.Widget, error) bool,",
		"response, err := c.ListWidgets(",
		"sdkgo.WithPaginationUserAgent(ctx), listReq,",
		"page := sdkgo.Page(response, err, func(",
		"r *widgets.ListWidgetsResponse,",
		") []widgets.Widget {",
		"return r.Widgets",
		"page(yield)",
		"return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)",
	} {
		assert.Contains(t, list, "\t"+line+"\n")
	}

	// The get command has no modular plan, so it keeps its one legacy constructor, and
	// still gets its modular override hooks.
	assert.Contains(t, src, "\nfunc newGet() *cobra.Command {\n")
	assert.NotContains(t, src, "newGetLegacy")
	assert.NotContains(t, src, "newGetModular")
	assert.Contains(t, src, "var getModularOverrides []func(\n"+
		"\t*cobra.Command,\n\t*widgets.GetWidgetRequest,\n)\n")
}

// TestServiceTemplateKeepsTheLegacyConstructor checks that a command of a modular group
// has the legacy constructor that it has in a group that isn't modular.
func TestServiceTemplateKeepsTheLegacyConstructor(t *testing.T) {
	classic := renderWidgets(t, nil)
	assert.NotContains(t, classic, "Modular")
	modular := renderWidgets(t, map[string]bool{"widgets": true})

	for _, name := range []string{"Create", "List"} {
		want := funcSource(t, classic, "func new"+name+"() *cobra.Command")
		got := funcSource(t, modular, "func new"+name+"Legacy() *cobra.Command")
		assert.Equal(t, want, strings.Replace(got, name+"Legacy()", name+"()", 1), name)
	}
	assert.Equal(t,
		funcSource(t, classic, "func newGet() *cobra.Command"),
		funcSource(t, modular, "func newGet() *cobra.Command"))
}

// TestServiceTemplateRendersALongRunningOperation checks that the modular constructor of a
// command that starts a long-running operation has the legacy constructor's --no-wait and
// --timeout flags, gets the operation with --no-wait, as the legacy command does, and
// otherwise waits for it through libs/sdkgo.
func TestServiceTemplateRendersALongRunningOperation(t *testing.T) {
	start := `
		wait, err := c.CreateWidget(ctx, createReq)
		if err != nil {
			return err
		}
		if createSkipWait {
			operation, err := c.GetOperation(ctx, widgets.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
`
	testCases := []struct {
		name   string
		change func(*modularPlanner, *MethodJSON)
		wait   string
	}{
		{
			name:   "an operation that returns a message",
			change: func(*modularPlanner, *MethodJSON) {},
			wait: `		response, err := sdkgo.WaitOperation(ctx, "create", createTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}
`,
		},
		{
			name:   "an operation that returns nothing",
			change: startNothing,
			wait: `		return sdkgo.WaitOperationDone(ctx, "create", createTimeout, wait.Wait)
	}
`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			create := createWidgetWithoutTimestamp()
			get := startWidget(p, create)
			tc.change(p, create)
			src := renderService(t, testService(get, create), p, map[string]bool{"widgets": true})
			require.NotNil(t, create.Modular)
			modular := funcSource(t, src, "func newCreateModular() *cobra.Command")
			legacy := funcSource(t, src, "func newCreateLegacy() *cobra.Command")

			for _, line := range []string{
				"var createSkipWait bool",
				"var createTimeout time.Duration",
				`cmd.Flags().BoolVar(&createSkipWait, "no-wait", createSkipWait, ` +
					"`do not wait to reach DONE state`)",
				`cmd.Flags().DurationVar(&createTimeout, "timeout", 0, ` +
					"`maximum amount of time to reach DONE state`)",
			} {
				assert.Contains(t, modular, "\t"+line+"\n")
				assert.Contains(t, legacy, "\t"+line+"\n")
			}
			assert.Contains(t, modular, start+tc.wait)
			assert.NotContains(t, modular, "compute.")
		})
	}
}

// TestServiceTemplateParsesATimestampFlag checks that the modular constructor parses a
// timestamp flag into sdk-go's types.Time as the legacy constructor parses it into the
// classic SDK's.
func TestServiceTemplateParsesATimestampFlag(t *testing.T) {
	s := testServiceWithLegacyGet(createWidget(), listWidgets(), getWidget())
	src := renderService(t, s, testPlanner(), map[string]bool{"widgets": true})
	assert.Contains(t, src, "\ttypes \"github.com/databricks/sdk-go/core/types\"\n")
	legacy := funcSource(t, src, "func newCreateLegacy() *cobra.Command")
	modular := funcSource(t, src, "func newCreateModular() *cobra.Command")

	flag := "\tvar expireTimeParam string\n" +
		"\tcmd.Flags().StringVar(&expireTimeParam, \"expire-time\", expireTimeParam, ``)\n"
	assert.Contains(t, legacy, flag)
	assert.Contains(t, modular, flag)

	parse := "\t\tif expireTimeParam != \"\" {\n" +
		"\t\t\texpireTimeBytes := []byte(fmt.Sprintf(\"\\\"%s\\\"\", expireTimeParam))\n" +
		"\t\t\tvar expireTimeField TYPE\n" +
		"\t\t\terr = json.Unmarshal(expireTimeBytes, &expireTimeField)\n" +
		"\t\t\tif err != nil {\n" +
		"\t\t\t\treturn fmt.Errorf(\"invalid EXPIRE_TIME: %s\", expireTimeParam)\n" +
		"\t\t\t}\n" +
		"\t\t\tcreateReq.ExpireTime = &expireTimeField\n" +
		"\t\t}\n"
	assert.Contains(t, legacy, strings.Replace(parse, "TYPE", "sdktime.Time", 1))
	assert.Contains(t, modular, strings.Replace(parse, "TYPE", "types.Time", 1))
}

// TestServiceTemplateHidesThePaginationFlags checks that the modular constructor of a
// list command hides its pagination flags, with the help of its legacy constructor.
func TestServiceTemplateHidesThePaginationFlags(t *testing.T) {
	render := func(groups map[string]bool) string {
		pageToken := &FieldJSON{Name: "page_token", Entity: &EntityJSON{IsString: true}}
		pageSize := &FieldJSON{Name: "page_size", Entity: &EntityJSON{IsInt: true}}
		list := listWidgets()
		list.AllFields = []*FieldJSON{pageToken, pageSize}
		list.Pagination = &PaginationJSON{Token: &TokenJSON{PollField: pageToken}, Limit: pageSize}
		p := testPlanner()
		p.climod.Schemas["widgets/v1.ListWidgetsRequest"].Fields = map[string]*sdkgo.Field{
			"page_token": str("PageToken"),
			"page_size":  {Go: "PageSize", Pointer: true, Type: sdkgo.JSONTypeInteger},
		}
		p.climod.Methods["widgets/v1.ListWidgets"].Pagination = &climodPagination{
			Iterator: "ListWidgetsIter",
			Item:     "widgets/v1.Widget",
		}
		return renderService(t, testService(list), p, groups)
	}

	legacy := funcSource(t, render(nil), "func newList() *cobra.Command")
	for _, line := range []string{
		`cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, ` +
			"`Pagination token.`)",
		`cmd.Flags().IntVar(&listReq.PageSize, "page-size", listReq.PageSize, ` +
			"`Number of results per API page.`)",
	} {
		assert.Contains(t, legacy, "\t"+line+"\n")
	}

	modular := funcSource(t, render(map[string]bool{"widgets": true}),
		"func newListModular() *cobra.Command")
	for _, line := range []string{
		`cmd.Flags().IntVar(&listLimit, "limit", 0, ` + "`Maximum number of results to return.`)",
		`flags.PtrVar(cmd.Flags(), &listReq.PageToken, "page-token", ` + "`Pagination token.`)",
		`cmd.Flags().Lookup("page-token").Hidden = true`,
		`flags.PtrVar(cmd.Flags(), &listReq.PageSize, "page-size", ` +
			"`Number of results per API page.`)",
		`cmd.Flags().Lookup("page-size").Hidden = true`,
		"items := c.ListWidgetsIter(sdkgo.WithPaginationUserAgent(ctx), listReq)",
	} {
		assert.Contains(t, modular, "\t"+line+"\n")
	}
}

// TestServiceTemplateDecodesBase64IntoBytes checks that the modular constructor decodes
// the base64 text of a flag and of a positional argument into sdk-go's bytes fields with
// each field's decoder and refuses an empty required one, and that the legacy
// constructor sets the classic fields to the text.
func TestServiceTemplateDecodesBase64IntoBytes(t *testing.T) {
	p := testPlanner()
	m := createWidgetWithoutTimestamp()
	withBase64Fields(p, m)
	src := renderService(t, testService(m), p, map[string]bool{"widgets": true})

	modular := funcSource(t, src, "func newCreateModular() *cobra.Command")
	for _, line := range []string{
		`flags.Base64Var(cmd.Flags(), &createReq.Etag, "etag", ` +
			"``, flags.DecodeBase64OrBase64URL)",
		`cmd.Use = "create ID SCRIPT"`,
		"createReq.Script, err = flags.DecodeJacksonBase64(args[1])",
		`return fmt.Errorf("invalid SCRIPT: %w", err)`,
		// After the argument and --json, which can leave out the script.
		"if len(createReq.Script) == 0 {",
		`return errors.New("invalid script: must not be empty")`,
	} {
		assert.Contains(t, modular, "\t"+line+"\n")
	}

	legacy := funcSource(t, src, "func newCreateLegacy() *cobra.Command")
	for _, line := range []string{
		`cmd.Flags().StringVar(&createReq.Etag, "etag", createReq.Etag, ` + "``)",
		"createReq.Script = args[1]",
	} {
		assert.Contains(t, legacy, "\t"+line+"\n")
	}
}

// renderGroupMapping renders the mapping of s's modular constructors as
// planModularGroups does, with the bytes decoders of decoders.
func renderGroupMapping(
	s *ServiceJSON, doc *climodDoc, decoders map[string]string,
) ([]byte, error) {
	views := serviceJSONViews(s)
	return renderMapping(s, doc, views, jsonKeys(views), decoders)
}

// jsonPlan returns the plan of a command whose --json decodes root, a view of views.
func jsonPlan(root jsonView, views map[jsonView]*jsonViewFields) *MethodJSON {
	plan := &ModularPlan{JSONRoot: root, JSONViews: views}
	return &MethodJSON{Modular: &ModularJSON{ModularPlan: plan}}
}

// renderMapping leaves out the fields that a view omits, and a message that only an
// omitted field refers to.
func TestRenderMappingLeavesOutTheOmittedFields(t *testing.T) {
	doc := &climodDoc{Schemas: map[string]*sdkgo.Schema{
		"widgets/v1.Gadget": {Fields: map[string]*sdkgo.Field{
			"name": str("Name"),
			"part": {Go: "Part", Type: sdkgo.JSONTypeObject, Ref: "widgets/v1.Part"},
		}},
		"widgets/v1.Part": {Fields: map[string]*sdkgo.Field{"label": str("Label")}},
	}}
	root := jsonView{Climod: "widgets/v1.Gadget", Classic: "compute.Gadget"}
	s := &ServiceJSON{Name: "Widgets", Methods: []*MethodJSON{
		jsonPlan(root, map[jsonView]*jsonViewFields{root: {Omits: []string{"part"}}}),
	}}
	src, err := renderGroupMapping(s, doc, nil)
	require.NoError(t, err)
	assert.Contains(t, string(src), `"name": {Go: "Name", Pointer: true, Type: "string"},`)
	// The message of the omitted field is left out too.
	assert.NotContains(t, string(src), "part")
	assert.NotContains(t, string(src), "Part")
}

// A bytes field gets its decoder by the climod key of its message also when two views
// of the message take other keys in the mapping.
func TestRenderMappingGivesEachViewItsBytesDecoder(t *testing.T) {
	doc := &climodDoc{Schemas: map[string]*sdkgo.Schema{
		"widgets/v1.Gadget": {Fields: map[string]*sdkgo.Field{
			"etag": {Go: "Etag", Type: sdkgo.JSONTypeBytes},
		}},
	}}
	first := jsonView{Climod: "widgets/v1.Gadget", Classic: "compute.Gadget"}
	second := jsonView{Climod: "widgets/v1.Gadget", Classic: "compute.OtherGadget"}
	s := &ServiceJSON{Name: "Widgets", Methods: []*MethodJSON{
		jsonPlan(first, map[jsonView]*jsonViewFields{first: {}}),
		jsonPlan(second, map[jsonView]*jsonViewFields{second: {}}),
	}}
	src, err := renderGroupMapping(s, doc, map[string]string{
		"widgets/v1.Gadget.etag": "DecodeBase64OrBase64URL",
	})
	require.NoError(t, err)
	mapping := string(src)
	assert.Contains(t, mapping, `"github.com/databricks/cli/libs/flags"`)
	etag := `"etag": {Go: "Etag", Type: "bytes", Base64: flags.DecodeBase64OrBase64URL},`
	for _, key := range []string{
		"widgets/v1.Gadget as compute.Gadget", "widgets/v1.Gadget as compute.OtherGadget",
	} {
		assert.Contains(t, mapping,
			fmt.Sprintf("\t%q: {Fields: map[string]*sdkgo.Field{\n\t\t\t%s\n", key, etag))
	}
}

// TestServiceTemplateSendsAnEmptyRequiredMessage checks that the modular constructor
// gives a required message that nothing sets an empty message of its sdk-go type.
func TestServiceTemplateSendsAnEmptyRequiredMessage(t *testing.T) {
	p := testPlanner()
	create := createWidgetWithoutTimestamp()
	requireSpec(p, create, specMessage())
	src := renderService(t, testService(create), p, map[string]bool{"widgets": true})
	modular := funcSource(t, src, "func newCreateModular() *cobra.Command")
	assert.Contains(t, modular, "\t\t// A required message gets an empty one, "+
		"whose own fields stay unset.\n"+
		"\t\tif createReq.Spec == nil {\n"+
		"\t\t\tcreateReq.Spec = new(widgets.Part)\n\t\t}\n")
}

// TestServiceTemplateStartsAnOffsetListAtTheFirstPage checks that the modular list
// command of a list that pages by offset sets the classic SDK's first page before the
// iterator runs.
func TestServiceTemplateStartsAnOffsetListAtTheFirstPage(t *testing.T) {
	p := testPlanner()
	list := listWidgets()
	offsetList(p, list)
	src := renderService(t, testService(list), p, map[string]bool{"widgets": true})

	assert.Contains(t, funcSource(t, src, "func newListModular() *cobra.Command"),
		"\t\tsdkgo.SCIMFirstPage(&listReq.StartIndex, &listReq.Count)\n"+
			"\t\titems := c.ListWidgetsIter(sdkgo.WithPaginationUserAgent(ctx), listReq)\n")
}

// TestServiceTemplateSetsANestedPathParameter checks that the modular constructor sets a
// path parameter that sdk-go nests in a message, which it allocates first unless it is
// the body's.
func TestServiceTemplateSetsANestedPathParameter(t *testing.T) {
	p := testPlanner()
	nestWidgetID(p)
	src := renderService(t, testService(createWidgetWithoutTimestamp()), p,
		map[string]bool{"widgets": true})
	assert.Contains(t, funcSource(t, src, "func newCreateModular() *cobra.Command"),
		"\t\tif createReq.Widget == nil {\n"+
			"\t\t\tcreateReq.Widget = &widgets.Widget{}\n"+
			"\t\t}\n"+
			"\t\tcreateReq.Widget.Id = &args[0]\n")

	p = bodyPlanner()
	p.climod.Methods["widgets/v1.CreateWidget"].PathParams = []string{"widget.id"}
	src = renderService(t, testService(createWidgetWithBody()), p,
		map[string]bool{"widgets": true})
	create := funcSource(t, src, "func newCreateModular() *cobra.Command")
	assert.Contains(t, create, "\tcreateReq.Widget = &widgets.Widget{}\n")
	assert.NotContains(t, create, "if createReq.Widget == nil")
	// The argument replaces the id that --json gives the body.
	decode := strings.Index(create, "sdkgo.UnmarshalJSONFlag(&createJson, createReq.Widget")
	set := strings.Index(create, "\t\tcreateReq.Widget.Id = &args[0]\n")
	require.GreaterOrEqual(t, decode, 0)
	assert.Greater(t, set, decode)
}

// TestServiceTemplateReadsANestedPromptField checks that the name prompt of a modular
// command reads a name from a message of each item, which a response can leave out.
func TestServiceTemplateReadsANestedPromptField(t *testing.T) {
	p := testPlanner()
	s := testService(listWidgets(), getWidget())
	nestWidgetName(p, s)
	get := funcSource(t, renderService(t, s, p, map[string]bool{"widgets": true}),
		"func newGetModular() *cobra.Command")

	assert.Contains(t, get, "\t\t\tname := func(item *widgets.Widget) *string {\n"+
		"\t\t\t\tif item.Settings == nil {\n"+
		"\t\t\t\t\treturn nil\n"+
		"\t\t\t\t}\n"+
		"\t\t\t\treturn item.Settings.Name\n"+
		"\t\t\t}\n")
	assert.Contains(t, get,
		"\t\t\tid := func(item *widgets.Widget) *string { return item.Id }\n")
	assert.Contains(t, get,
		"\t\t\tnames, err := sdkgo.NameToIDMap(ctx, list, name, id, \"Settings.Name\")\n")
}

// TestServiceTemplateReadsAnInt64PromptID checks that the name prompt of a modular
// command reads an int64 id as an *int64, whose text sdkgo.NameToIDMap writes.
func TestServiceTemplateReadsAnInt64PromptID(t *testing.T) {
	p := testPlanner()
	int64WidgetID(p)
	s := testService(listWidgets(), getWidget())
	get := funcSource(t, renderService(t, s, p, map[string]bool{"widgets": true}),
		"func newGetModular() *cobra.Command")

	assert.Contains(t, get,
		"\t\t\tname := func(item *widgets.Widget) *string { return item.Name }\n")
	assert.Contains(t, get,
		"\t\t\tid := func(item *widgets.Widget) *int64 { return item.Id }\n")
	assert.Contains(t, get,
		"\t\t\tnames, err := sdkgo.NameToIDMap(ctx, list, name, id, \"Name\")\n")
}

// TestServiceTemplateSetsAnInt64FieldFromAnInt checks that the modular constructor sets an
// int64 field that cli_v1 holds in an int from a flag of the classic flag's type, and from
// a positional argument.
func TestServiceTemplateSetsAnInt64FieldFromAnInt(t *testing.T) {
	p := testPlanner()
	int64Size(p)
	groups := map[string]bool{"widgets": true}

	src := renderService(t, testService(createWidgetWithoutTimestamp()), p, groups)
	create := funcSource(t, src, "func newCreateModular() *cobra.Command")
	assert.Contains(t, create,
		"\t"+`flags.IntPtrVar(cmd.Flags(), &createReq.Size, "size", `+"``)\n")

	m := createWidgetWithoutTimestamp()
	positionalSize(m)
	src = renderService(t, testService(m), p, groups)
	create = funcSource(t, src, "func newCreateModular() *cobra.Command")
	for _, line := range []string{
		"var sizeArg int64",
		"_, err = fmt.Sscan(args[1], &sizeArg)",
		"createReq.Size = &sizeArg",
	} {
		assert.Contains(t, create, "\t"+line+"\n")
	}
}

// TestServiceTemplateFailsOnAnUnscannableArgument checks that the modular constructor of
// a command with a message and a list argument fails on them without --json, as the
// legacy constructor's fmt.Sscan does, and shares the legacy constructor's help and
// arguments check.
func TestServiceTemplateFailsOnAnUnscannableArgument(t *testing.T) {
	render := func(groups map[string]bool) string {
		p := testPlanner()
		create := createWidgetWithoutTimestamp()
		unscannableArgs(p, create)
		create.Request.HasRequiredRequestBodyFields = true
		create.Request.RequiredInUrlFields = []*FieldJSON{fieldNamed(create, "id")}
		create.Request.RequiredRequestBodyFields = []*FieldJSON{
			fieldNamed(create, "spec"),
			fieldNamed(create, "labels"),
		}
		return renderService(t, testService(create), p, groups)
	}
	legacy := funcSource(t, render(nil), "func newCreate() *cobra.Command")
	modular := funcSource(t, render(map[string]bool{"widgets": true}),
		"func newCreateModular() *cobra.Command")

	for i, name := range []string{"SPEC", "LABELS"} {
		arg := strconv.Itoa(i + 1)
		assert.Contains(t, legacy, "\t\t\t_, err = fmt.Sscan(args["+arg+"], &createReq.")
		assert.Contains(t, modular, "\t\tif !cmd.Flags().Changed(\"json\") {\n"+
			"\t\t\t// The legacy command's fmt.Sscan fails on a message or a list.\n"+
			"\t\t\treturn fmt.Errorf(\"invalid "+name+": %s\", args["+arg+"])\n"+
			"\t\t}\n")
	}
	assert.NotContains(t, modular, "fmt.Sscan(")

	surface := func(constructor string) string {
		start := strings.Index(constructor, "\tcmd.Use = ")
		end := strings.Index(constructor, "\tcmd.PreRunE = ")
		require.True(t, start >= 0 && end > start, constructor)
		return constructor[start:end]
	}
	assert.Contains(t, surface(legacy), `cmd.Use = "create ID SPEC LABELS"`)
	assert.Contains(t, surface(legacy), "provide only ID as positional arguments. "+
		"Provide 'spec', 'labels' in your JSON input")
	assert.Contains(t, surface(legacy), "check := root.ExactArgs(3)")
	assert.Equal(t, surface(legacy), surface(modular))
}

// TestPlanModularGroupsLeavesAnUnscannableEnumUnimported checks that a list of enums
// argument doesn't import its enum's package, which the constructor never names, and
// that a message argument gets no type either.
func TestPlanModularGroupsLeavesAnUnscannableEnumUnimported(t *testing.T) {
	p := testPlanner()
	create := createWidgetWithoutTimestamp()
	unscannableArgs(p, create)
	p.climod.Schemas["widgets/v1.CreateWidgetRequest"].Fields["labels"].Enum = "colors/v1.Color"
	p.climod.Enums["colors/v1.Color"] = &sdkgo.Enum{
		Go:     "Color",
		Values: []sdkgo.EnumValue{{Wire: "RED", Go: "Color_Red"}},
	}
	s := testService(create)

	_, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}},
		p, map[string]bool{"widgets": true}, serviceTemplate())
	require.NoError(t, err)
	require.NotNil(t, create.Modular)
	require.Len(t, create.Modular.Args, 3)
	for _, a := range create.Modular.Args[1:] {
		assert.True(t, a.Unscannable)
		assert.Empty(t, a.GoType)
		assert.False(t, a.Message)
	}
	assert.Equal(t, []ModularImport{
		{Alias: "widgets", Path: "github.com/databricks/sdk-go/widgets/v1"},
	}, s.ModularImports)
}

func TestRenderMappingNamesWhatClimodLacks(t *testing.T) {
	const gadgetKey, gone = "widgets/v1.Gadget", "widgets/v1.Gone"
	testCases := []struct {
		name  string
		field *sdkgo.Field
		err   string
	}{
		{
			name:  "a schema",
			field: &sdkgo.Field{Go: "Part", Type: sdkgo.JSONTypeObject, Ref: gone},
			err:   "climod has no schema widgets/v1.Gone",
		},
		{
			name:  "an enum",
			field: &sdkgo.Field{Go: "Kind", Type: sdkgo.JSONTypeString, Enum: gone},
			err:   "climod has no enum widgets/v1.Gone for field part of " + gadgetKey,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			gadget := &sdkgo.Schema{Fields: map[string]*sdkgo.Field{"part": tc.field}}
			doc := &climodDoc{Schemas: map[string]*sdkgo.Schema{gadgetKey: gadget}}
			root := jsonView{Climod: gadgetKey}
			s := &ServiceJSON{Name: "Widgets", Methods: []*MethodJSON{
				jsonPlan(root, map[jsonView]*jsonViewFields{root: {}}),
			}}
			_, err := renderGroupMapping(s, doc, nil)
			assert.EqualError(t, err, tc.err)
		})
	}
}
