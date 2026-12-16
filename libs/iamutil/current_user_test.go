package iamutil

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/iamv2"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newIdentityMeWorkspace returns a workspace client whose identity/me is answered by handler.
func newIdentityMeWorkspace(t *testing.T, handler func(req testserver.Request) testserver.Response) *databricks.WorkspaceClient {
	t.Helper()
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(req testserver.Request) any {
		return handler(req)
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	return w
}

func TestMeToUser(t *testing.T) {
	IsolateNotEnabledMemo(t)
	tests := []struct {
		name    string
		me      identityMe
		want    *iam.User
		wantErr bool
	}{
		{
			name: "user",
			me: identityMe{User: &iamv2.User{
				UserId:            "1000012345",
				Username:          "alice@example.com",
				FullName:          iamv2.UserFullName{GivenName: "Alice", FamilyName: "Smith"},
				AccountUserStatus: iamv2.StateActive,
				ExternalId:        "ext-1",
			}},
			want: &iam.User{
				Id:          "1000012345",
				UserName:    "alice@example.com",
				Name:        &iam.Name{GivenName: "Alice", FamilyName: "Smith"},
				DisplayName: "Alice Smith",
				Active:      true,
				ExternalId:  "ext-1",
				Emails:      []iam.ComplexValue{{Value: "alice@example.com", Primary: true}},
			},
		},
		{
			name: "user without full name and inactive",
			me: identityMe{User: &iamv2.User{
				UserId:            "1000012345",
				Username:          "alice@example.com",
				AccountUserStatus: iamv2.StateInactive,
			}},
			want: &iam.User{
				Id:       "1000012345",
				UserName: "alice@example.com",
				Emails:   []iam.ComplexValue{{Value: "alice@example.com", Primary: true}},
			},
		},
		{
			name: "service principal reports application id as user name",
			me: identityMe{ServicePrincipal: &iamv2.ServicePrincipal{
				ServicePrincipalId: "2000022222",
				ApplicationId:      "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee",
				DisplayName:        "deploy-sp",
				AccountSpStatus:    iamv2.StateActive,
			}},
			want: &iam.User{
				Id:          "2000022222",
				UserName:    "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee",
				DisplayName: "deploy-sp",
				Active:      true,
			},
		},
		{
			name: "assumed group",
			me:   identityMe{Group: &iamv2.Group{GroupId: "3000033333", GroupName: "data-engineers"}},
			want: &iam.User{
				Id:          "3000033333",
				UserName:    "data-engineers",
				DisplayName: "data-engineers",
			},
		},
		{
			name:    "no principal",
			me:      identityMe{},
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := meToUser(&tc.me)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCurrentUserRetriesTransientReadFailures(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusGatewayTimeout} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			for _, read := range []string{"identity", "user and groups", "scim"} {
				t.Run(read, func(t *testing.T) {
					IsolateNotEnabledMemo(t)
					ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
					var identityCalls, failingCalls atomic.Int32
					failOnce := func() testserver.Response {
						if failingCalls.Add(1) == 1 {
							return testserver.Response{StatusCode: status, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
						}
						return testserver.Response{Body: map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}}
					}
					var w *databricks.WorkspaceClient
					switch read {
					case "identity":
						w = newIdentityMeWorkspace(t, func(testserver.Request) testserver.Response {
							return failOnce()
						})
					case "user and groups":
						w = newWorkspaceWithSCIM(t,
							func(testserver.Request) any { return failOnce() },
							func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []map[string]any{}} },
							func(testserver.Request) any { return scimUserBody })
					case "scim":
						w = newWorkspaceWithSCIM(t,
							func(testserver.Request) any {
								identityCalls.Add(1)
								return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
							},
							func(testserver.Request) any { return map[string]any{} },
							func(testserver.Request) any {
								if failingCalls.Add(1) == 1 {
									return testserver.Response{StatusCode: status, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
								}
								return scimUserBody
							})
					}
					httptransport.RetryReads(w.Config)

					if read == "user and groups" {
						res, err := GetUserPrincipalAndGroups(ctx, w)
						require.NoError(t, err)
						require.NoError(t, res.GroupsErr)
						assert.Equal(t, "test-user", res.User.UserName)
					} else {
						user, err := GetCurrentUser(ctx, w)
						require.NoError(t, err)
						wantUser := "test-user"
						if read == "scim" {
							wantUser = "scim-user@databricks.com"
							assert.Equal(t, int32(1), identityCalls.Load())
						}
						assert.Equal(t, wantUser, user.UserName)
					}
					assert.Equal(t, int32(2), failingCalls.Load())
				})
			}
		})
	}
}

