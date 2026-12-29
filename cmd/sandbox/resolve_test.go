package sandbox

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveLocalIDEmptyArgIsError(t *testing.T) {
	ctx, _ := stateCtx(t)
	_, err := resolveLocalID(ctx, "p", "")
	require.Error(t, err)
}

func TestResolveLocalIDPassThroughWhenCacheEmpty(t *testing.T) {
	ctx, _ := stateCtx(t)
	id, err := resolveLocalID(ctx, "p", "anything-goes")
	require.NoError(t, err)
	assert.Equal(t, "anything-goes", id)
}

func TestResolveLocalIDIDFirstPrecedence(t *testing.T) {
	// A sandbox whose --name happens to collide with another sandbox's ID
	// must NOT resolve the typed ID via the name path.
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{
		{ID: "happy-panda-1234", Name: "real-panda"},
		{ID: "other-id-5678", Name: "happy-panda-1234"},
	}))
	id, err := resolveLocalID(ctx, "p", "happy-panda-1234")
	require.NoError(t, err)
	assert.Equal(t, "happy-panda-1234", id, "must resolve to the ID, not the entry that has this string as its --name")
}

func TestResolveLocalIDNameMatch(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{
		{ID: "happy-panda-1234", Name: "my-project"},
	}))
	id, err := resolveLocalID(ctx, "p", "my-project")
	require.NoError(t, err)
	assert.Equal(t, "happy-panda-1234", id)
}

func TestResolveLocalIDAmbiguousNameErrors(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{
		{ID: "happy-panda-1234", Name: "foo"},
		{ID: "sad-otter-5678", Name: "foo"},
	}))
	_, err := resolveLocalID(ctx, "p", "foo")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ambiguous")
	assert.Contains(t, err.Error(), "happy-panda-1234")
	assert.Contains(t, err.Error(), "sad-otter-5678")
}

func TestResolveLocalIDEmptyNamesIgnored(t *testing.T) {
	// Sandboxes without a --name should not match an empty-string arg or
	// any other arg by virtue of their name being empty.
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{
		{ID: "happy-panda-1234", Name: ""},
	}))
	_, err := resolveLocalID(ctx, "p", "")
	require.Error(t, err, "empty arg always errors")

	id, err := resolveLocalID(ctx, "p", "happy-panda-1234")
	require.NoError(t, err)
	assert.Equal(t, "happy-panda-1234", id)
}

func TestSandboxesPerProfileIsolated(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p-a", []cachedSandbox{{ID: "a-1", Name: "shared-name"}}))
	require.NoError(t, setSandboxes(ctx, "p-b", []cachedSandbox{{ID: "b-1", Name: "shared-name"}}))

	id, err := resolveLocalID(ctx, "p-a", "shared-name")
	require.NoError(t, err)
	assert.Equal(t, "a-1", id)

	id, err = resolveLocalID(ctx, "p-b", "shared-name")
	require.NoError(t, err)
	assert.Equal(t, "b-1", id)
}

func TestUpsertSandboxAddsNewEntry(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, upsertSandbox(ctx, "p", "id-1", "name-1"))
	assert.Equal(t, []cachedSandbox{{ID: "id-1", Name: "name-1"}}, getSandboxes(ctx, "p"))
}

func TestUpsertSandboxUpdatesExistingEntry(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, upsertSandbox(ctx, "p", "id-1", "old"))
	require.NoError(t, upsertSandbox(ctx, "p", "id-1", "new"))
	assert.Equal(t, []cachedSandbox{{ID: "id-1", Name: "new"}}, getSandboxes(ctx, "p"))
}

func TestUpsertSandboxSameValueIsNoop(t *testing.T) {
	ctx, path := stateCtx(t)
	require.NoError(t, upsertSandbox(ctx, "p", "id-1", "name-1"))
	before, err := os.Stat(path)
	require.NoError(t, err)
	require.NoError(t, upsertSandbox(ctx, "p", "id-1", "name-1"))
	after, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, before.ModTime(), after.ModTime(), "no-op upsert must not rewrite the file")
}

func TestRemoveSandboxDropsEntry(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{
		{ID: "keep-me", Name: ""},
		{ID: "drop-me", Name: "doomed"},
	}))
	require.NoError(t, removeSandbox(ctx, "p", "drop-me"))
	assert.Equal(t, []cachedSandbox{{ID: "keep-me", Name: ""}}, getSandboxes(ctx, "p"))
}

func TestRemoveSandboxMissingIsNoop(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{{ID: "keep-me"}}))
	require.NoError(t, removeSandbox(ctx, "p", "nope"))
	assert.Equal(t, []cachedSandbox{{ID: "keep-me"}}, getSandboxes(ctx, "p"))
}

// Removing the last sandbox for a profile must also drop the profile's
// cached gateway host — otherwise sandbox.json accumulates orphan
// gatewayHosts entries that no longer correspond to any sandbox.
func TestRemoveSandboxClearsOrphanGatewayHost(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{{ID: "only-one"}}))
	state, err := loadState(ctx)
	require.NoError(t, err)
	state.GatewayHosts = map[string]string{"p": "gw.example.test"}
	require.NoError(t, saveState(ctx, state))

	require.NoError(t, removeSandbox(ctx, "p", "only-one"))
	assert.Empty(t, getSandboxes(ctx, "p"))
	state, err = loadState(ctx)
	require.NoError(t, err)
	assert.Empty(t, state.GatewayHosts["p"], "gateway host must be cleared when the last sandbox is removed")
}

