package canvas

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structvar"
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
	// The styles and the script are inlined as they are. The line endings
	// around them are those of the template, which git may check out with
	// "\r\n".
	assert.Contains(t, page, pageCSS)
	assert.Contains(t, page, pageJS)

	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(embeddedData(t, page)), &got))
	assert.Equal(t, "bundle summary", got["command"])
	assert.Equal(t, "1.2.3", got["cli_version"])
	assert.Equal(t, "</script><script>alert(1)</script>", got["bundle"].(map[string]any)["bundle"].(map[string]any)["name"])
	assert.NotContains(t, got, "plan")

	// A value cannot end the element that holds the data.
	assert.NotContains(t, embeddedData(t, page), "<")
}

// A plan can hold a sensitive value in plain text in the planned state, and
// nothing guarantees that the values of a change are redacted. The page embeds
// neither.
func TestRenderWithPlanLeavesOutSensitiveValues(t *testing.T) {
	plan := &deployplan.Plan{
		Plan: map[string]*deployplan.PlanEntry{
			"resources.secrets.api": {
				Action:      deployplan.Update,
				NewState:    &structvar.StructVarJSON{Value: json.RawMessage(`{"name":"api","value":"planned-secret"}`)},
				RemoteState: map[string]any{"name": "api", "value": "remote-secret"},
				Changes: deployplan.Changes{
					"value":   {Action: deployplan.Update, Old: "old-secret", New: "new-secret", Remote: "remote-secret"},
					"comment": {Action: deployplan.Update, Old: "before", New: "after"},
				},
			},
			"resources.jobs.foo": {
				Action:   deployplan.Create,
				NewState: &structvar.StructVarJSON{Value: json.RawMessage(`{"name":"planned-job-name"}`)},
			},
		},
	}

	var buf bytes.Buffer
	require.NoError(t, Render(&buf, Data{Command: "bundle plan", Bundle: map[string]any{}, Plan: plan}))
	page := buf.String()

	for _, secret := range []string{"planned-secret", "remote-secret", "old-secret", "new-secret"} {
		assert.NotContains(t, page, secret)
	}
	// The planned and the remote state are not drawn, so they are not embedded
	// for any resource.
	assert.NotContains(t, page, "planned-job-name")
	assert.NotContains(t, page, "new_state")
	assert.NotContains(t, page, "remote_state")

	var got struct {
		Plan struct {
			Plan map[string]struct {
				Action  string
				Changes map[string]struct{ Action, Old, New, Remote string }
			}
		}
	}
	require.NoError(t, json.Unmarshal([]byte(embeddedData(t, page)), &got))
	assert.Equal(t, "create", got.Plan.Plan["resources.jobs.foo"].Action)

	secret := got.Plan.Plan["resources.secrets.api"]
	assert.Equal(t, "update", secret.Action)
	assert.Equal(t, "[redacted]", secret.Changes["value"].Old)
	assert.Equal(t, "[redacted]", secret.Changes["value"].New)
	assert.Equal(t, "[redacted]", secret.Changes["value"].Remote)
	assert.Equal(t, "before", secret.Changes["comment"].Old)
	assert.Equal(t, "after", secret.Changes["comment"].New)
}