func TestGetCurrentUserRetriesCutOffIdentityMeBody(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var calls atomic.Int32
	w := newIdentityMeWorkspace(t, func(testserver.Request) testserver.Response {
		calls.Add(1)
		return testserver.Response{Body: map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user"}}}
	})
	httptransport.RetryReads(w.Config)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	apiClient, err := client.New(w.Config)
	require.NoError(t, err)
	err = apiClient.Do(ctx, http.MethodPost, "/__testserver/fault", nil, nil, map[string]any{
		"pattern":  "GET " + identityMePath,
		"times":    1,
		"truncate": true,
	}, nil)
	require.NoError(t, err)

	user, err := GetCurrentUser(ctx, w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
	assert.Equal(t, int32(2), calls.Load())
}

func TestGetCurrentUserStopsAfterMaxRetries(t *testing.T) {
	for _, read := range []string{"identity", "scim fallback"} {
		t.Run(read, func(t *testing.T) {
			IsolateNotEnabledMemo(t)
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			var identityCalls, scimCalls atomic.Int32
			var w *databricks.WorkspaceClient
			if read == "identity" {
				w = newIdentityMeWorkspace(t, func(testserver.Request) testserver.Response {
					identityCalls.Add(1)
					return testserver.Response{StatusCode: http.StatusBadGateway, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
				})
			} else {
				w = newWorkspaceWithSCIM(t,
					func(testserver.Request) any {
						identityCalls.Add(1)
						return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
					},
					func(testserver.Request) any { return map[string]any{} },
					func(testserver.Request) any {
						scimCalls.Add(1)
						return testserver.Response{StatusCode: http.StatusBadGateway, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
					})
			}
			httptransport.RetryReads(w.Config)

			_, err := GetCurrentUser(ctx, w)
			var apiErr *apierr.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
			if read == "identity" {
				assert.Equal(t, int32(retry.MaxRetries+1), identityCalls.Load())
			} else {
				assert.Equal(t, int32(1), identityCalls.Load())
				assert.Equal(t, int32(retry.MaxRetries+1), scimCalls.Load())
			}
		})
	}
}

func TestGetCurrentUserDoesNotRetryOn403(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var calls atomic.Int32
	w := newIdentityMeWorkspace(t, func(testserver.Request) testserver.Response {
		calls.Add(1)
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "denied"}}
	})

	_, err := GetCurrentUser(t.Context(), w)
	var apiErr *apierr.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	// A client error must fail immediately, without a retry.
	assert.Equal(t, int32(1), calls.Load())
}

func TestListCurrentUserParentGroupsFollowsPages(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var pages []string
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(req testserver.Request) any {
		token := req.URL.Query().Get("page_token")
		pages = append(pages, token)
		// The fixture bodies use the proto keys; a wrong key decodes to no groups.
		if token == "" {
			return map[string]any{
				"me_transitive_parent_groups": []map[string]any{{"group_id": "11", "group_name": "eng"}, {"group_id": "12", "group_name": "ops"}},
				"next_page_token":             "page2",
			}
		}
		return map[string]any{
			"me_transitive_parent_groups": []map[string]any{{"group_id": "13", "group_name": "users"}},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	groups, err := listCurrentUserParentGroups(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, []parentGroup{
		{GroupId: "11", GroupName: "eng"},
		{GroupId: "12", GroupName: "ops"},
		{GroupId: "13", GroupName: "users"},
	}, groups)
	assert.Equal(t, []string{"", "page2"}, pages)
}

// currentUserGroups returns the parent groups in the shape GetUserPrincipalAndGroups gives.
func currentUserGroups(ctx context.Context, w *databricks.WorkspaceClient) ([]iam.ComplexValue, error) {
	parents, err := listCurrentUserParentGroups(ctx, w)
	if err != nil {
		return nil, err
	}
	return groupValues(parents), nil
}

func TestCurrentUserGroupsResolvesNamesSorted(t *testing.T) {
	IsolateNotEnabledMemo(t)
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
	require.NoError(t, err)
	server.AddGroups("test-token", []string{"zeta", "alpha"}, nil)

	groups, err := currentUserGroups(t.Context(), w)
	require.NoError(t, err)
	require.Len(t, groups, 3)
	assert.Equal(t, "alpha", groups[0].Display)
	assert.Equal(t, "users", groups[1].Display)
	assert.Equal(t, "zeta", groups[2].Display)
	assert.NotEmpty(t, groups[0].Value)
}

// Workspace-local groups such as admins and users are named by the parent-groups
// response itself, so they resolve without any account group read.
func TestCurrentUserGroupsIncludesWorkspaceLocalGroups(t *testing.T) {
	IsolateNotEnabledMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(testserver.Request) any {
		return map[string]any{"me_transitive_parent_groups": []map[string]any{
			{"group_id": "86546749069356", "group_name": "users"},
			{"group_id": "79621542766305", "group_name": "account users"},
			{"group_id": "90000000000001", "group_name": "admins"},
		}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	groups, err := currentUserGroups(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, []iam.ComplexValue{
		{Value: "79621542766305", Display: "account users"},
		{Value: "90000000000001", Display: "admins"},
		{Value: "86546749069356", Display: "users"},
	}, groups)
}

// A failed parent-groups read fails the lookup, so no partial list is returned as the
// complete membership.
func TestCurrentUserGroupsFailsWhenParentGroupsFail(t *testing.T) {
	IsolateNotEnabledMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "denied"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	groups, err := currentUserGroups(t.Context(), w)
	require.ErrorContains(t, err, "denied")
	assert.Nil(t, groups)
}

// The groups read is advisory and makes one attempt: a 500 is not retried, so a failing
// endpoint cannot stall a command for the 500 retry window. The groups become unknown.
func TestCurrentUserGroupsReadsOnceOn500(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var calls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(testserver.Request) any {
		calls.Add(1)
		return testserver.Response{StatusCode: http.StatusInternalServerError, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	groups, err := currentUserGroups(t.Context(), w)
	require.Error(t, err)
	assert.Nil(t, groups)
	assert.Equal(t, int32(1), calls.Load())
}

// Every request of the current-user read carries the workspace routing header when the
// profile sets a workspace ID, on identity/me, the parent groups and the SCIM fallback.
func TestCurrentUserRequestsCarryWorkspaceIDHeader(t *testing.T) {
	IsolateNotEnabledMemo(t)
	const wsID = "4242"
	newServer := func(me, parents, scim func(testserver.Request) any) *databricks.WorkspaceClient {
		server := testserver.New(t)
		t.Cleanup(server.Close)
		server.Handle("GET", identityMePath, me)
		server.Handle("GET", identityMeTransitiveParentGroupsPath, parents)
		server.Handle("GET", scimMePath, scim)
		w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: wsID})
		require.NoError(t, err)
		return w
	}
	okUser := func(testserver.Request) any {
		return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
	}
	emptyParents := func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []map[string]any{}} }
	notEnabled := func(testserver.Request) any {
		return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
	}

	// Handlers run on the server's goroutines, so the headers they see are collected under a lock.
	var mu sync.Mutex
	var seen []string
	record := func(h func(testserver.Request) any) func(testserver.Request) any {
		return func(req testserver.Request) any {
			mu.Lock()
			seen = append(seen, req.Headers.Get(auth.WorkspaceIDHeader))
			mu.Unlock()
			return h(req)
		}
	}
	headers := func(t *testing.T) []string {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		got := seen
		seen = nil
		return got
	}

	t.Run("identity/me", func(t *testing.T) {
		w := newServer(record(okUser), record(emptyParents), record(func(testserver.Request) any { return scimUserBody }))
		_, err := GetUserPrincipalAndGroups(t.Context(), w)
		require.NoError(t, err)
		assert.Equal(t, []string{wsID, wsID}, headers(t))
	})

	t.Run("SCIM fallback", func(t *testing.T) {
		w := newServer(notEnabled, notEnabled, record(func(testserver.Request) any { return scimUserBody }))
		_, err := GetUserPrincipalAndGroups(t.Context(), w)
		require.NoError(t, err)
		assert.Equal(t, []string{wsID}, headers(t))
	})

	t.Run("SCIM groups fallback", func(t *testing.T) {
		w := newServer(okUser, notEnabled, record(func(testserver.Request) any { return scimUserBody }))
		_, err := GetUserPrincipalAndGroups(t.Context(), w)
		require.NoError(t, err)
		assert.Equal(t, []string{wsID}, headers(t))
	})
}

func TestGetUserPrincipalRejectsAssumedGroup(t *testing.T) {
	IsolateNotEnabledMemo(t)
	w := newIdentityMeWorkspace(t, func(testserver.Request) testserver.Response {
		return testserver.Response{Body: map[string]any{"group": map[string]any{"group_id": "3000033333", "group_name": "data-engineers"}}}
	})

	user, err := GetUserPrincipal(t.Context(), w)
	require.ErrorIs(t, err, ErrGroupPrincipal)
	assert.Nil(t, user)

	// Commands that only identify the caller still get the group.
	group, err := GetCurrentUser(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, "data-engineers", group.UserName)
}

func TestGetUserPrincipalReturnsUser(t *testing.T) {
	IsolateNotEnabledMemo(t)
	w := newIdentityMeWorkspace(t, func(testserver.Request) testserver.Response {
		return testserver.Response{Body: map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user"}}}
	})

	user, err := GetUserPrincipal(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
}

// GetCurrentUserOnce makes a single attempt, so a probe fails fast on a transient 500.
func TestGetCurrentUserOnceDoesNotRetryOn500(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var calls atomic.Int32
	w := newIdentityMeWorkspace(t, func(testserver.Request) testserver.Response {
		calls.Add(1)
		return testserver.Response{StatusCode: http.StatusInternalServerError, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
	})

	_, err := GetCurrentUserOnce(t.Context(), w)
	require.Error(t, err)
	assert.Equal(t, int32(1), calls.Load())
}

func TestSingleAttemptReadsWithRetryReadsTransport(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			for _, read := range []string{"identity", "user principal", "scim", "parent groups", "scim groups"} {
				t.Run(read, func(t *testing.T) {
					IsolateNotEnabledMemo(t)
					var calls atomic.Int32
					fail := func(testserver.Request) any {
						calls.Add(1)
						return testserver.Response{StatusCode: status, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
					}
					me := fail
					if read == "scim" {
						me = func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") }
					}
					w := newWorkspaceWithSCIM(t, me, fail, fail)
					httptransport.RetryReads(w.Config)

					var err error
					switch read {
					case "identity", "scim":
						_, err = GetCurrentUserOnce(t.Context(), w)
					case "user principal":
						_, err = GetUserPrincipalOnce(t.Context(), w)
					case "parent groups":
						_, err = currentUserGroups(t.Context(), w)
					case "scim groups":
						_, err = scimGroupsRead(t.Context(), w)
					}
					require.Error(t, err)
					assert.Equal(t, int32(1), calls.Load())
				})
			}
		})
	}
}

// groupPairs returns "value display" per group, so tests compare what the fallback passes on
// and not the SDK's decoding details.
func groupPairs(groups []iam.ComplexValue) []string {
	var out []string
	for _, g := range groups {
		out = append(out, g.Value+" "+g.Display)
	}
	return out
}

// scimUserBody is the SCIM /Me response of a workspace without identity/me. Its groups are
// unsorted, so a test can see that the fallback passes them on as SCIM returns them.
var scimUserBody = map[string]any{
	"id":       "77",
	"userName": "scim-user@databricks.com",
	"groups":   []map[string]any{{"value": "2", "display": "zeta"}, {"value": "1", "display": "alpha"}},
}

// notEnabledResponse is what identity/me answers in a workspace that does not serve it yet.
func notEnabledResponse(status int, errorCode string) testserver.Response {
	return testserver.Response{StatusCode: status, Body: map[string]any{"error_code": errorCode, "message": "Me API is not enabled."}}
}

// newWorkspaceWithSCIM returns a workspace whose identity/me, parent-groups and SCIM /Me are
// answered by the given handlers. The handlers count their own calls where a test needs it.
func newWorkspaceWithSCIM(t *testing.T, me, parents, scim func(testserver.Request) any) *databricks.WorkspaceClient {
	t.Helper()
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, me)
	server.Handle("GET", identityMeTransitiveParentGroupsPath, parents)
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", scim)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	return w
}

// Only the not-enabled answers fall back to SCIM /Me. A not-enabled identity/me is the whole
// trigger, so the user comes from SCIM as it did before identity/me.
func TestGetCurrentUserFallsBackToSCIMWhenIdentityMeNotEnabled(t *testing.T) {
	IsolateNotEnabledMemo(t)
	tests := []struct {
		name      string
		status    int
		errorCode string
		// raw, when set, is the response body in place of the JSON error. A gateway in front of the
		// workspace answers unknown paths with a plain or HTML body, which the SDK maps to UNKNOWN.
		raw string
	}{
		// The answer of an account that does not enable identity/me, as the service returns it.
		{name: "not implemented", status: http.StatusNotImplemented, errorCode: "NOT_IMPLEMENTED"},
		// The answer for a principal that the account does not know.
		{name: "principal not found", status: http.StatusNotFound, errorCode: "NOT_FOUND"},
		{name: "not found", status: http.StatusNotFound, errorCode: "ENDPOINT_NOT_FOUND"},
		{name: "feature disabled", status: http.StatusBadRequest, errorCode: "FEATURE_DISABLED"},
		{name: "feature disabled server error", status: http.StatusInternalServerError, errorCode: "FEATURE_DISABLED"},
		{name: "not found without code", status: http.StatusNotFound},
		{name: "not found plain text body", status: http.StatusNotFound, raw: "404 page not found"},
		{name: "not found html body", status: http.StatusNotFound, raw: "<html><body>Not Found</body></html>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var identityCalls, scimCalls atomic.Int32
			notEnabled := func(testserver.Request) any { return notEnabledResponse(tc.status, tc.errorCode) }
			if tc.raw != "" {
				notEnabled = func(testserver.Request) any { return testserver.Response{StatusCode: tc.status, Body: tc.raw} }
			}
			w := newWorkspaceWithSCIM(t,
				func(req testserver.Request) any {
					identityCalls.Add(1)
					return notEnabled(req)
				},
				notEnabled,
				func(testserver.Request) any {
					scimCalls.Add(1)
					return scimUserBody
				})
			httptransport.RetryReads(w.Config)

			user, err := GetCurrentUser(t.Context(), w)
			require.NoError(t, err)
			assert.Equal(t, "scim-user@databricks.com", user.UserName)
			assert.Equal(t, int32(1), identityCalls.Load())
			assert.Equal(t, int32(1), scimCalls.Load())
		})
	}
}

func TestGetUserPrincipalAndGroupsFallsBackOn501(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var identityCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			identityCalls.Add(1)
			return notEnabledResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED")
		},
		func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []map[string]any{}} },
		func(testserver.Request) any { return scimUserBody })
	httptransport.RetryReads(w.Config)

	res, err := GetUserPrincipalAndGroups(t.Context(), w)
	require.NoError(t, err)
	require.NoError(t, res.GroupsErr)
	assert.Equal(t, "scim-user@databricks.com", res.User.UserName)
	assert.True(t, res.UserFromSCIM)
	assert.Equal(t, int32(1), identityCalls.Load())
}

