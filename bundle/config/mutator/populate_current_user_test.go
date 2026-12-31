package mutator

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/iamutil/iamutiltest"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newPopulateBundle returns a bundle whose workspace serves the default identity and
// membership in the groups named by groups. The handlers registered on server before
// this call take precedence, so a test can override one endpoint.
func newPopulateBundle(t *testing.T, server *testserver.Server, groups ...string) *bundle.Bundle {
	// The user cache and the SCIM fallback memo are per test, so no test reads another's answers.
	// The cache tests assert cache hits, so the cache is on whatever the environment says.
	t.Setenv("DATABRICKS_CACHE_ENABLED", "true")
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	iamutiltest.IsolateSCIMFallbackMemo(t)
	testserver.AddDefaultHandlers(server)
	server.AddGroups("test-token", groups, nil)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
	require.NoError(t, err)

	b := &bundle.Bundle{Config: config.Root{}}
	b.Cache = cache.NewCache(t.Context(), "user", time.Minute, &b.Metrics)
	b.SetWorkpaceClient(w)
	return b
}

func TestPopulateCurrentUserSetsGroups(t *testing.T) {
	b := newPopulateBundle(t, testserver.New(t), "zeta", "alpha")

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	var names []string
	for _, g := range b.Config.Workspace.CurrentUser.Groups {
		names = append(names, g.Display)
	}
	// The fake lists the built-in users group for every identity.
	assert.Equal(t, []string{"alpha", "users", "zeta"}, names)
}

// The groups are cached with the principal, so a second command with the same
// fingerprint reads neither identity/me nor the parent groups.
func TestPopulateCurrentUserCachesGroupsWithPrincipal(t *testing.T) {
	server := testserver.New(t)
	var meCalls, parentCalls atomic.Int32
	server.Handle("GET", "/api/2.0/identity/me", func(req testserver.Request) any {
		meCalls.Add(1)
		return req.Workspace.IdentityMe(req.Token)
	})
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", func(req testserver.Request) any {
		parentCalls.Add(1)
		return req.Workspace.IdentityMeTransitiveParentGroups(req.Token)
	})
	first := newPopulateBundle(t, server, "alpha")

	diags := bundle.Apply(t.Context(), first, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	assert.Equal(t, int32(1), meCalls.Load())
	assert.Equal(t, int32(1), parentCalls.Load())

	second := &bundle.Bundle{Config: config.Root{}}
	second.Cache = first.Cache
	second.SetWorkpaceClient(first.WorkspaceClient(t.Context()))
	diags = bundle.Apply(t.Context(), second, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	assert.Equal(t, int32(1), meCalls.Load())
	assert.Equal(t, int32(1), parentCalls.Load())
	require.Len(t, second.Config.Workspace.CurrentUser.Groups, 2)
	assert.Equal(t, "alpha", second.Config.Workspace.CurrentUser.Groups[0].Display)
	assert.Equal(t, "users", second.Config.Workspace.CurrentUser.Groups[1].Display)
}

// An assumed group is not a user: bundle commands that deploy as the current user fail
// early with a clear error rather than using the group name as a user name.
func TestPopulateCurrentUserRejectsGroupPrincipal(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/identity/me", func(testserver.Request) any {
		return map[string]any{"group": map[string]any{"group_id": "3000033333", "group_name": "data-engineers"}}
	})
	b := newPopulateBundle(t, server)

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Error, diags[0].Severity)
	assert.Equal(t, iamutil.ErrGroupPrincipal.Error(), diags[0].Summary)
	assert.Nil(t, b.Config.Workspace.CurrentUser)
}

// A workspace without identity/me reads the current user from SCIM /Me, and both source
// metrics say so.
func TestPopulateCurrentUserFallsBackToSCIMWhenIdentityMeNotEnabled(t *testing.T) {
	server := testserver.New(t)
	notEnabled := func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]any{"error_code": "ENDPOINT_NOT_FOUND", "message": "Me API is not enabled."}}
	}
	server.Handle("GET", "/api/2.0/identity/me", notEnabled)
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", notEnabled)
	b := newPopulateBundle(t, server, "testgroup")

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	assert.Empty(t, diags)
	assert.Equal(t, "tester@databricks.com", b.Config.Workspace.CurrentUser.UserName)
	assert.False(t, b.CurrentUserGroupsUnknown)
	require.NotNil(t, b.Telemetry.CurrentUserFromSCIMFallback)
	assert.True(t, *b.Telemetry.CurrentUserFromSCIMFallback)
	require.NotNil(t, b.Telemetry.CurrentUserGroupsFromSCIMFallback)
	assert.True(t, *b.Telemetry.CurrentUserGroupsFromSCIMFallback)
	assert.True(t, b.Telemetry.CurrentUserIdentityMeFailed)
}

