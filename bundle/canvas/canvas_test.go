package canvas

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// embeddedData returns the JSON that page carries in its data element.
func embeddedData(t *testing.T, page string) string {
	t.Helper()
	_, after, found := strings.Cut(page, `<script type="application/json" id="bundle-data">`)
	require.True(t, found)
	data, _, found := strings.Cut(after, "</script>")
	require.True(t, found)
	return strings.TrimSpace(data)
}

func TestRenderEmbedsData(t *testing.T) {
	var buf bytes.Buffer
	err := Render(&buf, Data{
		Command:    "bundle summary",
		CLIVersion: "1.2.3",
		Bundle: map[string]any{
			"bundle": map[string]any{"name": "</script><script>alert(1)</script>"},
		},
	})
	require.NoError(t, err)
	page := buf.String()

	assert.True(t, strings.HasPrefix(page, "<!doctype html>"))
	assert.NotContains(t, page, "/*__")

	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(embeddedData(t, page)), &got))
	assert.Equal(t, "bundle summary", got["command"])
	assert.Equal(t, "1.2.3", got["cli_version"])
	assert.Equal(t, "</script><script>alert(1)</script>", got["bundle"].(map[string]any)["bundle"].(map[string]any)["name"])
	assert.NotContains(t, got, "plan")

	// A value cannot end the element that holds the data.
	assert.NotContains(t, embeddedData(t, page), "<")
}

func TestRenderWithPlan(t *testing.T) {
	var buf bytes.Buffer
	err := Render(&buf, Data{
		Command: "bundle plan",
		Bundle:  map[string]any{},
		Plan:    map[string]any{"plan": map[string]any{"resources.jobs.foo": map[string]any{"action": "create"}}},
	})
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(embeddedData(t, buf.String())), &got))
	assert.Contains(t, got, "plan")
}

// The page has to work from a file on a laptop without a network.
func TestPageLoadsNothing(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, Render(&buf, Data{Bundle: map[string]any{}}))
	page := buf.String()

	external := regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?(https?:)?//|<link\b|@import|url\(\s*["']?(https?:)?//|\bfetch\(|XMLHttpRequest|\bimport\(`)
	assert.Empty(t, external.FindAllString(page, -1))
}

// An inlined script ends at the first "</script", wherever it is.
func TestScriptsCanBeInlined(t *testing.T) {
	assert.NotContains(t, strings.ToLower(pageJS), "</script")
	assert.NotContains(t, strings.ToLower(pageCSS), "</style")
}

// A resource type without a row still shows up, in the lane for everything else.
// This keeps the table complete, so that lane stays empty.
func TestEveryResourceTypeHasALane(t *testing.T) {
	for name := range config.SupportedResources() {
		// Types the CLI keeps for itself are not drawn.
		if strings.HasPrefix(name, "internal_") {
			continue
		}
		row := regexp.MustCompile(`(?m)^    ` + regexp.QuoteMeta(name) + `: \{ label: `)
		assert.Regexp(t, row, pageJS, "no row for %s in TYPES of canvas.js", name)
	}
}