// Any other identity/me error fails the read as before and never falls back, so a
// permission problem or a server fault is not hidden behind SCIM.
func TestGetCurrentUserDoesNotFallBackOnOtherErrors(t *testing.T) {
	IsolateNotEnabledMemo(t)
	tests := []struct {
		name      string
		status    int
		errorCode string
		once      bool
	}{
		{name: "unauthenticated", status: http.StatusUnauthorized, errorCode: "UNAUTHENTICATED"},
		{name: "forbidden", status: http.StatusForbidden, errorCode: "PERMISSION_DENIED"},
		{name: "bad request", status: http.StatusBadRequest, errorCode: "INVALID_PARAMETER_VALUE"},
		{name: "server error", status: http.StatusInternalServerError, errorCode: "INTERNAL_ERROR", once: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var scimCalls atomic.Int32
			w := newWorkspaceWithSCIM(t,
				func(testserver.Request) any { return notEnabledResponse(tc.status, tc.errorCode) },
				func(testserver.Request) any { return notEnabledResponse(tc.status, tc.errorCode) },
				func(testserver.Request) any {
					scimCalls.Add(1)
					return scimUserBody
				})

			var err error
			if tc.once {
				_, err = GetCurrentUserOnce(t.Context(), w)
			} else {
				_, err = GetCurrentUser(t.Context(), w)
			}
			require.Error(t, err)
			assert.Equal(t, int32(0), scimCalls.Load())
		})
	}
}

