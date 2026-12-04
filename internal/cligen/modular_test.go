package main

import (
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