// A workspace that serves identity/me records that the user did not come from the fallback.
func TestPopulateCurrentUserRecordsIdentityMeAsSource(t *testing.T) {
	b := newPopulateBundle(t, testserver.New(t), "alpha")

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b.Telemetry.CurrentUserFromSCIMFallback)
	assert.False(t, *b.Telemetry.CurrentUserFromSCIMFallback)
	require.NotNil(t, b.Telemetry.CurrentUserGroupsFromSCIMFallback)
	assert.False(t, *b.Telemetry.CurrentUserGroupsFromSCIMFallback)
	assert.False(t, b.Telemetry.CurrentUserIdentityMeFailed)
}

// A cache hit reports the source of the read that filled the cache, so the metrics do not
// depend on whether the command read the current user itself.
func TestPopulateCurrentUserCacheKeepsSource(t *testing.T) {
	server := testserver.New(t)
	var scimCalls atomic.Int32
	notEnabled := func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]any{"error_code": "ENDPOINT_NOT_FOUND", "message": "Me API is not enabled."}}
	}
	server.Handle("GET", "/api/2.0/identity/me", notEnabled)
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", notEnabled)
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(req testserver.Request) any {
		scimCalls.Add(1)
		return req.Workspace.MeUser(req.Token)
	})
	first := newPopulateBundle(t, server, "testgroup")
	require.NoError(t, bundle.Apply(t.Context(), first, PopulateCurrentUser()).Error())

	second := &bundle.Bundle{Config: config.Root{}}
	second.Cache = first.Cache
	second.SetWorkpaceClient(first.WorkspaceClient(t.Context()))
	require.NoError(t, bundle.Apply(t.Context(), second, PopulateCurrentUser()).Error())

	assert.Equal(t, int32(1), scimCalls.Load())
	require.NotNil(t, second.Telemetry.CurrentUserFromSCIMFallback)
	assert.True(t, *second.Telemetry.CurrentUserFromSCIMFallback)
}

// An assumed group is rejected with the same error whether or not its groups read fails,
// and the failed groups read does not turn into the unknown-groups state.
func TestPopulateCurrentUserRejectsGroupPrincipalWhenGroupsReadFails(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/identity/me", func(testserver.Request) any {
		return map[string]any{"group": map[string]any{"group_id": "3000033333", "group_name": "data-engineers"}}
	})
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "groups denied"}}
	})
	b := newPopulateBundle(t, server)

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Error, diags[0].Severity)
	assert.Equal(t, iamutil.ErrGroupPrincipal.Error(), diags[0].Summary)
	assert.False(t, b.CurrentUserGroupsUnknown)
	assert.Nil(t, b.Config.Workspace.CurrentUser)
}