// Without identity/me, a caller the server accepts is the SCIM user, as it was before
// identity/me. The fallback runs no group check of its own: the server rejects a group caller
// on SCIM /Me, which the group-caller fallback test covers.
func TestGetUserPrincipalFallbackReturnsTheSCIMUser(t *testing.T) {
	IsolateNotEnabledMemo(t)
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(testserver.Request) any { return scimUserBody })

	user, err := GetUserPrincipal(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, "scim-user@databricks.com", user.UserName)
}

// scimGroupCallerBody is the SCIM /Me answer to a caller authorized by an assumed group, as the
// server's SCIM error encoder writes it: the message rides in scimType, and the SDK joins it
// with the schema-generic detail into the error message.
var scimGroupCallerBody = map[string]any{
	"schemas":  "urn:ietf:params:scim:api:messages:2.0:Error",
	"scimType": scimGroupCallerMessage,
	"detail":   "Request is unparsable, syntactically incorrect, or violates schema.",
	"status":   "400",
}

// On the SCIM fallback the server rejects a caller authorized by an assumed group, and that
// rejection is reported as ErrGroupPrincipal from every entry point that reads the user. The
// 400 is not a transient read, so with the CLI's read retrier the SCIM request is made once.
func TestUserReadsFallbackRejectsGroupCaller(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		errorCode string
	}{
		{name: "not found", status: http.StatusNotFound, errorCode: "ENDPOINT_NOT_FOUND"},
		{name: "not implemented", status: http.StatusNotImplemented, errorCode: "NOT_IMPLEMENTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := []struct {
				name string
				read func(*databricks.WorkspaceClient) error
			}{
				{name: "GetCurrentUser", read: func(w *databricks.WorkspaceClient) error {
					_, err := GetCurrentUser(t.Context(), w)
					return err
				}},
				{name: "GetCurrentUserOnce", read: func(w *databricks.WorkspaceClient) error {
					_, err := GetCurrentUserOnce(t.Context(), w)
					return err
				}},
				{name: "GetUserPrincipal", read: func(w *databricks.WorkspaceClient) error {
					_, err := GetUserPrincipal(t.Context(), w)
					return err
				}},
				{name: "GetUserPrincipalOnce", read: func(w *databricks.WorkspaceClient) error {
					_, err := GetUserPrincipalOnce(t.Context(), w)
					return err
				}},
				{name: "GetUserPrincipalUserName", read: func(w *databricks.WorkspaceClient) error {
					_, err := GetUserPrincipalUserName(t.Context(), w)
					return err
				}},
			}
			for _, read := range reads {
				t.Run(read.name, func(t *testing.T) {
					IsolateNotEnabledMemo(t)
					var identityCalls, scimCalls atomic.Int32
					w := newWorkspaceWithSCIM(t,
						func(testserver.Request) any {
							identityCalls.Add(1)
							return notEnabledResponse(tc.status, tc.errorCode)
						},
						func(testserver.Request) any { return notEnabledResponse(tc.status, tc.errorCode) },
						func(testserver.Request) any {
							scimCalls.Add(1)
							return testserver.Response{StatusCode: http.StatusBadRequest, Body: scimGroupCallerBody}
						})
					httptransport.RetryReads(w.Config)

					require.ErrorIs(t, read.read(w), ErrGroupPrincipal)
					assert.Equal(t, int32(1), identityCalls.Load())
					assert.Equal(t, int32(1), scimCalls.Load(), "a 400 is not retried")
				})
			}
		})
	}
}

