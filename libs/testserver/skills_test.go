package testserver_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const skillsTestManifest = "---\nname: hello\ndescription: Says hello.\n---\n\n# Hello\n"

func skillsTestServer(t *testing.T) string {
	t.Helper()
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	return server.URL
}

func skillsTestCreate(t *testing.T, baseURL, id string) catalog.Skill {
	t.Helper()
	code, body := doRequest(t, http.MethodPost, baseURL+"/api/2.1/unity-catalog/skills?parent=schemas/main.default&skill_id="+id, `{"skill":{"comment":"c"}}`)
	require.Equal(t, http.StatusOK, code, body)
	var skill catalog.Skill
	require.NoError(t, json.Unmarshal([]byte(body), &skill))
	return skill
}

// skillsTestMkdir creates a skill's bundle root, which the create doesn't.
func skillsTestMkdir(t *testing.T, baseURL, id string) {
	t.Helper()
	code, body := doRequest(t, http.MethodPut, baseURL+"/api/2.0/fs/directories/Skills/main/default/"+id, "")
	require.Equal(t, http.StatusOK, code, body)
}

func TestSkillsCreateFinalizeGetDelete(t *testing.T) {
	baseURL := skillsTestServer(t)

	skill := skillsTestCreate(t, baseURL, "My-Skill")
	assert.Equal(t, "skills/main.default.my-skill", skill.Name, "the service stores the name in lowercase")
	assert.Equal(t, "c", skill.Comment)
	assert.Empty(t, skill.BundleName, "unset until FinalizeSkill succeeds")

	// On a workspace the bundle root isn't a directory right after the create.
	code, _ := doRequest(t, http.MethodHead, baseURL+"/api/2.0/fs/directories/Skills/main/default/my-skill", "")
	assert.Equal(t, http.StatusNotFound, code)
	skillsTestMkdir(t, baseURL, "my-skill")

	code, body := doRequest(t, http.MethodPut, baseURL+"/api/2.0/fs/files/Skills/main/default/my-skill/SKILL.md", skillsTestManifest)
	require.Equal(t, http.StatusOK, code, body)

	code, body = doRequest(t, http.MethodPost, baseURL+"/api/2.1/unity-catalog/skills/main.default.my-skill/finalize", "")
	require.Equal(t, http.StatusOK, code, body)
	var finalized catalog.Skill
	require.NoError(t, json.Unmarshal([]byte(body), &finalized))
	assert.Equal(t, "hello", finalized.BundleName)
	assert.Equal(t, "Says hello.", finalized.Description)
	assert.Equal(t, "c", finalized.Comment, "finalize preserves comment")
	assert.NotNil(t, finalized.FinalizeTime)

	code, body = doRequest(t, http.MethodGet, baseURL+"/api/2.1/unity-catalog/skills/main.default.My-Skill", "")
	require.Equal(t, http.StatusOK, code, body)
	var got catalog.Skill
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, "hello", got.BundleName, "get looks the name up in any case")

	code, body = doRequest(t, http.MethodDelete, baseURL+"/api/2.1/unity-catalog/skills/main.default.my-skill", "")
	require.Equal(t, http.StatusOK, code, body)

	code, _ = doRequest(t, http.MethodGet, baseURL+"/api/2.1/unity-catalog/skills/main.default.my-skill", "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = doRequest(t, http.MethodHead, baseURL+"/api/2.0/fs/files/Skills/main/default/my-skill/SKILL.md", "")
	assert.Equal(t, http.StatusNotFound, code, "deleting the skill removes its bundle")
}

func TestSkillsCreateTwiceConflicts(t *testing.T) {
	baseURL := skillsTestServer(t)
	skillsTestCreate(t, baseURL, "dup")

	code, body := doRequest(t, http.MethodPost, baseURL+"/api/2.1/unity-catalog/skills?parent=schemas/main.default&skill_id=dup", `{"skill":{}}`)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, body, "ALREADY_EXISTS")
}

func TestSkillsFinalizeRejectsBadManifest(t *testing.T) {
	for _, tc := range []struct {
		name     string
		manifest string
	}{
		{
			name: "missing",
		},
		{
			name:     "no frontmatter",
			manifest: "# Hello\n",
		},
		{
			name:     "no description",
			manifest: "---\nname: hello\n---\n",
		},
		{
			name:     "no name",
			manifest: "---\ndescription: Says hello.\n---\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseURL := skillsTestServer(t)
			skillsTestCreate(t, baseURL, "s")
			skillsTestMkdir(t, baseURL, "s")
			if tc.manifest != "" {
				code, body := doRequest(t, http.MethodPut, baseURL+"/api/2.0/fs/files/Skills/main/default/s/SKILL.md", tc.manifest)
				require.Equal(t, http.StatusOK, code, body)
			}

			code, body := doRequest(t, http.MethodPost, baseURL+"/api/2.1/unity-catalog/skills/main.default.s/finalize", "")
			assert.Equal(t, http.StatusBadRequest, code)
			assert.Contains(t, body, "INVALID_PARAMETER_VALUE")

			_, body = doRequest(t, http.MethodGet, baseURL+"/api/2.1/unity-catalog/skills/main.default.s", "")
			assert.NotContains(t, body, "bundle_name", "a failed validation changes nothing")
		})
	}
}

func TestSkillsMissingSkillIsNotFound(t *testing.T) {
	baseURL := skillsTestServer(t)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		code, _ := doRequest(t, method, baseURL+"/api/2.1/unity-catalog/skills/main.default.nope", "")
		assert.Equal(t, http.StatusNotFound, code, method)
	}
	code, _ := doRequest(t, http.MethodPost, baseURL+"/api/2.1/unity-catalog/skills/main.default.nope/finalize", "")
	assert.Equal(t, http.StatusNotFound, code)
}