// Removing one of many sandboxes must NOT touch the gateway host — it
// still applies to the remaining sandboxes on the profile.
func TestRemoveSandboxKeepsGatewayHostWhileSandboxesRemain(t *testing.T) {
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{{ID: "keep"}, {ID: "drop"}}))
	state, err := loadState(ctx)
	require.NoError(t, err)
	state.GatewayHosts = map[string]string{"p": "gw.example.test"}
	require.NoError(t, saveState(ctx, state))
	require.NoError(t, removeSandbox(ctx, "p", "drop"))
	state, err = loadState(ctx)
	require.NoError(t, err)
	assert.Equal(t, "gw.example.test", state.GatewayHosts["p"])
}

// newLookupAPI returns a sandbox API whose GET for testSandboxID answers with status.
func newLookupAPI(t *testing.T, status int) *sandboxAPI {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/databricks-config" {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{
				"oidc_endpoint": "https://workspace.example.test/oidc",
			}))
			return
		}
		assert.Equal(t, "/api/2.0/sandboxes/"+testSandboxID, r.URL.Path)
		w.WriteHeader(status)
		if status == http.StatusOK {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"name": "sandboxes/" + testSandboxID, "status": map[string]string{"state": "SANDBOX_STATE_RUNNING"}}))
			return
		}
		_, _ = io.WriteString(w, `{"error_code": "ERROR", "message": "lookup failed"}`)
	}))
	t.Cleanup(server.Close)

	workspaceClient, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
	require.NoError(t, err)
	return newSandboxAPI(workspaceClient)
}

func TestResolveSandboxUsesDefault(t *testing.T) {
	ctx, _ := stateCtx(t)
	ctx = cmdio.MockDiscard(ctx)
	require.NoError(t, setDefault(ctx, "profile", testSandboxID))

	got, sb, err := resolveSandbox(ctx, newLookupAPI(t, http.StatusOK), "profile", "")
	require.NoError(t, err)
	assert.Equal(t, testSandboxID, got)
	assert.Equal(t, "Running", sandboxStatus(sb))
}

func TestResolveSandboxClearsMissingDefault(t *testing.T) {
	ctx, _ := stateCtx(t)
	ctx = cmdio.MockDiscard(ctx)
	require.NoError(t, setDefault(ctx, "profile", testSandboxID))

	_, _, err := resolveSandbox(ctx, newLookupAPI(t, http.StatusNotFound), "profile", "")
	assert.ErrorContains(t, err, `saved default "`+testSandboxID+`" no longer exists (cleared)`)
	assert.Empty(t, getDefault(ctx, "profile"))
}

func TestResolveSandboxRejectsUnknownID(t *testing.T) {
	ctx, _ := stateCtx(t)
	ctx = cmdio.MockDiscard(ctx)

	_, _, err := resolveSandbox(ctx, newLookupAPI(t, http.StatusNotFound), "profile", testSandboxID)
	assert.ErrorContains(t, err, `no sandbox named "`+testSandboxID+`"`)
}

func TestResolveSandboxFailsOnRejectedLookup(t *testing.T) {
	ctx, _ := stateCtx(t)
	ctx = cmdio.MockDiscard(ctx)

	_, _, err := resolveSandbox(ctx, newLookupAPI(t, http.StatusBadRequest), "profile", testSandboxID)
	assert.ErrorContains(t, err, "failed to look up sandbox "+testSandboxID)
}

func TestResolveSandboxContinuesOnOtherLookupErrors(t *testing.T) {
	ctx, _ := stateCtx(t)
	ctx = cmdio.MockDiscard(ctx)

	got, sb, err := resolveSandbox(ctx, newLookupAPI(t, http.StatusForbidden), "profile", testSandboxID)
	require.NoError(t, err)
	assert.Equal(t, testSandboxID, got)
	assert.Nil(t, sb)
}

func TestResolveSandboxRejectsIDsThatAreNotOneSegment(t *testing.T) {
	ctx, _ := stateCtx(t)
	for _, id := range []string{".", "..", "a/../../api/2.0", `a\..\b`} {
		t.Run(id, func(t *testing.T) {
			_, _, err := resolveSandbox(ctx, nil, "profile", id)
			assert.EqualError(t, err, fmt.Sprintf("invalid sandbox ID %q", id))
		})
	}
}

func TestResolveSandboxRequiresDefault(t *testing.T) {
	ctx, _ := stateCtx(t)

	_, _, err := resolveSandbox(ctx, nil, "profile", "")
	assert.ErrorContains(t, err, "no default sandbox configured")
}