// The combined read reports the group caller on the fallback too: its single SCIM /Me call is
// the answer, and the concurrent groups read is canceled rather than left running.
func TestGetUserPrincipalAndGroupsFallbackRejectsGroupCaller(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var identityCalls, scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			identityCalls.Add(1)
			return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
		},
		func(testserver.Request) any {
			identityCalls.Add(1)
			return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
		},
		func(testserver.Request) any {
			scimCalls.Add(1)
			return testserver.Response{StatusCode: http.StatusBadRequest, Body: scimGroupCallerBody}
		})
	httptransport.RetryReads(w.Config)

	res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
		return GetUserPrincipalAndGroups(t.Context(), w)
	})
	assert.Nil(t, res)
	require.ErrorIs(t, err, ErrGroupPrincipal)
	assert.Equal(t, int32(2), identityCalls.Load(), "the user read and the groups read")
	assert.Equal(t, int32(1), scimCalls.Load(), "a 400 is not retried")
}

// Every request that reads the current user names the API that served it in the user agent,
// so request logs show the path taken. The SCIM call the CLI makes by design carries no tag.
func TestCurrentUserRequestsAreTaggedWithTheirAPI(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var identityUA, scimUA string
	w := newWorkspaceWithSCIM(t,
		func(req testserver.Request) any {
			identityUA = req.Headers.Get("User-Agent")
			return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
		},
		func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []map[string]any{}} },
		func(req testserver.Request) any {
			scimUA = req.Headers.Get("User-Agent")
			return scimUserBody
		})
	_, err := GetCurrentUser(t.Context(), w)
	require.NoError(t, err)
	assert.Contains(t, identityUA, "current-user-api/identity-me")

	// The same workspace without identity/me: the fallback request carries the fallback tag.
	fallback := newWorkspaceWithSCIM(t,
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(req testserver.Request) any {
			scimUA = req.Headers.Get("User-Agent")
			return scimUserBody
		})
	_, err = GetCurrentUser(t.Context(), fallback)
	require.NoError(t, err)
	assert.Contains(t, scimUA, "current-user-api/scim-me-fallback")

	// A direct SCIM call, as the current-user command makes, is not tagged.
	_, err = w.CurrentUser.Me(t.Context(), iam.MeRequest{})
	require.NoError(t, err)
	assert.NotContains(t, scimUA, "current-user-api")
}