// The plan does not redact a credential that is given in plain text. The page
// leaves it out, also where it is inside a block that is added as a whole.
func TestRenderWithPlanLeavesOutPlaintextCredentials(t *testing.T) {
	type openAIConfig struct {
		APIKey string `json:"openai_api_key_plaintext"`
		Base   string `json:"openai_api_base"`
	}
	plan := &deployplan.Plan{
		Plan: map[string]*deployplan.PlanEntry{
			"resources.model_serving_endpoints.chat": {
				Action: deployplan.Update,
				Changes: deployplan.Changes{
					"config.served_entities[0].external_model.openai_config.openai_api_key_plaintext": {
						Action: deployplan.Update, Old: "old-key", New: "new-key",
					},
					"config.served_entities[1]": {
						Action: deployplan.Update,
						New: map[string]any{
							"name": "second",
							"external_model": map[string]any{
								"openai_config": openAIConfig{APIKey: "nested-key", Base: "https://api.test"},
							},
						},
					},
					"config.traffic_config.routes[0].traffic_percentage": {
						Action: deployplan.Update, Old: 100, New: 50,
					},
				},
			},
		},
	}

	var buf bytes.Buffer
	require.NoError(t, Render(&buf, Data{Command: "bundle plan", Bundle: map[string]any{}, Plan: plan}))
	page := buf.String()

	for _, key := range []string{"old-key", "new-key", "nested-key"} {
		assert.NotContains(t, page, key)
	}

	var got struct {
		Plan struct {
			Plan map[string]struct {
				Changes map[string]struct{ Old, New any }
			}
		}
	}
	require.NoError(t, json.Unmarshal([]byte(embeddedData(t, page)), &got))
	changes := got.Plan.Plan["resources.model_serving_endpoints.chat"].Changes

	key := changes["config.served_entities[0].external_model.openai_config.openai_api_key_plaintext"]
	assert.Equal(t, "[redacted]", key.Old)
	assert.Equal(t, "[redacted]", key.New)

	// The rest of the block is still there.
	assert.Equal(t, map[string]any{
		"name": "second",
		"external_model": map[string]any{
			"openai_config": map[string]any{
				"openai_api_key_plaintext": "[redacted]",
				"openai_api_base":          "https://api.test",
			},
		},
	}, changes["config.served_entities[1]"].New)

	percentage := changes["config.traffic_config.routes[0].traffic_percentage"]
	assert.InDelta(t, 100, percentage.Old, 0)
	assert.InDelta(t, 50, percentage.New, 0)
}

func TestMaskKeepsWhatCarriesNoSecret(t *testing.T) {
	assert.Nil(t, mask(nil))
	assert.Empty(t, mask(""))
	assert.Equal(t, "[redacted]", mask("value"))
	assert.Equal(t, "[redacted]", mask(42))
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

// A resource type that is in no lane still shows up, in the lane for
// everything else. This keeps the lanes complete, so that lane stays empty.
func TestEveryResourceTypeHasALane(t *testing.T) {
	supported := config.SupportedResources()

	laneOf := map[string]string{}
	for _, l := range lanes {
		for _, name := range l.Types {
			assert.Contains(t, supported, name, "lane %s lists %s, which is not a resource type", l.ID, name)
			assert.NotContains(t, laneOf, name, "%s is in more than one lane", name)
			laneOf[name] = l.ID
		}
	}

	for name := range supported {
		// Types the CLI keeps for itself are not drawn.
		if strings.HasPrefix(name, "internal_") {
			continue
		}
		assert.Contains(t, laneOf, name, "%s is in no lane of lanes.go", name)
	}
}

func TestEveryLaneHasAColor(t *testing.T) {
	for _, l := range lanes {
		assert.Contains(t, pageCSS, "--lane-"+l.ID+": #", "no color for lane %s in canvas.css", l.ID)
	}
}

func TestPageEmbedsLanesWithTheLabelsOfTheirTypes(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, Render(&buf, Data{Bundle: map[string]any{}}))

	var got struct {
		Lanes []struct {
			ID    string
			Row   string
			Types []struct{ Name, Label string }
		}
	}
	require.NoError(t, json.Unmarshal([]byte(embeddedData(t, buf.String())), &got))
	require.Len(t, got.Lanes, len(lanes))

	assert.Equal(t, "lakeflow", got.Lanes[1].ID)
	assert.Equal(t, "top", got.Lanes[1].Row)
	assert.Equal(t, "pipelines", got.Lanes[1].Types[0].Name)
	assert.Equal(t, "Pipeline", got.Lanes[1].Types[0].Label)

	for _, l := range got.Lanes {
		for _, typ := range l.Types {
			assert.NotEmpty(t, typ.Label, "no label for %s", typ.Name)
		}
	}
}