func TestResolveLocalIDResourceName(t *testing.T) {
	ctx, _ := stateCtx(t)
	id, err := resolveLocalID(ctx, "p", "sandboxes/happy-panda-1234")
	require.NoError(t, err)
	assert.Equal(t, "happy-panda-1234", id)
	for _, name := range []string{"sandboxes/", "sandboxes/../other", "sandboxes/a/b", "sandboxes/a%2fb", "sandboxes/a?b"} {
		_, err := resolveLocalID(ctx, "p", name)
		assert.ErrorContains(t, err, "invalid sandbox ID")
	}
}

func TestCheckCachedName(t *testing.T) {
	tests := []struct {
		name        string
		cached      string
		displayName string
		wantErr     string
	}{
		{
			name:        "unchanged",
			cached:      "my-project",
			displayName: "my-project",
		},
		{
			name:        "cached as typed at create, server keeps the spaces",
			cached:      "my project ",
			displayName: "my project ",
		},
		{
			name:        "cached trimmed by list, server keeps the spaces",
			cached:      "my project",
			displayName: " my project ",
		},
		{
			name:        "renamed",
			cached:      "my-project",
			displayName: "old-project",
			wantErr:     `which is now named "old-project"`,
		},
		{
			name:    "name cleared",
			cached:  "my-project",
			wantErr: "which no longer has a name",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := stateCtx(t)
			require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{{ID: "happy-panda-1234", Name: tc.cached}}))
			sb := &sdk.Sandbox{Name: "sandboxes/happy-panda-1234", DisplayName: tc.displayName}
			err := checkCachedName(ctx, "p", tc.cached, sb)
			if tc.wantErr == "" {
				assert.NoError(t, err)
				assert.Equal(t, []cachedSandbox{{ID: "happy-panda-1234", Name: tc.cached}}, getSandboxes(ctx, "p"))
				return
			}
			assert.ErrorContains(t, err, tc.wantErr)
			assert.ErrorContains(t, err, "sandboxes/<id>")
			// The stale name is cleared, so it no longer resolves to the sandbox.
			assert.Equal(t, []cachedSandbox{{ID: "happy-panda-1234"}}, getSandboxes(ctx, "p"))
		})
	}
}

func TestCheckCachedNameRenamedToUncachedID(t *testing.T) {
	// happy-panda-1234 was renamed to the ID of a sandbox the cache hasn't
	// seen. After the refusal, that ID must still reach its own sandbox, so
	// the server's name must not be cached for happy-panda-1234.
	ctx, _ := stateCtx(t)
	require.NoError(t, setSandboxes(ctx, "p", []cachedSandbox{{ID: "happy-panda-1234", Name: "my-project"}}))
	sb := &sdk.Sandbox{Name: "sandboxes/happy-panda-1234", DisplayName: "sad-otter-5678"}
	require.Error(t, checkCachedName(ctx, "p", "my-project", sb))

	id, byName, err := resolveLocalIDByName(ctx, "p", "sad-otter-5678")
	require.NoError(t, err)
	assert.Equal(t, "sad-otter-5678", id)
	assert.False(t, byName)
}

func TestCheckNameIsNotID(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	named := &sdk.Sandbox{Name: "sandboxes/other-sandbox-1"}

	err := checkNameIsNotID(ctx, newLookupAPI(t, http.StatusOK), testSandboxID, named)
	assert.EqualError(t, err, `"`+testSandboxID+`" is both the name of sandbox other-sandbox-1 and the ID of another sandbox — pass sandboxes/other-sandbox-1 or sandboxes/`+testSandboxID+` to say which one to delete`)

	assert.NoError(t, checkNameIsNotID(ctx, newLookupAPI(t, http.StatusNotFound), testSandboxID, named))

	// Any other answer is inconclusive, so the delete stops.
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusConflict} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			err := checkNameIsNotID(ctx, newLookupAPI(t, status), testSandboxID, named)
			assert.ErrorContains(t, err, `failed to check whether "`+testSandboxID+`" is also a sandbox ID`)
			assert.ErrorContains(t, err, `pass sandboxes/other-sandbox-1 to delete the sandbox named "`+testSandboxID+`"`)
		})
	}
}

func TestCheckNameIsNotIDSkipsNamesThatCannotBeIDs(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	named := &sdk.Sandbox{Name: "sandboxes/other-sandbox-1"}

	// The lookup server fails the test on any request: the API accepts none
	// of these as an ID, so they must not be looked up.
	for _, name := range []string{"My_Project", "my_box", "1box", "box-", "my box", "team/box", "..", "box?x", "a" + strings.Repeat("b", 63), "abcdef12-3456-7890-abcd-ef1234567890"} {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, checkNameIsNotID(ctx, newLookupAPI(t, http.StatusOK), name, named))
		})
	}
}

func TestCouldBeSandboxID(t *testing.T) {
	for _, id := range []string{testSandboxID, "a", "abcdef1234567890abcdef1234567890", "a" + strings.Repeat("b", 62)} {
		assert.True(t, couldBeSandboxID(id), id)
	}
	for _, id := range []string{"", "My_Project", "1box", "box-", "a" + strings.Repeat("b", 63), "abcdef12-3456-7890-abcd-ef1234567890"} {
		assert.False(t, couldBeSandboxID(id), id)
	}
}
