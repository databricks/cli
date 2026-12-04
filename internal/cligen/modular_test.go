package main

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/sdkgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceImportsNameEachPackage(t *testing.T) {
	imports := newServiceImports(&ServiceJSON{Package: &PackageRef{Name: "compute"}})
	assert.Equal(t, "clusterpolicies.Policy", imports.qualify("clusterpolicies/v2.Policy"))
	assert.Equal(t, "clusterpolicies.ListPoliciesRequest",
		imports.qualify("clusterpolicies/v2.ListPoliciesRequest"))
	// The classic package and the template's imports keep their names.
	assert.Equal(t, "computev1", imports.alias("compute/v1"))
	assert.Equal(t, "flagsv3", imports.alias("flags/v3"))
	assert.Equal(t, []ModularImport{
		{Alias: "clusterpolicies", Path: "github.com/databricks/sdk-go/clusterpolicies/v2"},
		{Alias: "computev1", Path: "github.com/databricks/sdk-go/compute/v1"},
		{Alias: "flagsv3", Path: "github.com/databricks/sdk-go/flags/v3"},
	}, imports.list())
}

func TestStringPointer(t *testing.T) {
	assert.Equal(t, "item.Name", stringPointer("item", str("Name")))
	value := &sdkgo.Field{Go: "Name", Type: sdkgo.JSONTypeString}
	assert.Equal(t, "&item.Name", stringPointer("item", value))
}

func TestPlanModularGroups(t *testing.T) {
	modularGroups["widgets"] = true
	t.Cleanup(func() { delete(modularGroups, "widgets") })
	create, list, get := createWidgetWithoutTimestamp(), listWidgets(), getWidget()
	s := testService(create, list, get)

	files, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}}, testPlanner())
	require.NoError(t, err)

	assert.Equal(t, []ModularImport{
		{Alias: "widgets", Path: "github.com/databricks/sdk-go/widgets/v1"},
	}, s.ModularImports)

	mod := create.Modular
	require.NotNil(t, mod)
	assert.Equal(t, "widgets.CreateWidgetRequest", create.ModularRequest)
	assert.Equal(t, "w", mod.Client)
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

	// The get command's name prompt has no name and id fields, so it stays legacy, and
	// still gets its modular override hooks.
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
}

func TestPlanModularGroupsSkipsOtherGroups(t *testing.T) {
	create := createWidgetWithoutTimestamp()
	s := testService(create)
	files, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}}, testPlanner())
	require.NoError(t, err)
	assert.Empty(t, files)
	assert.Nil(t, create.Modular)
	assert.Empty(t, create.ModularRequest)
	assert.Empty(t, s.ModularImports)
}

// renderWidgets plans the widgets service for the groups in modularGroups and returns
// its rendered command file.
func renderWidgets(t *testing.T) string {
	s := testService(createWidgetWithoutTimestamp(), listWidgets(), getWidget())
	_, err := planModularGroups(&CommandsBlock{Services: []*ServiceJSON{s}}, testPlanner())
	require.NoError(t, err)
	var sb strings.Builder
	tmpl := parseTemplate("service", "templates/service.go.tmpl")
	require.NoError(t, tmpl.ExecuteTemplate(&sb, "service.go.tmpl", s))
	src, err := formatSource([]byte(stripTrailingWhitespace(sb.String())))
	require.NoError(t, err)
	return string(src)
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
	modularGroups["widgets"] = true
	t.Cleanup(func() { delete(modularGroups, "widgets") })
	src := renderWidgets(t)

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

	list := funcSource(t, src, "func newListModular() *cobra.Command")
	for _, line := range []string{
		"response, err := c.ListWidgets(sdkgo.WithPaginationUserAgent(ctx), listReq)",
		"items := sdkgo.Page(response, err, func(r *widgets.ListWidgetsResponse) " +
			"[]widgets.Widget { return r.Widgets })",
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

// TestServiceTemplateKeepsTheLegacyConstructor checks that a command of a group in
// modularGroups has the legacy constructor that it has outside of them.
func TestServiceTemplateKeepsTheLegacyConstructor(t *testing.T) {
	classic := renderWidgets(t)
	assert.NotContains(t, classic, "Modular")

	modularGroups["widgets"] = true
	t.Cleanup(func() { delete(modularGroups, "widgets") })
	modular := renderWidgets(t)

	for _, name := range []string{"Create", "List"} {
		want := funcSource(t, classic, "func new"+name+"() *cobra.Command")
		got := funcSource(t, modular, "func new"+name+"Legacy() *cobra.Command")
		assert.Equal(t, want, strings.Replace(got, name+"Legacy()", name+"()", 1), name)
	}
	assert.Equal(t,
		funcSource(t, classic, "func newGet() *cobra.Command"),
		funcSource(t, modular, "func newGet() *cobra.Command"))
}