func TestListCurrentUserParentGroupsRejectsRepeatedPageToken(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var calls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(req testserver.Request) any {
		calls.Add(1)
		// A server bug that keeps returning the same next page token must not loop forever.
		return map[string]any{
			"me_transitive_parent_groups": []map[string]any{{"group_id": "11", "group_name": "eng"}},
			"next_page_token":             "page2",
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	_, err = listCurrentUserParentGroups(t.Context(), w)
	assert.ErrorContains(t, err, "repeated page token")
	assert.Equal(t, int32(2), calls.Load())
}

// awaitRequest reports whether the request signaled on ch arrived within a few seconds.
// The concurrency tests wait on each other's arrival, so a serial implementation fails here.
func awaitRequest(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	case <-time.After(10 * time.Second):
		return false
	}
}

// getWithin runs get and fails the test if it has not returned in time, so a read left
// running shows up as a failure instead of a hung test.
func getWithin[T any](t *testing.T, get func() (T, error)) (T, error) {
	t.Helper()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := get()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not return; a read it started was not canceled")
		var zero T
		return zero, nil
	}
}

// blockUntilCanceled holds a request open until the client cancels it, as a slow
// groups read would, so a test can see whether the caller cancels it.
func blockUntilCanceled(req testserver.Request) {
	select {
	case <-req.Context.Done():
	case <-time.After(20 * time.Second):
	}
}

// Both reads are in flight at once: each handler waits for the other's request to arrive,
// so a serial implementation times out here. The order of arrival is not asserted.
func TestGetUserPrincipalAndGroupsRunsBothReadsConcurrently(t *testing.T) {
	IsolateNotEnabledMemo(t)
	meSeen := make(chan struct{})
	groupsSeen := make(chan struct{})
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		close(meSeen)
		if !awaitRequest(groupsSeen) {
			return testserver.Response{StatusCode: http.StatusGatewayTimeout}
		}
		return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(testserver.Request) any {
		close(groupsSeen)
		if !awaitRequest(meSeen) {
			return testserver.Response{StatusCode: http.StatusGatewayTimeout}
		}
		return map[string]any{"me_transitive_parent_groups": []map[string]any{
			{"group_id": "22", "group_name": "users"},
			{"group_id": "11", "group_name": "eng"},
		}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
		return GetUserPrincipalAndGroups(t.Context(), w)
	})
	require.NoError(t, err)
	require.NoError(t, res.GroupsErr)
	assert.Equal(t, "test-user", res.User.UserName)
	assert.Equal(t, []iam.ComplexValue{
		{Value: "11", Display: "eng"},
		{Value: "22", Display: "users"},
	}, res.Groups)
}

// identity/me not enabled wins over the groups read, which is canceled and waited for rather
// than left running. The user and groups then come from one SCIM /Me call.
func TestGetUserPrincipalAndGroupsFallbackCancelsGroupsRead(t *testing.T) {
	IsolateNotEnabledMemo(t)
	groupsSeen := make(chan struct{})
	var scimCalls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		if !awaitRequest(groupsSeen) {
			return testserver.Response{StatusCode: http.StatusGatewayTimeout}
		}
		return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(req testserver.Request) any {
		close(groupsSeen)
		blockUntilCanceled(req)
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "groups denied"}}
	})
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
		scimCalls.Add(1)
		return scimUserBody
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
		return GetUserPrincipalAndGroups(t.Context(), w)
	})
	require.NoError(t, err)
	assert.Equal(t, "scim-user@databricks.com", res.User.UserName)
	assert.True(t, res.UserFromSCIM)
	assert.True(t, res.GroupsFromSCIM)
	assert.Equal(t, int32(1), scimCalls.Load())
}

