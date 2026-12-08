package generate

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertAppToValue(test *testing.T) {
	tests := []struct {
		name           string
		appJSON        string
		sourceCodePath string
		expected       map[string]any
	}{
		{
			name: "writable settings and deployment config",
			appJSON: `{
				"name":"example","description":"Existing app",
				"compute_size":"LARGE","compute_min_instances":0,"compute_max_instances":4,
				"forward_user_access_token":false,"user_api_scopes":["jobs"],"usage_policy_id":"usage-policy",
				"telemetry_export_destinations":[{"unity_catalog":{"logs_table":"main.observability.logs","metrics_table":"main.observability.metrics","traces_table":"main.observability.traces"}}],
				"resources":[{"name":"warehouse","sql_warehouse":{"id":"warehouse-id","permission":"CAN_USE"}}],
				"config":{"command":["python","worker.py"],"env":[{"name":"API_TOKEN"}]},
				"lifecycle":{"started":true}
			}`,
			sourceCodePath: "../src/app",
			expected: map[string]any{
				"name":                      "example",
				"description":               "Existing app",
				"compute_size":              "LARGE",
				"compute_min_instances":     int64(0),
				"compute_max_instances":     int64(4),
				"forward_user_access_token": false,
				"user_api_scopes":           []any{"jobs"},
				"usage_policy_id":           "usage-policy",
				"source_code_path":          "../src/app",
				"telemetry_export_destinations": []any{map[string]any{
					"unity_catalog": map[string]any{
						"logs_table":    "main.observability.logs",
						"metrics_table": "main.observability.metrics",
						"traces_table":  "main.observability.traces",
					},
				}},
				"resources": []any{map[string]any{
					"name": "warehouse",
					"sql_warehouse": map[string]any{
						"id":         "warehouse-id",
						"permission": "CAN_USE",
					},
				}},
				"config": map[string]any{
					"command": []any{"python", "worker.py"},
					"env":     []any{map[string]any{"name": "API_TOKEN"}},
				},
				"lifecycle": map[string]any{"started": true},
			},
		},
		{
			name:           "budget policy and stopped lifecycle",
			appJSON:        `{"name":"example","budget_policy_id":"budget-policy","lifecycle":{"started":false}}`,
			sourceCodePath: "../src/app",
			expected: map[string]any{
				"name":             "example",
				"budget_policy_id": "budget-policy",
				"source_code_path": "../src/app",
				"lifecycle":        map[string]any{"started": false},
			},
		},
		{
			name:           "space membership",
			appJSON:        `{"name":"example","space":"spaces/example"}`,
			sourceCodePath: "../src/app",
			expected: map[string]any{
				"name":             "example",
				"space":            "spaces/example",
				"source_code_path": "../src/app",
			},
		},
		{
			name: "output fields and stale sources are excluded",
			appJSON: `{
				"name":"example","id":"server-id","url":"https://app.test",
				"creator":"creator@example.test","updater":"updater@example.test","create_time":"created","update_time":"updated",
				"compute_status":{"state":"ACTIVE"},"app_status":{"state":"RUNNING"},
				"active_deployment":{"command":["python","active.py"]},"pending_deployment":{"command":["python","pending.py"]},
				"source_code_path":"/Workspace/original","default_source_code_path":"/Workspace/default",
				"git_source":{"branch":"ignored"},"default_git_source":{"branch":"also-ignored"},
				"effective_budget_policy_id":"effective-budget","effective_usage_policy_id":"effective-usage","effective_user_api_scopes":["identity"],
				"effective_resources":[{"name":"inherited"}],"thumbnail_url":"https://image.test/thumbnail.png",
				"oauth2_app_client_id":"oauth-client","oauth2_app_integration_id":"oauth-integration",
				"service_principal_client_id":"sp-client","service_principal_id":9007199254740993,"service_principal_name":"service-principal"
			}`,
			sourceCodePath: "../src/app",
			expected: map[string]any{
				"name":             "example",
				"source_code_path": "../src/app",
			},
		},
		{
			name: "literal references are escaped once",
			appJSON: `{
				"name":"example","description":"${var.literal} and $${var.escaped}",
				"config":{"command":["${var.command}","$${var.escaped}"],"env":[{"name":"API_TOKEN"}]}
			}`,
			sourceCodePath: "../${var.folder}/$${var.escaped}",
			expected: map[string]any{
				"name":             "example",
				"description":      "$${var.literal} and $$${var.escaped}",
				"source_code_path": "../$${var.folder}/$$${var.escaped}",
				"config": map[string]any{
					"command": []any{"$${var.command}", "$$${var.escaped}"},
					"env":     []any{map[string]any{"name": "API_TOKEN"}},
				},
			},
		},
	}
	for _, testCase := range tests {
		test.Run(testCase.name, func(test *testing.T) {
			var app dresources.AppRemote
			require.NoError(test, json.Unmarshal([]byte(testCase.appJSON), &app))
			before, err := json.Marshal(&app)
			require.NoError(test, err)
			value, err := ConvertAppToValue(&app, testCase.sourceCodePath)
			require.NoError(test, err)
			assert.Equal(test, testCase.expected, value.AsAny())
			after, err := json.Marshal(&app)
			require.NoError(test, err)
			assert.Equal(test, before, after)
		})
	}
}