// A failed groups read does not fail the command or leave the user uncached: the user is cached
// with the groups marked unknown, so the next command reads neither identity/me nor the groups.
func TestPopulateCurrentUserCachesUnknownGroups(t *testing.T) {
	server := testserver.New(t)
	var meCalls, parentCalls, scimCalls atomic.Int32
	server.Handle("GET", "/api/2.0/identity/me", func(req testserver.Request) any {
		meCalls.Add(1)
		return req.Workspace.IdentityMe(req.Token)
	})
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", func(testserver.Request) any {
		parentCalls.Add(1)
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "denied"}}
	})
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
		scimCalls.Add(1)
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "scim denied"}}
	})
	first := newPopulateBundle(t, server, "alpha")

	diags := bundle.Apply(t.Context(), first, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	assert.Empty(t, diags)
	assert.True(t, first.CurrentUserGroupsUnknown)
	assert.Nil(t, first.Config.Workspace.CurrentUser.Groups)
	assert.True(t, first.Telemetry.CurrentUserIdentityMeFailed)
	require.NotNil(t, first.Telemetry.CurrentUserGroupsFromSCIMFallback)
	assert.False(t, *first.Telemetry.CurrentUserGroupsFromSCIMFallback)

	second := &bundle.Bundle{Config: config.Root{}}
	second.Cache = first.Cache
	second.SetWorkpaceClient(first.WorkspaceClient(t.Context()))
	diags = bundle.Apply(t.Context(), second, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	assert.True(t, second.CurrentUserGroupsUnknown)
	assert.Equal(t, "tester@databricks.com", second.Config.Workspace.CurrentUser.UserName)
	assert.Equal(t, int32(1), meCalls.Load())
	assert.Equal(t, int32(1), parentCalls.Load())
	assert.Zero(t, scimCalls.Load())
}

// A unified host serves several workspaces: two targets that authenticate with the same
// token there but set different workspace IDs read different principals, including
// workspace-local groups such as admins. The cache is shared by every bundle on the
// machine, so the workspace ID keys the entry and each workspace reads its own.
func TestPopulateCurrentUserCachesPerWorkspaceID(t *testing.T) {
	server := testserver.New(t)
	var meCalls atomic.Int32
	server.Handle("GET", "/api/2.0/identity/me", func(req testserver.Request) any {
		meCalls.Add(1)
		return req.Workspace.IdentityMe(req.Token)
	})
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", func(req testserver.Request) any {
		return req.Workspace.IdentityMeTransitiveParentGroups(req.Token)
	})
	first := newPopulateBundle(t, server, "workspace-one")
	first.WorkspaceClient(t.Context()).Config.WorkspaceID = "111"
	require.NoError(t, bundle.Apply(t.Context(), first, PopulateCurrentUser()).Error())
	assert.Equal(t, "tester@databricks.com", first.Config.Workspace.CurrentUser.UserName)

	// Same host and token, another workspace: the first workspace's entry must not be
	// served, so identity/me is read again.
	secondClient, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:        server.URL,
		Token:       "test-token",
		WorkspaceID: "222",
	})
	require.NoError(t, err)
	second := &bundle.Bundle{Config: config.Root{}}
	second.Cache = first.Cache
	second.SetWorkpaceClient(secondClient)
	require.NoError(t, bundle.Apply(t.Context(), second, PopulateCurrentUser()).Error())
	assert.Equal(t, int32(2), meCalls.Load())
	assert.Equal(t, "tester@databricks.com", second.Config.Workspace.CurrentUser.UserName)

	// The second workspace's entry is cached under its own workspace ID.
	third := &bundle.Bundle{Config: config.Root{}}
	third.Cache = first.Cache
	third.SetWorkpaceClient(secondClient)
	require.NoError(t, bundle.Apply(t.Context(), third, PopulateCurrentUser()).Error())
	assert.Equal(t, int32(2), meCalls.Load())
}

// When identity/me and the SCIM fallback both fail, the command fails, but the deploy
// event is still logged from its defer and must still count the identity/me failure.
func TestPopulateCurrentUserRecordsIdentityMeFailureWhenBothReadsFail(t *testing.T) {
	server := testserver.New(t)
	serverError := func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusInternalServerError, Body: map[string]any{"error_code": "INTERNAL_ERROR", "message": "down"}}
	}
	server.Handle("GET", "/api/2.0/identity/me", serverError)
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", serverError)
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "scim denied"}}
	})
	b := newPopulateBundle(t, server)

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.Error(t, diags.Error())
	assert.Nil(t, b.Config.Workspace.CurrentUser)
	assert.True(t, b.Telemetry.CurrentUserIdentityMeFailed)
}

func TestPopulateCurrentUserCanceledGroupsAreNotCached(t *testing.T) {
	server := testserver.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var meCalls, groupCalls atomic.Int32
	userDone := make(chan struct{})
	server.Handle("GET", "/api/2.0/identity/me", func(req testserver.Request) any {
		if meCalls.Add(1) == 1 {
			defer close(userDone)
		}
		return req.Workspace.IdentityMe(req.Token)
	})
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", func(req testserver.Request) any {
		if groupCalls.Add(1) == 1 {
			<-userDone
			// Let the successful user response reach the client before canceling the groups read.
			<-time.After(100 * time.Millisecond)
			cancel()
			<-req.Context.Done()
			return nil
		}
		return req.Workspace.IdentityMeTransitiveParentGroups(req.Token)
	})
	first := newPopulateBundle(t, server, "alpha")
	diags := bundle.Apply(ctx, first, PopulateCurrentUser())
	require.Error(t, diags.Error())
	assert.Nil(t, first.Config.Workspace.CurrentUser)

	second := &bundle.Bundle{Config: config.Root{}, Cache: first.Cache}
	second.SetWorkpaceClient(first.WorkspaceClient(t.Context()))
	require.NoError(t, bundle.Apply(t.Context(), second, PopulateCurrentUser()).Error())
	assert.Equal(t, int32(2), meCalls.Load())
	assert.Equal(t, int32(2), groupCalls.Load())
	assert.False(t, second.CurrentUserGroupsUnknown)
}