// The bundle path reads the user and the groups from one SCIM /Me call when identity/me is
// not enabled, and passes the groups on as SCIM returns them.
func TestGetUserPrincipalAndGroupsFallsBackToSCIMForUserAndGroups(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(testserver.Request) any {
			scimCalls.Add(1)
			return scimUserBody
		})

	res, err := GetUserPrincipalAndGroups(t.Context(), w)
	require.NoError(t, err)
	require.NoError(t, res.GroupsErr)
	assert.Equal(t, "scim-user@databricks.com", res.User.UserName)
	assert.Equal(t, []string{"2 zeta", "1 alpha"}, groupPairs(res.Groups))
	assert.True(t, res.UserFromSCIM)
	assert.True(t, res.GroupsFromSCIM)
	assert.Equal(t, int32(1), scimCalls.Load())
}

// Only the parent-groups endpoint not enabled: the user stays from identity/me and the groups
// come from SCIM /Me.
func TestGetUserPrincipalAndGroupsFallsBackToSCIMForGroupsOnly(t *testing.T) {
	IsolateNotEnabledMemo(t)
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
		},
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(testserver.Request) any { return scimUserBody })

	res, err := GetUserPrincipalAndGroups(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", res.User.UserName)
	assert.Equal(t, []string{"2 zeta", "1 alpha"}, groupPairs(res.Groups))
	assert.False(t, res.UserFromSCIM)
	assert.True(t, res.GroupsFromSCIM)
}

// A failed SCIM read of the groups is a groups failure, not an error of the whole read.
func TestGetUserPrincipalAndGroupsSCIMGroupsFailureIsGroupsError(t *testing.T) {
	IsolateNotEnabledMemo(t)
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
		},
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(testserver.Request) any {
			return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "scim denied"}}
		})

	res, err := GetUserPrincipalAndGroups(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", res.User.UserName)
	assert.Nil(t, res.Groups)
	assert.False(t, res.GroupsFromSCIM)
	require.ErrorContains(t, res.GroupsErr, "scim denied")
}

// A groups failure is reported beside the user, never as the error, so the caller can fall
// back to the principal.
func TestGetUserPrincipalAndGroupsReportsGroupsErrorSeparately(t *testing.T) {
	IsolateNotEnabledMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user"}}
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "groups denied"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	res, err := GetUserPrincipalAndGroups(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", res.User.UserName)
	assert.Nil(t, res.Groups)
	require.ErrorContains(t, res.GroupsErr, "groups denied")
}

// An assumed group is rejected even when the groups read fails, and the groups read is
// canceled rather than left running.
func TestGetUserPrincipalAndGroupsRejectsAssumedGroupAndCancelsGroups(t *testing.T) {
	IsolateNotEnabledMemo(t)
	groupsSeen := make(chan struct{})
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		if !awaitRequest(groupsSeen) {
			return testserver.Response{StatusCode: http.StatusGatewayTimeout}
		}
		return map[string]any{"group": map[string]any{"group_id": "3000033333", "group_name": "data-engineers"}}
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(req testserver.Request) any {
		close(groupsSeen)
		blockUntilCanceled(req)
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "groups denied"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
		return GetUserPrincipalAndGroups(t.Context(), w)
	})
	assert.Nil(t, res)
	require.ErrorIs(t, err, ErrGroupPrincipal)
	assert.NotContains(t, err.Error(), "groups denied")
}

// A workspace that does not serve identity/me is remembered for the process, so the next
// lookup reads SCIM /Me without the 501 first. The memo is keyed by workspace (host and workspace
// ID) and by profile, so another workspace ID on the same host is read through identity/me again;
// TestNotEnabledIsRememberedPerProfile covers the profile part.
func TestNotEnabledIsRememberedPerWorkspace(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var meCalls, scimCalls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		meCalls.Add(1)
		return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
	})
	server.Handle("GET", scimMePath, func(testserver.Request) any {
		scimCalls.Add(1)
		return scimUserBody
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	for range 2 {
		user, err := GetCurrentUserOnce(t.Context(), w)
		require.NoError(t, err)
		assert.Equal(t, "scim-user@databricks.com", user.UserName)
	}
	assert.Equal(t, int32(1), meCalls.Load())
	assert.Equal(t, int32(2), scimCalls.Load())

	other, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "4242"})
	require.NoError(t, err)
	_, err = GetCurrentUserOnce(t.Context(), other)
	require.NoError(t, err)
	assert.Equal(t, int32(2), meCalls.Load())
}

// Once the parent-groups endpoint is remembered as not enabled, the groups come from SCIM /Me
// without asking the parent-groups endpoint again.
func TestNotEnabledParentGroupsAreRemembered(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var parentCalls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(testserver.Request) any {
		parentCalls.Add(1)
		return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
	})
	server.Handle("GET", scimMePath, func(testserver.Request) any { return scimUserBody })
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	for range 2 {
		res, err := GetUserPrincipalAndGroups(t.Context(), w)
		require.NoError(t, err)
		assert.Equal(t, "test-user", res.User.UserName)
		assert.True(t, res.GroupsFromSCIM)
		assert.Equal(t, []string{"2 zeta", "1 alpha"}, groupPairs(res.Groups))
	}
	assert.Equal(t, int32(1), parentCalls.Load())
}

