package main

import (
	"strings"
	"testing"

	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// renderSkeletonService renders service.go.tmpl for a service whose methods
// exercise the --generate-skeleton wiring, and returns the generated source.
func renderSkeletonService(t *testing.T) string {
	t.Helper()

	svc := &ServiceJSON{
		Name:      "TestService",
		Package:   &PackageRef{Name: "testpkg"},
		DocsGroup: "testgroup",
		Methods: []*MethodJSON{
			{
				// JSON command whose body is the whole request.
				Name:       "Create",
				CanUseJson: true,
				Request:    &EntityJSON{PascalName: "CreateRequest"},
				Response:   &EntityJSON{IsEmptyResponse: true},
			},
			{
				// JSON command whose body is a nested request field.
				Name:             "Update",
				CanUseJson:       true,
				Request:          &EntityJSON{PascalName: "UpdateRequest"},
				RequestBodyField: &FieldJSON{Name: "resource", Entity: &EntityJSON{PascalName: "Resource", IsObject: true}},
				AllFields:        []*FieldJSON{{Name: "resource", IsRequestBodyField: true, Entity: &EntityJSON{PascalName: "Resource", IsObject: true}}},
				Response:         &EntityJSON{IsEmptyResponse: true},
			},
			{
				// Non-JSON command must not get the flag.
				Name:       "Get",
				CanUseJson: false,
				Request:    &EntityJSON{PascalName: "GetRequest"},
				Response:   &EntityJSON{IsEmptyResponse: true},
			},
			{
				Name:       "HttpRequest",
				CanUseJson: true,
				Request:    &EntityJSON{PascalName: "HttpRequest"},
				Response:   &EntityJSON{IsEmptyResponse: true},
			},
		},
	}
	batch := &CommandsBlock{Services: []*ServiceJSON{svc}}
	require.NoError(t, batch.Resolve())

	tmpl := parseTemplate("service", "templates/service.go.tmpl")
	var sb strings.Builder
	require.NoError(t, tmpl.ExecuteTemplate(&sb, "service.go.tmpl", svc))
	return testdiff.NormalizeNewlines(sb.String())
}

func TestTemplateWiresGenerateSkeleton(t *testing.T) {
	src := renderSkeletonService(t)

	assert.Contains(t, src, "createCmd := newCreate()\n\t\troot.RegisterGenerateSkeleton[testpkg.CreateRequest](createCmd)\n\t\tcmd.AddCommand(createCmd)")
	assert.Contains(t, src, "root.RegisterGenerateSkeleton[testpkg.Resource](updateCmd)")
	assert.Contains(t, src, "updateJson.Unmarshal(&updateReq.Resource)")
}

func TestTemplateSkipsGenerateSkeletonForNonJSON(t *testing.T) {
	src := renderSkeletonService(t)

	assert.Equal(t, 2, strings.Count(src, "root.RegisterGenerateSkeleton["))
	assert.Contains(t, src, "cmd.AddCommand(newGet())")
	assert.Contains(t, src, "cmd.AddCommand(newHttpRequest())")
}

func TestRenderSkeletonOutputOnlyListsOutputOnlyFields(t *testing.T) {
	src, err := renderSkeletonOutputOnly(map[string]*clijson.SchemaJSON{
		"testpkg.Widget": {Fields: map[string]*clijson.SchemaFieldJSON{
			"update_time": {Behaviors: []string{"OUTPUT_ONLY"}},
			"name":        {Behaviors: []string{"IMMUTABLE"}},
			"id":          {Behaviors: []string{"IDENTIFIER", "OUTPUT_ONLY"}},
			"comment":     {},
			"path":        {Description: "Output only. The full resource path of the widget."},
			"secret_set":  {Description: "[Output-Only] Whether the secret is set."},
			"kind":        {Description: "[Output-only] The kind of the widget."},
			"snapshot":    {Description: "Read-only state of the widget at the time it ran."},
			"paused":      {Description: "Read only field that indicates whether the widget is paused."},
		}},
		"testpkg.CreateWidgetRequest": {Fields: map[string]*clijson.SchemaFieldJSON{
			"widget":    {Description: "Output-only fields are ignored."},
			"read_only": {Description: "Whether the widget is read only."},
		}},
		"testpkg.Settable": {Fields: map[string]*clijson.SchemaFieldJSON{
			"value": {Behaviors: []string{"OPTIONAL"}},
		}},
	})
	require.NoError(t, err)

	assert.Contains(t, string(src), "package root\n")
	assert.Contains(t, string(src), `"testpkg.Widget": {"id", "kind", "path", "paused", "secret_set", "snapshot", "update_time"},`)
	assert.NotContains(t, string(src), "testpkg.Settable")
	assert.NotContains(t, string(src), "testpkg.CreateWidgetRequest")
}

func TestTemplateSharesSkeletonAfterSDKSelection(t *testing.T) {
	src := renderWidgets(t, map[string]bool{"widgets": true})
	build := funcSource(t, src, "func buildCommand(ctx context.Context, cmd *cobra.Command)")
	assert.Contains(t, build, "createCmd := newCreate(ctx)\n\troot.RegisterGenerateSkeleton[compute.CreateWidget](createCmd)\n\tcmd.AddCommand(createCmd)")
	assert.Equal(t, 1, strings.Count(src, "root.RegisterGenerateSkeleton["))
	assert.NotContains(t, funcSource(t, src, "func newCreateModular() *cobra.Command"), "compute.")
	assert.NotContains(t, funcSource(t, src, "func newCreateLegacy() *cobra.Command"), "RegisterGenerateSkeleton")
}