func TestConvertAppToValueGitSources(test *testing.T) {
	tests := []struct {
		name           string
		source         *apps.GitSource
		defaultSource  *apps.GitSource
		autoDeploy     bool
		expectedSource map[string]any
	}{
		{
			name: "configured branch takes precedence and is sanitized",
			source: &apps.GitSource{
				Branch:         "main",
				Tag:            "ignored-tag",
				Commit:         "ignored-commit",
				SourceCodePath: "src/app",
				ResolvedCommit: "resolved-commit",
				GitRepository:  &apps.GitRepository{Url: "https://git.test/nested", Provider: "gitHub"},
			},
			defaultSource:  &apps.GitSource{Branch: "ignored-default"},
			expectedSource: map[string]any{"branch": "main", "source_code_path": "src/app"},
		},
		{
			name:           "configured tag",
			source:         &apps.GitSource{Tag: "v1", Commit: "ignored-commit"},
			expectedSource: map[string]any{"tag": "v1"},
		},
		{
			name:           "configured commit",
			source:         &apps.GitSource{Commit: "commit"},
			expectedSource: map[string]any{"commit": "commit"},
		},
		{
			name: "default branch is sanitized and escaped",
			defaultSource: &apps.GitSource{
				Branch:         "${var.branch}",
				SourceCodePath: "src/${var.folder}",
				ResolvedCommit: "resolved-commit",
				GitRepository:  &apps.GitRepository{Url: "https://git.test/nested", Provider: "gitHub"},
			},
			expectedSource: map[string]any{"branch": "$${var.branch}", "source_code_path": "src/$${var.folder}"},
		},
		{
			name:           "default tag",
			defaultSource:  &apps.GitSource{Tag: "v1"},
			expectedSource: map[string]any{"tag": "v1"},
		},
		{
			name:           "default commit",
			defaultSource:  &apps.GitSource{Commit: "commit"},
			expectedSource: map[string]any{"commit": "commit"},
		},
		{
			name:           "source path without a reference",
			source:         &apps.GitSource{SourceCodePath: "src/app"},
			expectedSource: map[string]any{"source_code_path": "src/app"},
		},
		{
			name:       "no source and auto deploy enabled",
			autoDeploy: true,
		},
		{
			name:          "empty configured source does not use the default",
			source:        &apps.GitSource{},
			defaultSource: &apps.GitSource{Branch: "ignored-default"},
		},
	}
	for _, testCase := range tests {
		test.Run(testCase.name, func(test *testing.T) {
			app := &dresources.AppRemote{App: apps.App{
				Name: "example",
				GitRepository: &apps.GitRepository{
					Url:             "https://git.test/example/app",
					Provider:        "gitHub",
					AutoDeploy:      testCase.autoDeploy,
					ForceSendFields: []string{"AutoDeploy"},
				},
				GitSource:        testCase.source,
				DefaultGitSource: testCase.defaultSource,
				SourceCodePath:   "/Workspace/original",
				ForceSendFields:  []string{"SourceCodePath"},
			}}
			before, err := json.Marshal(app)
			require.NoError(test, err)
			value, err := ConvertAppToValue(app, "../not-downloaded")
			require.NoError(test, err)
			expected := map[string]any{
				"name": "example",
				"git_repository": map[string]any{
					"url":         "https://git.test/example/app",
					"provider":    "gitHub",
					"auto_deploy": testCase.autoDeploy,
				},
			}
			if testCase.expectedSource != nil {
				expected["git_source"] = testCase.expectedSource
			}
			assert.Equal(test, expected, value.AsAny())
			assert.Equal(test, []string{"SourceCodePath"}, app.ForceSendFields)
			after, err := json.Marshal(app)
			require.NoError(test, err)
			assert.Equal(test, before, after)
		})
	}
}
