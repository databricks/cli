// ReplayTFState sets up a Terraform-shaped deployment for the migrate suites by replaying a
// recorded Terraform deploy against the test server and writing its state with the new ids.

package acceptance_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/testserver"

	"github.com/stretchr/testify/require"
)

var (
	replayIDFields    = []string{"job_id", "pipeline_id", "dashboard_id", "experiment_id", "cluster_id", "full_name", "id", "name"}
	replayNameFields  = []string{"name", "display_name", "full_name", "cluster_name"}
	replayBackendUUID = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}`) })
)

type recordedTFRequest struct {
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Q      map[string]any `json:"q"`
	Body   any            `json:"body"`
}

func decodeJSONUseNumber(raw string, dst any) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dst)
}

func isBackendValue(v any) bool {
	if v == nil {
		return false
	}
	s := fmt.Sprint(v)
	if replayBackendUUID().MatchString(s) || strings.HasPrefix(s, "s3://") {
		return true
	}
	if len(s) < 15 {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// idMapping maps old ids to new ones in insertion order, as replay_tfstate.py's dict does: an id
// may contain another (a UUID inside an s3:// path), so the order of replacement matters.
type idMapping struct {
	keys []string
	ids  map[string]string
}

func (m *idMapping) set(old, newID string) {
	if m.ids == nil {
		m.ids = map[string]string{}
	}
	if _, ok := m.ids[old]; !ok {
		m.keys = append(m.keys, old)
	}
	m.ids[old] = newID
}

func applyIDMap(text string, idMap *idMapping) string {
	for _, old := range idMap.keys {
		text = strings.ReplaceAll(text, old, idMap.ids[old])
	}
	return text
}

func (vr *variantRun) replayAPI(client *http.Client, method, path string, body any) map[string]any {
	vr.t.Helper()
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(vr.t, err)
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(vr.ctx, strings.ToUpper(method), strings.TrimRight(vr.host, "/")+path, bodyReader)
	require.NoError(vr.t, err)
	req.Header.Set("Authorization", "Bearer "+vr.token)
	req.Header.Set("User-Agent", "replay_tfstate")
	// Setup, not the CLI under test: keep it out of fault injection (testserver.NoFaultHeader).
	req.Header.Set(testserver.NoFaultHeader, "1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	require.NoError(vr.t, err)
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	require.NoError(vr.t, err)
	require.Lessf(vr.t, resp.StatusCode, 400, "replay_tfstate: %s %s failed: HTTP %d\n%s", method, path, resp.StatusCode, string(respBytes))

	if strings.TrimSpace(string(respBytes)) == "" {
		return map[string]any{}
	}
	var parsed map[string]any
	require.NoError(vr.t, decodeJSONUseNumber(string(respBytes), &parsed))
	return parsed
}

func (vr *variantRun) ReplayTFState(requestsFile, tfstateFile string) {
	vr.t.Helper()
	reqRawBytes, err := os.ReadFile(requestsFile)
	require.NoError(vr.t, err)
	stateRawBytes, err := os.ReadFile(tfstateFile)
	require.NoError(vr.t, err)

	reqRaw := string(reqRawBytes)
	stateRaw := string(stateRawBytes)

	if vr.uniqueName != "" {
		reqRaw = strings.ReplaceAll(reqRaw, "[UNIQUE_NAME]", vr.uniqueName)
		stateRaw = strings.ReplaceAll(stateRaw, "[UNIQUE_NAME]", vr.uniqueName)
	}
	host := strings.TrimRight(vr.host, "/")
	if host != "" {
		reqRaw = strings.ReplaceAll(reqRaw, "[DATABRICKS_URL]", host)
	}

	var requests []recordedTFRequest
	require.NoError(vr.t, decodeJSONUseNumber(reqRaw, &requests))

	var tfstate struct {
		Resources []struct {
			Mode      string `json:"mode"`
			Instances []struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"instances"`
		} `json:"resources"`
	}
	require.NoError(vr.t, decodeJSONUseNumber(stateRaw, &tfstate))

	nameToAttrs := make(map[string]map[string]any)
	for _, res := range tfstate.Resources {
		if res.Mode != "managed" || len(res.Instances) == 0 {
			continue
		}
		attrs := res.Instances[0].Attributes
		if _, ok := attrs["id"]; !ok {
			continue
		}
		for _, nf := range replayNameFields {
			if v, ok := attrs[nf]; ok && v != nil && fmt.Sprint(v) != "" {
				// Keyed lowercased: UC lowercases names (a schema created as MySchema is stored as
				// myschema), so the tfstate may hold the lowercased form of the name the create
				// request sent.
				nameToAttrs[strings.ToLower(fmt.Sprint(v))] = attrs
			}
		}
	}

	client := &http.Client{Transport: vr.server.RoundTripper()}
	idMap := &idMapping{}

	for _, req := range requests {
		path := applyIDMap(req.Path, idMap)
		if len(req.Q) > 0 {
			vals := url.Values{}
			for k, rawVal := range req.Q {
				if list, ok := rawVal.([]any); ok {
					for _, item := range list {
						vals.Add(k, applyIDMap(fmt.Sprint(item), idMap))
					}
				} else {
					vals.Add(k, applyIDMap(fmt.Sprint(rawVal), idMap))
				}
			}
			path += "?" + vals.Encode()
		}

		body := req.Body
		if body != nil {
			b, err := json.Marshal(body)
			require.NoError(vr.t, err)
			mapped := applyIDMap(string(b), idMap)
			require.NoError(vr.t, decodeJSONUseNumber(mapped, &body))
		}

		resp := vr.replayAPI(client, req.Method, path, body)

		var createName string
		if bodyMap, ok := body.(map[string]any); ok {
			for _, nf := range replayNameFields {
				if v, ok := bodyMap[nf]; ok && v != nil && fmt.Sprint(v) != "" {
					createName = fmt.Sprint(v)
					break
				}
			}
		}

		// Only the lookup is case-insensitive; requests keep the name as sent, since some names
		// (MLflow registered models) are matched exactly.
		createKey := strings.ToLower(createName)
		if req.Method == http.MethodPost && createName != "" {
			if attrs, ok := nameToAttrs[createKey]; ok {
				if strings.ToLower(fmt.Sprint(attrs["id"])) != createKey {
					var newID string
					var found bool
					for _, f := range replayIDFields {
						if v, ok := resp[f]; ok && v != nil {
							newID = fmt.Sprint(v)
							found = true
							break
						}
					}
					require.Truef(vr.t, found, "replay_tfstate: no id in response to %s: %v", req.Path, resp)
					idMap.set(fmt.Sprint(attrs["id"]), newID)
				} else {
					minted := resp["id"]
					if minted == nil && strings.HasSuffix(req.Path, "/mlflow/registered-models/create") {
						g := vr.replayAPI(client, http.MethodGet, "/api/2.0/mlflow/databricks/registered-models/get?name="+url.QueryEscape(createName), nil)
						if rm, ok := g["registered_model_databricks"].(map[string]any); ok {
							minted = rm["id"]
						}
					}
					if isBackendValue(minted) {
						for k, v := range attrs {
							if k != "id" && isBackendValue(v) {
								idMap.set(fmt.Sprint(v), fmt.Sprint(minted))
							}
						}
					}
				}
				for k, v := range resp {
					if old, ok := attrs[k]; ok && old != nil && fmt.Sprint(old) != fmt.Sprint(v) && isBackendValue(old) {
						idMap.set(fmt.Sprint(old), fmt.Sprint(v))
					}
				}
			}
		}
	}

	outDir := filepath.Join(vr.tmpDir, ".databricks", "bundle", "default", "terraform")
	require.NoError(vr.t, os.MkdirAll(outDir, 0o755))
	localPath := filepath.Join(outDir, "terraform.tfstate")
	writtenState := applyIDMap(stateRaw, idMap)
	require.NoError(vr.t, os.WriteFile(localPath, []byte(writtenState), 0o600))

	valOut := vr.MustCLI("bundle", "validate", "--output", "json")
	var valResp struct {
		Workspace struct {
			StatePath string `json:"state_path"`
		} `json:"workspace"`
	}
	require.NoError(vr.t, json.Unmarshal([]byte(valOut), &valResp))
	stateDir := valResp.Workspace.StatePath
	require.NotEmpty(vr.t, stateDir)

	vr.replayAPI(client, http.MethodPost, "/api/2.0/workspace/mkdirs", map[string]any{"path": stateDir})
	encoded := base64.StdEncoding.EncodeToString([]byte(writtenState))
	vr.replayAPI(client, http.MethodPost, "/api/2.0/workspace/import", map[string]any{
		"path":      stateDir + "/terraform.tfstate",
		"format":    "AUTO",
		"content":   encoded,
		"overwrite": true,
	})
}