// Concurrent lookups share the memo safely and all return the user.
func TestNotEnabledMemoIsSafeForConcurrentLookups(t *testing.T) {
	IsolateNotEnabledMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
	})
	server.Handle("GET", scimMePath, func(testserver.Request) any { return scimUserBody })
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	errs := make(chan error, 8)
	for range 8 {
		go func() {
			user, err := GetCurrentUserOnce(t.Context(), w)
			if err == nil && user.UserName != "scim-user@databricks.com" {
				err = errors.New("unexpected user " + user.UserName)
			}
			errs <- err
		}()
	}
	for range 8 {
		require.NoError(t, <-errs)
	}
}

// The advisory groups reads make one attempt. The SDK would retry a 429 or a 503 until the groups
// timeout, so a throttled endpoint would hold the command for the whole window.
func TestGroupsReadsMakeOneAttempt(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			IsolateNotEnabledMemo(t)
			var parentCalls, scimCalls atomic.Int32
			w := newWorkspaceWithSCIM(t,
				func(testserver.Request) any {
					return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
				},
				func(testserver.Request) any {
					parentCalls.Add(1)
					return testserver.Response{StatusCode: status, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "busy"}}
				},
				func(testserver.Request) any {
					scimCalls.Add(1)
					return testserver.Response{StatusCode: status, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "busy"}}
				})

			res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
				return GetUserPrincipalAndGroups(t.Context(), w)
			})
			require.NoError(t, err)
			require.Error(t, res.GroupsErr)
			assert.Equal(t, int32(1), parentCalls.Load())
			assert.Equal(t, int32(0), scimCalls.Load())
		})
	}
}

// The SCIM groups fallback of a workspace without the parent-groups endpoint makes one attempt
// too: a 503 on it leaves the groups unknown after one request.
func TestSCIMGroupsReadMakesOneAttempt(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
		},
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND") },
		func(testserver.Request) any {
			scimCalls.Add(1)
			return testserver.Response{StatusCode: http.StatusServiceUnavailable, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
		})

	res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
		return GetUserPrincipalAndGroups(t.Context(), w)
	})
	require.NoError(t, err)
	require.Error(t, res.GroupsErr)
	assert.Equal(t, int32(1), scimCalls.Load())
}

// cmd/root sets user-agent entries on the command context before the lookup, and the two identity
// reads of the bundle path share it. Tagging the context once keeps this package's own tag out of
// the shared slice. The SDK's request visitors still append to each request's context, which
// derives from it. With three caller entries the slice is full once the CLI's tag is added, so the
// SDK's appends reallocate and -race reports nothing; with two entries it reports a race.
func TestGetUserPrincipalAndGroupsSharesCommandContextRace(t *testing.T) {
	IsolateNotEnabledMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		return map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(testserver.Request) any {
		return map[string]any{"me_transitive_parent_groups": []map[string]any{{"group_id": "11", "group_name": "eng"}}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	ctx := useragent.InContext(t.Context(), "cmd", "bundle-validate")
	ctx = useragent.InContext(ctx, "cmd-exec-id", "exec-1")
	ctx = useragent.InContext(ctx, "upstream", "terraform")
	res, err := GetUserPrincipalAndGroups(ctx, w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", res.User.UserName)
	assert.Equal(t, []iam.ComplexValue{{Value: "11", Display: "eng"}}, res.Groups)
}

// The memo is keyed by profile and auth type as well as by workspace: two profiles on one host
// are two principals, and one profile's not-enabled answer does not reach the other. A profile
// with another auth type is another principal too.
func TestNotEnabledIsRememberedPerProfile(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var meCalls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		meCalls.Add(1)
		return notEnabledResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED")
	})
	server.Handle("GET", scimMePath, func(testserver.Request) any { return scimUserBody })
	base, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "77"})
	require.NoError(t, err)

	lookup := func(profile, authType string) {
		t.Helper()
		base.Config.Profile = profile
		base.Config.AuthType = authType
		_, err := GetCurrentUserOnce(t.Context(), base)
		require.NoError(t, err)
	}

	lookup("alpha", "pat")
	assert.Equal(t, int32(1), meCalls.Load())
	lookup("alpha", "pat")
	assert.Equal(t, int32(1), meCalls.Load(), "the same profile reads SCIM without asking identity/me again")
	lookup("beta", "pat")
	assert.Equal(t, int32(2), meCalls.Load(), "another profile on the same host asks identity/me")
	lookup("alpha", "oauth")
	assert.Equal(t, int32(3), meCalls.Load(), "the same profile with another auth type asks identity/me")
}

// On the SCIM fallback, GetUserPrincipalUserName asks for userName alone, so the response omits
// the groups and entitlements of the full user, as the air run lookup did before identity/me.
func TestGetUserPrincipalUserNameFallbackAsksForUserNameOnly(t *testing.T) {
	IsolateNotEnabledMemo(t)
	var attributes atomic.Value
	var identityCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			identityCalls.Add(1)
			return notEnabledResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED")
		},
		func(testserver.Request) any { return notEnabledResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED") },
		func(req testserver.Request) any {
			attributes.Store(req.URL.Query().Get("attributes"))
			return map[string]any{"userName": "scim-user@databricks.com"}
		})
	httptransport.RetryReads(w.Config)

	user, err := GetUserPrincipalUserName(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, "scim-user@databricks.com", user.UserName)
	assert.Equal(t, "userName", attributes.Load())
	assert.Equal(t, int32(1), identityCalls.Load())
}
