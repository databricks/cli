package iamutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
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

func TestMeToUser(t *testing.T) {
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
			name:    "user without username",
			me:      identityMe{User: &iamv2.User{UserId: "1000012345", AccountUserStatus: iamv2.StateActive}},
			wantErr: true,
		},
		{
			name:    "user with blank username",
			me:      identityMe{User: &iamv2.User{UserId: "1000012345", Username: "   ", AccountUserStatus: iamv2.StateActive}},
			wantErr: true,
		},
		{
			name:    "service principal without application id",
			me:      identityMe{ServicePrincipal: &iamv2.ServicePrincipal{ServicePrincipalId: "2000022222", DisplayName: "deploy-sp"}},
			wantErr: true,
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

func TestSCIMFallbackRetriesTransientReadFailures(t *testing.T) {
	reads := []struct {
		name string
		read func(context.Context, *databricks.WorkspaceClient) (*iam.User, error)
	}{
		{
			name: "current user",
			read: GetCurrentUser,
		},
		{
			name: "user principal",
			read: GetUserPrincipal,
		},
		{
			name: "user name",
			read: GetUserPrincipalUserName,
		},
		{
			name: "bundle",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
				res, err := GetUserPrincipalAndGroups(ctx, w)
				if err != nil {
					return nil, err
				}
				return res.User, nil
			},
		},
	}
	for _, read := range reads {
		t.Run(read.name, func(t *testing.T) {
			for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusForbidden} {
				t.Run(http.StatusText(status), func(t *testing.T) {
					ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
					var identityCalls, scimCalls atomic.Int32
					w := newWorkspaceWithSCIM(t,
						func(testserver.Request) any {
							identityCalls.Add(1)
							return errorResponse(http.StatusBadGateway, "TEMPORARILY_UNAVAILABLE")
						},
						func(testserver.Request) any { return map[string]any{} },
						func(testserver.Request) any {
							if scimCalls.Add(1) == 1 {
								return errorResponse(status, "TEMPORARILY_UNAVAILABLE")
							}
							return scimUserBody
						})
					httptransport.RetryReads(w.Config)
					user, err := read.read(ctx, w)
					if status == http.StatusForbidden {
						require.Error(t, err)
						assert.Equal(t, int32(1), scimCalls.Load())
					} else {
						require.NoError(t, err)
						assert.Equal(t, "scim-user@databricks.com", user.UserName)
						assert.Equal(t, int32(2), scimCalls.Load())
					}
					assert.Equal(t, int32(1), identityCalls.Load())
				})
			}
		})
	}
}

func TestSCIMFallbackSingleAttemptAfterTransportOrTimeout(t *testing.T) {
	reads := []struct {
		name string
		read func(context.Context, *databricks.WorkspaceClient) (*iam.User, error)
	}{
		{
			name: "current user",
			read: GetCurrentUser,
		},
		{
			name: "current user once",
			read: GetCurrentUserOnce,
		},
		{
			name: "user principal",
			read: GetUserPrincipal,
		},
		{
			name: "user principal once",
			read: GetUserPrincipalOnce,
		},
		{
			name: "user name",
			read: GetUserPrincipalUserName,
		},
		{
			name: "bundle",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
				res, err := GetUserPrincipalAndGroups(ctx, w)
				if err != nil {
					return nil, err
				}
				if !res.UserFromSCIM || !res.GroupsFromSCIM {
					return nil, errors.New("bundle did not use SCIM for user and groups")
				}
				return res.User, nil
			},
		},
	}
	for _, read := range reads {
		for _, reason := range []string{fallbackReasonTransport, fallbackReasonTimeout} {
			for _, status := range []int{http.StatusOK, http.StatusInternalServerError, http.StatusServiceUnavailable} {
				name := read.name + "/" + reason + "/" + http.StatusText(status)
				t.Run(name, func(t *testing.T) {
					var identityCalls, scimCalls atomic.Int32
					var mu sync.Mutex
					var agents []string
					w := newWorkspaceWithSCIM(t,
						func(testserver.Request) any {
							identityCalls.Add(1)
							return identityMeUserBody
						},
						func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []any{}} },
						func(req testserver.Request) any {
							scimCalls.Add(1)
							mu.Lock()
							agents = append(agents, req.Headers.Get("User-Agent"))
							mu.Unlock()
							// Only the first read's single attempt sees the failed answer; the
							// memo-served read makes its own request.
							if scimCalls.Load() == 1 && status != http.StatusOK {
								return errorResponse(status, "TEMPORARILY_UNAVAILABLE")
							}
							return scimUserBody
						})
					w.Config.RetryTimeoutSeconds = 3
					if reason == fallbackReasonTransport {
						c, err := client.New(w.Config)
						require.NoError(t, err)
						require.NoError(t, c.Do(t.Context(), http.MethodPost, "/__testserver/fault", nil, nil, map[string]any{
							"pattern": "GET " + identityMePath, "times": 100, "truncate": true,
						}, nil))
					} else {
						// The identity/me request fails with a timeout error at once, so the
						// subtest does not wait out a real HTTP timeout.
						w.Config.HTTPTransport = timeoutTransport{base: http.DefaultTransport}
					}
					ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
					for attempt := range 2 {
						user, err := read.read(ctx, w)
						if attempt == 0 && status != http.StatusOK {
							require.Error(t, err)
						} else {
							// The second read is served from the memo and makes its own request,
							// which succeeds; whether it retries is up to the read itself.
							require.NoError(t, err)
							assert.Equal(t, "scim-user@databricks.com", user.UserName)
						}
						if attempt == 0 {
							assert.Equal(t, int32(1), scimCalls.Load(), "the fallback after a transport error or timeout is a single attempt")
						} else {
							assert.Greater(t, scimCalls.Load(), int32(1), "the memo-served read makes its own request")
						}
					}
					// The timed-out identity/me request never reaches the server.
					wantIdentity := int32(0)
					if reason == fallbackReasonTransport {
						wantIdentity = 1
					}
					assert.Equal(t, wantIdentity, identityCalls.Load())
					mu.Lock()
					defer mu.Unlock()
					require.NotEmpty(t, agents)
					assert.Contains(t, agents[0], "current-user-fallback-reason/"+reason)
					for _, agent := range agents[1:] {
						assert.Contains(t, agent, "current-user-fallback-reason/memo")
					}
				})
			}
		}
	}
}

// rejectedTokenTransport answers the token request with a 401 the SDK does not retry, and
// counts the token requests. Other requests reach the server.
type rejectedTokenTransport struct {
	base      http.RoundTripper
	tokenPath string

	mu     sync.Mutex
	tokens int
}

func (t *rejectedTokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == t.tokenPath {
		t.mu.Lock()
		t.tokens++
		t.mu.Unlock()
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Status:     "401 Unauthorized",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_client"}`)),
			Request:    r,
		}, nil
	}
	return t.base.RoundTrip(r)
}

func (t *rejectedTokenTransport) tokenRequests() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tokens
}

// When the token is rejected, every SDK request would fetch it again, and SCIM would fail the
// same way. Each read authenticates once and returns that error without falling back or
// sending an identity/me or SCIM request.
func TestCurrentUserReadsFailWhenTheTokenIsRejected(t *testing.T) {
	isolateSCIMFallbackMemo(t)
	var identityCalls, scimCalls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	testserver.AddDefaultHandlers(server)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		identityCalls.Add(1)
		return identityMeUserBody
	})
	server.Handle("GET", scimMePath, func(testserver.Request) any {
		scimCalls.Add(1)
		return scimUserBody
	})
	tokens := &rejectedTokenTransport{base: http.DefaultTransport, tokenPath: "/oidc/v1/token"}
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:          server.URL,
		AuthType:      "oauth-m2m",
		ClientID:      "client-id",
		ClientSecret:  "client-secret",
		HTTPTransport: tokens,
	})
	require.NoError(t, err)

	_, err = GetCurrentUser(t.Context(), w)
	require.ErrorContains(t, err, "invalid_client")
	assert.Equal(t, 1, tokens.tokenRequests())
	_, err = GetUserPrincipalAndGroups(t.Context(), w)
	require.Error(t, err)
	assert.Equal(t, 2, tokens.tokenRequests(), "each read authenticates once, not once per request")
	assert.Zero(t, identityCalls.Load())
	assert.Zero(t, scimCalls.Load())
}

// refusingTransport refuses requests to the named paths, as an unreachable workspace does,
// and counts the refused attempts per path. Other requests reach the server.
type refusingTransport struct {
	base  http.RoundTripper
	paths []string

	mu     sync.Mutex
	counts map[string]int
}

func (t *refusingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	for _, path := range t.paths {
		if r.URL.Path == path {
			t.mu.Lock()
			t.counts[path]++
			t.mu.Unlock()
			return nil, &url.Error{Op: http.MethodGet, URL: r.URL.String(), Err: errors.New("connection refused")}
		}
	}
	return t.base.RoundTrip(r)
}

func (t *refusingTransport) refused(path string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.counts[path]
}

// The SDK retries connection errors whatever ErrorRetriable says, so the single-attempt
// fallback must also bound the SDK's retry window: without that bound, the SCIM read retries
// until the window runs out.
func TestSCIMFallbackMakesOneAttemptWhenConnectionsAreRefused(t *testing.T) {
	for _, read := range []struct {
		name string
		read func(context.Context, *databricks.WorkspaceClient) error
	}{
		{
			name: "current user",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetCurrentUser(ctx, w)
				return err
			},
		},
		{
			name: "bundle",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetUserPrincipalAndGroups(ctx, w)
				return err
			},
		},
	} {
		t.Run(read.name, func(t *testing.T) {
			w := newWorkspaceWithSCIM(t,
				func(testserver.Request) any { return identityMeUserBody },
				func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []any{}} },
				func(testserver.Request) any { return scimUserBody })
			refusals := &refusingTransport{
				base:   http.DefaultTransport,
				paths:  []string{scimMePath},
				counts: map[string]int{},
			}
			w.Config.HTTPTransport = refusals
			w.Config.RetryTimeoutSeconds = 3
			// identity/me fails with a truncated response, which is a transport error too.
			c, err := client.New(w.Config)
			require.NoError(t, err)
			require.NoError(t, c.Do(t.Context(), http.MethodPost, "/__testserver/fault", nil, nil, map[string]any{
				"pattern": "GET " + identityMePath, "times": 100, "truncate": true,
			}, nil))
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			require.Error(t, read.read(ctx, w))
			assert.Equal(t, 1, refusals.refused(scimMePath), "the SCIM fallback makes one attempt")
		})
	}
}

// A read served from the memo keeps SCIM's retries: it skips identity/me, so it spends at
// most one SCIM window either way, and the retries are the ones main's SCIM read had.
func TestMemoServedFallbackRetriesTransientFailures(t *testing.T) {
	for _, read := range []struct {
		name string
		read func(context.Context, *databricks.WorkspaceClient) error
	}{
		{
			name: "current user",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetCurrentUser(ctx, w)
				return err
			},
		},
		{
			name: "bundle",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetUserPrincipalAndGroups(ctx, w)
				return err
			},
		},
	} {
		t.Run(read.name, func(t *testing.T) {
			var identityCalls, scimCalls atomic.Int32
			var mu sync.Mutex
			var agents []string
			w := newWorkspaceWithSCIM(t,
				func(testserver.Request) any { identityCalls.Add(1); return identityMeUserBody },
				func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []any{}} },
				func(req testserver.Request) any {
					scimCalls.Add(1)
					mu.Lock()
					agents = append(agents, req.Headers.Get("User-Agent"))
					mu.Unlock()
					// The first read's single attempt and the memo read's first try both see
					// the 500; the memo read's retry succeeds.
					if scimCalls.Load() <= 2 {
						return errorResponse(http.StatusInternalServerError, "TEMPORARILY_UNAVAILABLE")
					}
					return scimUserBody
				})
			// The first read fails identity/me with a transport error, and its single SCIM
			// attempt answers 500.
			c, err := client.New(w.Config)
			require.NoError(t, err)
			require.NoError(t, c.Do(t.Context(), http.MethodPost, "/__testserver/fault", nil, nil, map[string]any{
				"pattern": "GET " + identityMePath, "times": 100, "truncate": true,
			}, nil))
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			require.Error(t, read.read(ctx, w))
			assert.Equal(t, int32(1), identityCalls.Load())
			assert.Equal(t, int32(1), scimCalls.Load())

			// The next read is served from the memo and retries the 500 to success.
			require.NoError(t, read.read(ctx, w))
			assert.Equal(t, int32(1), identityCalls.Load())
			assert.Equal(t, int32(3), scimCalls.Load())
			mu.Lock()
			defer mu.Unlock()
			require.NotEmpty(t, agents)
			assert.Contains(t, agents[0], "current-user-fallback-reason/transport")
			for _, agent := range agents[1:] {
				assert.Contains(t, agent, "current-user-fallback-reason/memo")
			}
		})
	}
}

// timeoutTransport fails identity/me requests with a timeout error at once, so the
// single-attempt tests do not wait out a real HTTP timeout. Other requests reach the server.
type timeoutTransport struct {
	base http.RoundTripper
}

func (t timeoutTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == identityMePath {
		return nil, context.DeadlineExceeded
	}
	return t.base.RoundTrip(r)
}

func TestSCIMFallbackReturnsCallerCancellation(t *testing.T) {
	for _, read := range []struct {
		name string
		read func(context.Context, *databricks.WorkspaceClient) error
	}{
		{
			name: "current user",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetCurrentUser(ctx, w)
				return err
			},
		},
		{
			name: "bundle",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetUserPrincipalAndGroups(ctx, w)
				return err
			},
		},
	} {
		t.Run(read.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var scimCalls atomic.Int32
			w := newWorkspaceWithSCIM(t, func(testserver.Request) any { return identityMeUserBody },
				func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []any{}} },
				func(req testserver.Request) any { scimCalls.Add(1); cancel(); blockUntilCanceled(req); return nil })
			c, err := client.New(w.Config)
			require.NoError(t, err)
			require.NoError(t, c.Do(t.Context(), http.MethodPost, "/__testserver/fault", nil, nil, map[string]any{
				"pattern": "GET " + identityMePath, "times": 100, "truncate": true,
			}, nil))
			assert.Equal(t, context.Canceled, read.read(ctx, w))
			assert.Equal(t, int32(1), scimCalls.Load())
		})
	}
}

func TestSCIMFallbackKeepsRetriesAfterIdentityHTTP500(t *testing.T) {
	for _, read := range []struct {
		name string
		read func(context.Context, *databricks.WorkspaceClient) error
	}{
		{
			name: "current user",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetCurrentUser(ctx, w)
				return err
			},
		},
		{
			name: "bundle",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetUserPrincipalAndGroups(ctx, w)
				return err
			},
		},
	} {
		for _, status := range []int{http.StatusInternalServerError, http.StatusServiceUnavailable} {
			t.Run(read.name+"/"+http.StatusText(status), func(t *testing.T) {
				var identityCalls, scimCalls atomic.Int32
				w := newWorkspaceWithSCIM(t,
					func(testserver.Request) any {
						identityCalls.Add(1)
						return errorResponse(http.StatusInternalServerError, "INTERNAL_ERROR")
					},
					func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []any{}} },
					func(testserver.Request) any {
						if scimCalls.Add(1)%2 == 1 {
							return errorResponse(status, "TEMPORARILY_UNAVAILABLE")
						}
						return scimUserBody
					})
				w.Config.RetryTimeoutSeconds = 3
				ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
				for attempt := range 2 {
					require.NoError(t, read.read(ctx, w))
					assert.Equal(t, int32((attempt+1)*2), scimCalls.Load())
				}
				assert.Equal(t, int32(1), identityCalls.Load())
			})
		}
	}
}

func TestSCIMFallbackStopsAfterRetriesRunOut(t *testing.T) {
	var scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any { return errorResponse(http.StatusBadGateway, "TEMPORARILY_UNAVAILABLE") },
		nil,
		func(testserver.Request) any {
			scimCalls.Add(1)
			return errorResponse(http.StatusBadGateway, "TEMPORARILY_UNAVAILABLE")
		})
	httptransport.RetryReads(w.Config)
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	_, err := GetCurrentUser(ctx, w)
	var apiErr *apierr.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	assert.Equal(t, int32(retry.MaxRetries+1), scimCalls.Load())
}

func TestSCIMFallbackStopsWhenDeadlineExpiresDuringRetryPause(t *testing.T) {
	var scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		identityMeNotFound,
		func(testserver.Request) any { return map[string]any{} },
		func(testserver.Request) any {
			scimCalls.Add(1)
			return errorResponse(http.StatusBadGateway, "TEMPORARILY_UNAVAILABLE")
		})
	httptransport.RetryReads(w.Config)
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	_, err := GetCurrentUser(ctx, w)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, int32(1), scimCalls.Load())
}

func TestListCurrentUserParentGroupsFollowsPages(t *testing.T) {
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
	// The SDK response fills ForceSendFields, so compare the fields the caller reads.
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.GroupId+" "+g.GroupName)
	}
	assert.Equal(t, []string{"11 eng", "12 ops", "13 users"}, names)
	assert.Equal(t, []string{"", "page2"}, pages)
}

// Workspace-local groups such as admins and users are named by the parent-groups
// response itself, so they resolve without any account group read.
func TestCurrentUserGroupsIncludesWorkspaceLocalGroups(t *testing.T) {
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

	parents, err := listCurrentUserParentGroups(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, []iam.ComplexValue{
		{Value: "79621542766305", Display: "account users"},
		{Value: "90000000000001", Display: "admins"},
		{Value: "86546749069356", Display: "users"},
	}, groupValues(parents))
}

// Workspace routing applies to both identity endpoints and the SCIM fallback.
func TestCurrentUserRequestsCarryWorkspaceIDHeader(t *testing.T) {
	isolateSCIMFallbackMemo(t)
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
		return identityMeUserBody
	}
	emptyParents := func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []map[string]any{}} }
	notEnabled := identityMeNotFound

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
	w := newWorkspaceWithSCIM(t, func(testserver.Request) any {
		return map[string]any{"group": map[string]any{"group_id": "3000033333", "group_name": "data-engineers"}}
	}, nil, nil)

	user, err := GetUserPrincipal(t.Context(), w)
	require.ErrorIs(t, err, ErrGroupPrincipal)
	assert.Nil(t, user)

	user, err = GetCurrentUser(t.Context(), w)
	require.ErrorIs(t, err, ErrGroupPrincipal)
	assert.Nil(t, user)

	user, err = GetCurrentUserOnce(t.Context(), w)
	require.ErrorIs(t, err, ErrGroupPrincipal)
	assert.Nil(t, user)
}

func TestGetUserPrincipalReturnsUser(t *testing.T) {
	w := newWorkspaceWithSCIM(t, func(testserver.Request) any { return identityMeUserBody }, nil, nil)

	user, err := GetUserPrincipal(t.Context(), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
}

// The CLI transport must not add retries to probes or advisory groups reads.
func TestSingleAttemptReadsWithRetryReadsTransport(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			for _, read := range []string{"identity user", "user principal", "parent groups", "scim groups"} {
				t.Run(read, func(t *testing.T) {
					var identityCalls, scimCalls atomic.Int32
					fail := func() testserver.Response {
						return testserver.Response{StatusCode: status, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE"}}
					}
					me := func(testserver.Request) any {
						identityCalls.Add(1)
						return fail()
					}
					parents := func(testserver.Request) any {
						identityCalls.Add(1)
						return fail()
					}
					scim := func(testserver.Request) any {
						scimCalls.Add(1)
						return fail()
					}
					w := newWorkspaceWithSCIM(t, me, parents, scim)
					httptransport.RetryReads(w.Config)

					var err error
					switch read {
					case "identity user":
						_, err = GetCurrentUserOnce(t.Context(), w)
					case "user principal":
						_, err = GetUserPrincipalOnce(t.Context(), w)
					case "parent groups":
						_, err = listCurrentUserParentGroups(t.Context(), w)
					case "scim groups":
						_, err = scimGroupsRead(t.Context(), w, "500")
					}
					require.Error(t, err)
					switch read {
					case "identity user", "user principal":
						assert.Equal(t, int32(1), identityCalls.Load())
						assert.Equal(t, int32(1), scimCalls.Load())
					case "parent groups":
						assert.Equal(t, int32(1), identityCalls.Load())
						assert.Equal(t, int32(0), scimCalls.Load())
					case "scim groups":
						assert.Equal(t, int32(0), identityCalls.Load())
						assert.Equal(t, int32(1), scimCalls.Load())
					}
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

var identityMeUserBody = map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user", "account_user_status": "ACTIVE"}}

// The unsorted groups show that the fallback passes them on as SCIM returns them.
var scimUserBody = map[string]any{
	"id":       "77",
	"userName": "scim-user@databricks.com",
	"groups":   []map[string]any{{"value": "2", "display": "zeta"}, {"value": "1", "display": "alpha"}},
}

// errorResponse is an identity/me answer that fails the read: the status and error code of a
// server error, for any failure a test needs.
func errorResponse(status int, errorCode string) testserver.Response {
	return testserver.Response{StatusCode: status, Body: map[string]any{"error_code": errorCode, "message": "Me API is not enabled."}}
}

func identityMeNotFound(testserver.Request) any {
	return errorResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND")
}

// newWorkspaceWithSCIM returns a workspace whose identity/me, parent-groups and SCIM /Me are
// answered by the given handlers. The handlers count their own calls where a test needs it.
func newWorkspaceWithSCIM(t *testing.T, me, parents, scim func(testserver.Request) any) *databricks.WorkspaceClient {
	t.Helper()
	isolateSCIMFallbackMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, me)
	if parents != nil {
		server.Handle("GET", identityMeTransitiveParentGroupsPath, parents)
	}
	if scim != nil {
		server.Handle("GET", scimMePath, scim)
	}
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	return w
}

func TestIdentityMeDecodeFailureRetriesSCIM(t *testing.T) {
	var scimCalls atomic.Int32
	var scimUA string
	w := newWorkspaceWithSCIM(t,
		func(req testserver.Request) any {
			assert.Equal(t, "application/json", req.Headers.Get("Accept"))
			return testserver.Response{Body: "not json"}
		},
		nil,
		func(req testserver.Request) any {
			scimUA = req.Headers.Get("User-Agent")
			if scimCalls.Add(1) == 1 {
				return errorResponse(http.StatusInternalServerError, "INTERNAL_ERROR")
			}
			return scimUserBody
		})

	_, err := readIdentityMe(t.Context(), w)
	require.ErrorIs(t, err, errIdentityMeDecode)
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	user, err := GetCurrentUser(ctx, w)
	require.NoError(t, err)
	assert.Equal(t, "scim-user@databricks.com", user.UserName)
	assert.Equal(t, int32(2), scimCalls.Load())
	assert.Contains(t, scimUA, "current-user-fallback-reason/decode")
}

// The identity/me user read falls back to SCIM /Me on any failure: any status, a body that
// cannot be decoded, or one that names no principal. The SDK may retry some failures. Each
// fallback reads the SCIM user once, and the fallback is remembered so the rest of the
// process reads SCIM at once.
func TestGetCurrentUserFallsBackToSCIMOnAnyIdentityMeFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		// answer is what identity/me answers every request of the read.
		answer testserver.Response
		// attempts is the identity/me request count, except for SDK-retried statuses.
		attempts   int32
		sdkRetried bool
	}{
		{
			name:     "bad request",
			answer:   errorResponse(http.StatusBadRequest, "INVALID_PARAMETER_VALUE"),
			attempts: 1,
		},
		{
			name:     "unauthenticated",
			answer:   errorResponse(http.StatusUnauthorized, "UNAUTHENTICATED"),
			attempts: 1,
		},
		{
			name:     "forbidden",
			answer:   errorResponse(http.StatusForbidden, "PERMISSION_DENIED"),
			attempts: 1,
		},
		{
			name:     "not found",
			answer:   errorResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND"),
			attempts: 1,
		},
		{
			name:     "not implemented",
			answer:   errorResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED"),
			attempts: 1,
		},
		{
			name:     "not found plain text body",
			answer:   testserver.Response{StatusCode: http.StatusNotFound, Body: "404 page not found"},
			attempts: 1,
		},
		{
			name:     "not found html body",
			answer:   testserver.Response{StatusCode: http.StatusNotFound, Body: "<html><body>Not Found</body></html>"},
			attempts: 1,
		},
		{
			name:     "undecodable body",
			answer:   testserver.Response{Body: "not json"},
			attempts: 1,
		},
		{
			name:     "no principal",
			answer:   testserver.Response{Body: map[string]any{}},
			attempts: 1,
		},
		{
			name:     "server error",
			answer:   errorResponse(http.StatusInternalServerError, "TEMPORARILY_UNAVAILABLE"),
			attempts: 1,
		},
		{
			name:     "bad gateway",
			answer:   errorResponse(http.StatusBadGateway, "TEMPORARILY_UNAVAILABLE"),
			attempts: 1,
		},
		{
			name:     "gateway timeout",
			answer:   errorResponse(http.StatusGatewayTimeout, "TEMPORARILY_UNAVAILABLE"),
			attempts: 1,
		},
		{
			name:       "too many requests",
			answer:     errorResponse(http.StatusTooManyRequests, "TOO_MANY_REQUESTS"),
			sdkRetried: true,
		},
		{
			name:       "service unavailable",
			answer:     errorResponse(http.StatusServiceUnavailable, "TEMPORARILY_UNAVAILABLE"),
			sdkRetried: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			var identityCalls, scimCalls atomic.Int32
			var scimUA string
			// The SDK retries 429 and 503 within its own window; keep that window short so the
			// test settles quickly.
			w := newWorkspaceWithSCIM(t,
				func(testserver.Request) any {
					identityCalls.Add(1)
					return tc.answer
				},
				identityMeNotFound,
				func(req testserver.Request) any {
					scimCalls.Add(1)
					scimUA = req.Headers.Get("User-Agent")
					return scimUserBody
				})
			w.Config.RetryTimeoutSeconds = 3
			httptransport.RetryReads(w.Config)

			user, err := GetCurrentUser(ctx, w)
			require.NoError(t, err)
			assert.Equal(t, "scim-user@databricks.com", user.UserName)
			if tc.sdkRetried {
				assert.GreaterOrEqual(t, identityCalls.Load(), int32(2))
			} else {
				assert.Equal(t, tc.attempts, identityCalls.Load())
			}
			assert.Equal(t, int32(1), scimCalls.Load())
			wantReason := "decode"
			if tc.answer.StatusCode >= 400 {
				wantReason = strconv.Itoa(tc.answer.StatusCode)
			}
			assert.Contains(t, scimUA, "current-user-fallback-reason/"+wantReason)

			// The fallback is remembered: the next read goes straight to SCIM.
			_, err = GetCurrentUserOnce(ctx, w)
			require.NoError(t, err)
			if !tc.sdkRetried {
				assert.Equal(t, tc.attempts, identityCalls.Load())
			}
			assert.Equal(t, int32(2), scimCalls.Load())
			assert.Contains(t, scimUA, "current-user-fallback-reason/memo")
		})
	}
}

// A 200 naming a user without a username, or a service principal without an application ID,
// is no principal: the read falls back to SCIM /Me like any other identity/me failure.
func TestGetCurrentUserFallsBackToSCIMOnBlankPrincipalName(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "blank username",
			body: `{"user": {"user_id": "1", "username": "   ", "account_user_status": "ACTIVE"}}`,
		},
		{
			name: "blank application id",
			body: `{"service_principal": {"service_principal_id": "2", "application_id": " ", "display_name": "deploy-sp"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var scimCalls atomic.Int32
			var scimUA string
			w := newWorkspaceWithSCIM(t,
				func(testserver.Request) any { return testserver.Response{Body: tc.body} },
				identityMeNotFound,
				func(req testserver.Request) any {
					scimCalls.Add(1)
					scimUA = req.Headers.Get("User-Agent")
					return scimUserBody
				})

			user, err := GetCurrentUser(t.Context(), w)
			require.NoError(t, err)
			assert.Equal(t, "scim-user@databricks.com", user.UserName)
			assert.Equal(t, int32(1), scimCalls.Load())
			assert.Contains(t, scimUA, "current-user-fallback-reason/decode")
		})
	}
}

// A caller with a deadline, such as the profile probe, still reaches the SCIM fallback
// when identity/me fails persistently: the identity/me read gets half the remaining
// deadline, and the fallback runs with what is left of it.
func TestReadPrincipalReachesSCIMFallbackBeforeDeadline(t *testing.T) {
	var identityCalls, scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			identityCalls.Add(1)
			return errorResponse(http.StatusServiceUnavailable, "TEMPORARILY_UNAVAILABLE")
		},
		identityMeNotFound,
		func(req testserver.Request) any {
			scimCalls.Add(1)
			return scimUserBody
		})
	w.Config.RetryTimeoutSeconds = 5
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")

	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	user, err := GetCurrentUserOnce(ctx, w)
	require.NoError(t, err)
	assert.Equal(t, "scim-user@databricks.com", user.UserName)
	assert.GreaterOrEqual(t, identityCalls.Load(), int32(1))
	assert.Equal(t, int32(1), scimCalls.Load())
}

// A canceled caller context is returned as-is: a Ctrl-C must not start the SCIM request, and
// the read it cut short is not remembered as a failure.
func TestGetCurrentUserDoesNotFallBackOnACanceledContext(t *testing.T) {
	var scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			return errorResponse(http.StatusInternalServerError, "TEMPORARILY_UNAVAILABLE")
		},
		func(testserver.Request) any {
			return errorResponse(http.StatusInternalServerError, "TEMPORARILY_UNAVAILABLE")
		},
		func(testserver.Request) any {
			scimCalls.Add(1)
			return scimUserBody
		})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := GetCurrentUser(ctx, w)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, int32(0), scimCalls.Load())
	assert.False(t, isSCIMFallbackRemembered(w, apiIdentityMe), "a canceled read is not a failure")
}

// The combined read returns the canceled caller context too, without the SCIM fallback.
func TestGetUserPrincipalAndGroupsDoesNotFallBackOnACanceledContext(t *testing.T) {
	var scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			return errorResponse(http.StatusInternalServerError, "TEMPORARILY_UNAVAILABLE")
		},
		func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []map[string]any{}} },
		func(testserver.Request) any {
			scimCalls.Add(1)
			return scimUserBody
		})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
		return GetUserPrincipalAndGroups(ctx, w)
	})
	assert.Nil(t, res)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, int32(0), scimCalls.Load())
	assert.False(t, isSCIMFallbackRemembered(w, apiIdentityMe))
}

func TestFallbackReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "client error status",
			err:  &apierr.APIError{ErrorCode: "PERMISSION_DENIED", StatusCode: http.StatusForbidden},
			want: "403",
		},
		{
			name: "server error status",
			err:  &apierr.APIError{ErrorCode: "TEMPORARILY_UNAVAILABLE", StatusCode: http.StatusInternalServerError},
			want: "500",
		},
		{
			name: "timeout",
			err:  fmt.Errorf("get: %w", context.DeadlineExceeded),
			want: "timeout",
		},
		{
			name: "SDK inactivity timeout",
			err:  &url.Error{Op: "Get", URL: "https://example.test", Err: errors.New("request timed out after 1m30s of inactivity")},
			want: "timeout",
		},
		{
			name: "no principal",
			err:  errNoPrincipal,
			want: "decode",
		},
		{
			name: "undecodable body",
			err:  fmt.Errorf("different wording: %w", errIdentityMeDecode),
			want: "decode",
		},
		{
			name: "unrelated error with SDK decode wording",
			err:  errors.New("failed to unmarshal response body"),
			want: "transport",
		},
		{
			name: "transport",
			err:  &url.Error{Op: "Get", URL: "https://example.com", Err: errors.New("connection refused")},
			want: "transport",
		},
		{
			name: "cut off body",
			err:  errors.New("response body: unexpected EOF"),
			want: "transport",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, fallbackReason(tc.err))
		})
	}
}

// The SCIM fallback request names why identity/me failed in its user agent, with the status it
// answered or the kind of failure below HTTP, so server request logs can count identity/me
// failures per command.
func TestFallbackRequestsCarryTheIdentityMeFailureReason(t *testing.T) {
	t.Run("transport", func(t *testing.T) {
		ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
		var scimUA string
		w := newWorkspaceWithSCIM(t,
			func(testserver.Request) any { return scimUserBody },
			identityMeNotFound,
			func(req testserver.Request) any {
				scimUA = req.Headers.Get("User-Agent")
				return scimUserBody
			})
		apiClient, err := client.New(w.Config)
		require.NoError(t, err)
		err = apiClient.Do(ctx, http.MethodPost, "/__testserver/fault", nil, nil, map[string]any{
			"pattern":  "GET " + identityMePath,
			"times":    retry.MaxRetries + 1,
			"truncate": true,
		}, nil)
		require.NoError(t, err)
		httptransport.RetryReads(w.Config)

		_, err = GetCurrentUser(ctx, w)
		require.NoError(t, err)
		assert.Contains(t, scimUA, "current-user-fallback-reason/transport")
	})

	t.Run("groups", func(t *testing.T) {
		var scimUA string
		w := newWorkspaceWithSCIM(t,
			func(testserver.Request) any {
				return identityMeUserBody
			},
			identityMeNotFound,
			func(req testserver.Request) any {
				scimUA = req.Headers.Get("User-Agent")
				return scimUserBody
			})

		res, err := GetUserPrincipalAndGroups(t.Context(), w)
		require.NoError(t, err)
		require.NoError(t, res.GroupsErr)
		assert.Contains(t, scimUA, "current-user-fallback-reason/404")
	})
}

// 400 is not a transient read, so with the CLI's read retrier the SCIM request is made once.
func TestUserReadsFallbackRejectsGroupCaller(t *testing.T) {
	reads := []struct {
		name string
		read func(context.Context, *databricks.WorkspaceClient) error
	}{
		{
			name: "GetCurrentUser",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetCurrentUser(ctx, w)
				return err
			},
		},
		{
			name: "GetCurrentUserOnce",
			read: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := GetCurrentUserOnce(ctx, w)
				return err
			},
		},
	}
	for _, read := range reads {
		t.Run(read.name, func(t *testing.T) {
			var identityCalls, scimCalls atomic.Int32
			w := newWorkspaceWithSCIM(t,
				func(req testserver.Request) any {
					identityCalls.Add(1)
					return identityMeNotFound(req)
				},
				nil,
				func(testserver.Request) any {
					scimCalls.Add(1)
					return testserver.SCIMGroupCallerResponse()
				})
			httptransport.RetryReads(w.Config)
			require.ErrorIs(t, read.read(t.Context(), w), ErrGroupPrincipal)
			assert.Equal(t, int32(1), identityCalls.Load())
			assert.Equal(t, int32(1), scimCalls.Load())
		})
	}
}

// The combined read reports the group caller on the fallback too: its single SCIM /Me call is
// the answer, and the concurrent groups read is canceled rather than left running.
func TestGetUserPrincipalAndGroupsFallbackRejectsGroupCaller(t *testing.T) {
	var identityCalls, scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(req testserver.Request) any {
			identityCalls.Add(1)
			return identityMeNotFound(req)
		},
		func(req testserver.Request) any {
			identityCalls.Add(1)
			return identityMeNotFound(req)
		},
		func(testserver.Request) any {
			scimCalls.Add(1)
			return testserver.SCIMGroupCallerResponse()
		})
	httptransport.RetryReads(w.Config)

	res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
		return GetUserPrincipalAndGroups(t.Context(), w)
	})
	assert.Nil(t, res)
	require.ErrorIs(t, err, ErrGroupPrincipal)
	assert.GreaterOrEqual(t, identityCalls.Load(), int32(1))
	assert.LessOrEqual(t, identityCalls.Load(), int32(2))
	assert.Equal(t, int32(1), scimCalls.Load(), "a 400 is not retried")
}

// Every request that reads the current user names the API that served it in the user agent,
// so request logs show the path taken. The SCIM call the CLI makes by design carries no tag.
func TestCurrentUserRequestsAreTaggedWithTheirAPI(t *testing.T) {
	var identityUA, scimUA string
	w := newWorkspaceWithSCIM(t,
		func(req testserver.Request) any {
			identityUA = req.Headers.Get("User-Agent")
			return identityMeUserBody
		},
		func(testserver.Request) any { return map[string]any{"me_transitive_parent_groups": []map[string]any{}} },
		func(req testserver.Request) any {
			scimUA = req.Headers.Get("User-Agent")
			return scimUserBody
		})
	_, err := GetCurrentUser(t.Context(), w)
	require.NoError(t, err)
	assert.Contains(t, identityUA, "current-user-api/identity-me")
	assert.NotContains(t, identityUA, "current-user-fallback-reason/")

	// The same workspace without identity/me: the fallback request carries the fallback tag.
	fallback := newWorkspaceWithSCIM(t,
		identityMeNotFound,
		identityMeNotFound,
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
	isolateSCIMFallbackMemo(t)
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
	isolateSCIMFallbackMemo(t)
	meSeen := make(chan struct{})
	groupsSeen := make(chan struct{})
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		close(meSeen)
		if !awaitRequest(groupsSeen) {
			return testserver.Response{StatusCode: http.StatusGatewayTimeout}
		}
		return identityMeUserBody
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

// identity/me failure wins over the groups read, which is canceled and waited for rather
// than left running. The user and groups then come from one SCIM /Me call.
func TestGetUserPrincipalAndGroupsFallbackCancelsGroupsRead(t *testing.T) {
	isolateSCIMFallbackMemo(t)
	groupsSeen := make(chan struct{})
	var scimCalls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(req testserver.Request) any {
		if !awaitRequest(groupsSeen) {
			return testserver.Response{StatusCode: http.StatusGatewayTimeout}
		}
		return identityMeNotFound(req)
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(req testserver.Request) any {
		close(groupsSeen)
		blockUntilCanceled(req)
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]any{"error_code": "PERMISSION_DENIED", "message": "groups denied"}}
	})
	server.Handle("GET", scimMePath, func(testserver.Request) any {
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
	assert.Equal(t, []string{"2 zeta", "1 alpha"}, groupPairs(res.Groups))
	assert.Equal(t, int32(1), scimCalls.Load())
}

// Any identity/me failure falls back for the bundle read, not just an unavailable endpoint.
func TestGetUserPrincipalAndGroupsFallsBackToSCIMForUserAndGroups(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer testserver.Response
	}{
		{
			name:   "forbidden",
			answer: errorResponse(http.StatusForbidden, "PERMISSION_DENIED"),
		},
		{
			name:   "server error",
			answer: errorResponse(http.StatusInternalServerError, "INTERNAL_ERROR"),
		},
		{
			name:   "undecodable",
			answer: testserver.Response{Body: "not json"},
		},
		{
			name:   "no principal",
			answer: testserver.Response{Body: map[string]any{}},
		},
		{
			name:   "not found",
			answer: errorResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND"),
		},
		{
			name:   "not implemented",
			answer: errorResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var identityCalls, scimCalls atomic.Int32
			w := newWorkspaceWithSCIM(t, func(testserver.Request) any { identityCalls.Add(1); return tc.answer },
				identityMeNotFound, func(testserver.Request) any { scimCalls.Add(1); return scimUserBody })
			res, err := GetUserPrincipalAndGroups(t.Context(), w)
			require.NoError(t, err)
			require.NoError(t, res.GroupsErr)
			assert.Equal(t, "scim-user@databricks.com", res.User.UserName)
			assert.Equal(t, []string{"2 zeta", "1 alpha"}, groupPairs(res.Groups))
			assert.True(t, res.UserFromSCIM)
			assert.True(t, res.GroupsFromSCIM)
			assert.Equal(t, int32(1), identityCalls.Load())
			assert.Equal(t, int32(1), scimCalls.Load())
		})
	}
}

// SCIM groups are complete enough only when the parent-groups endpoint is unavailable.
func TestGetUserPrincipalAndGroupsGroupsFallback(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		code     string
		fallback bool
	}{
		{
			name:   "forbidden",
			status: http.StatusForbidden,
			code:   "PERMISSION_DENIED",
		},
		{
			name:   "server error",
			status: http.StatusInternalServerError,
			code:   "INTERNAL_ERROR",
		},
		{
			name:   "throttled",
			status: http.StatusTooManyRequests,
			code:   "TOO_MANY_REQUESTS",
		},
		{
			name:   "unavailable",
			status: http.StatusServiceUnavailable,
			code:   "TEMPORARILY_UNAVAILABLE",
		},
		{
			name:     "not found",
			status:   http.StatusNotFound,
			code:     "RESOURCE_DOES_NOT_EXIST",
			fallback: true,
		},
		{
			name:     "not implemented",
			status:   http.StatusNotImplemented,
			code:     "TEST_ERROR",
			fallback: true,
		},
		{
			name:     "endpoint code",
			status:   http.StatusBadRequest,
			code:     "ENDPOINT_NOT_FOUND",
			fallback: true,
		},
		{
			name:     "feature code",
			status:   http.StatusBadRequest,
			code:     "FEATURE_DISABLED",
			fallback: true,
		},
		{
			name:     "implementation code",
			status:   http.StatusBadRequest,
			code:     "NOT_IMPLEMENTED",
			fallback: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var parentCalls, scimCalls atomic.Int32
			w := newWorkspaceWithSCIM(t, func(testserver.Request) any { return identityMeUserBody },
				func(testserver.Request) any { parentCalls.Add(1); return errorResponse(tc.status, tc.code) },
				func(testserver.Request) any { scimCalls.Add(1); return scimUserBody })
			res, err := GetUserPrincipalAndGroups(t.Context(), w)
			require.NoError(t, err)
			assert.Equal(t, "test-user", res.User.UserName)
			assert.False(t, res.UserFromSCIM)
			assert.Equal(t, int32(1), parentCalls.Load())
			assert.True(t, IdentityMeFailedInProcess())
			if tc.fallback {
				require.NoError(t, res.GroupsErr)
				assert.Equal(t, []string{"2 zeta", "1 alpha"}, groupPairs(res.Groups))
				assert.True(t, res.GroupsFromSCIM)
				assert.Equal(t, int32(1), scimCalls.Load())
			} else {
				require.Error(t, res.GroupsErr)
				assert.Nil(t, res.Groups)
				assert.False(t, res.GroupsFromSCIM)
				assert.Zero(t, scimCalls.Load())
				assert.False(t, isSCIMFallbackRemembered(w, apiParentGroups))
				assert.False(t, isSCIMFallbackRemembered(w, apiIdentityMe))
			}
		})
	}
}

func TestParentGroupsTimeoutIsNotFallback(t *testing.T) {
	originalTimeout := groupsReadTimeout
	groupsReadTimeout = 50 * time.Millisecond
	t.Cleanup(func() { groupsReadTimeout = originalTimeout })
	w := newWorkspaceWithSCIM(t, func(testserver.Request) any { return identityMeUserBody },
		func(req testserver.Request) any { blockUntilCanceled(req); return nil },
		func(testserver.Request) any { t.Error("unexpected SCIM request"); return nil })
	res, err := getWithin(t, func() (*CurrentUserAndGroups, error) {
		return GetUserPrincipalAndGroups(t.Context(), w)
	})
	require.NoError(t, err)
	require.Error(t, res.GroupsErr)
	assert.False(t, res.GroupsFromSCIM)
	assert.True(t, IdentityMeFailedInProcess())
}

func TestParentGroupsTransportFailureLeavesGroupsUnknown(t *testing.T) {
	w := newWorkspaceWithSCIM(t, func(testserver.Request) any { return identityMeUserBody },
		func(testserver.Request) any {
			return map[string]any{"me_transitive_parent_groups": []map[string]any{{"group_id": "1", "group_name": "users"}}}
		},
		func(testserver.Request) any { t.Error("unexpected SCIM request"); return nil })
	c, err := client.New(w.Config)
	require.NoError(t, err)
	require.NoError(t, c.Do(t.Context(), http.MethodPost, "/__testserver/fault", nil, nil, map[string]any{
		"pattern": "GET " + identityMeTransitiveParentGroupsPath, "times": 1, "truncate": true,
	}, nil))
	res, err := GetUserPrincipalAndGroups(t.Context(), w)
	require.NoError(t, err)
	require.Error(t, res.GroupsErr)
	assert.True(t, IdentityMeFailedInProcess())
	assert.False(t, res.GroupsFromSCIM)
}

func TestGetUserPrincipalAndGroupsCanceledDuringGroupsRead(t *testing.T) {
	isolateSCIMFallbackMemo(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := testserver.New(t)
	t.Cleanup(server.Close)
	userDone := make(chan struct{})
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		defer close(userDone)
		return identityMeUserBody
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(req testserver.Request) any {
		<-userDone
		// Let the successful user response reach the client before canceling the groups read.
		<-time.After(100 * time.Millisecond)
		cancel()
		blockUntilCanceled(req)
		return nil
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	res, err := GetUserPrincipalAndGroups(ctx, w)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, res)
	assert.False(t, IdentityMeFailedInProcess())
}

func TestSCIMGroupsFallbackFailure(t *testing.T) {
	var calls atomic.Int32
	w := newWorkspaceWithSCIM(t, func(testserver.Request) any { return identityMeUserBody }, identityMeNotFound,
		func(testserver.Request) any {
			calls.Add(1)
			return errorResponse(http.StatusServiceUnavailable, "TEMPORARILY_UNAVAILABLE")
		})
	res, err := GetUserPrincipalAndGroups(t.Context(), w)
	require.NoError(t, err)
	require.Error(t, res.GroupsErr)
	assert.Nil(t, res.Groups)
	assert.False(t, res.GroupsFromSCIM)
	assert.Equal(t, int32(1), calls.Load())
}

func TestSCIMGroupsFallbackCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := newWorkspaceWithSCIM(t, func(testserver.Request) any { return identityMeUserBody }, identityMeNotFound,
		func(req testserver.Request) any { cancel(); blockUntilCanceled(req); return nil })
	res, err := GetUserPrincipalAndGroups(ctx, w)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, res)
	assert.False(t, IdentityMeFailedInProcess())
}

// An assumed group is rejected even when the groups read fails, and the groups read is
// canceled rather than left running.
func TestGetUserPrincipalAndGroupsRejectsAssumedGroupAndCancelsGroups(t *testing.T) {
	isolateSCIMFallbackMemo(t)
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

// Once the parent-groups endpoint is remembered as failed, the groups come from SCIM /Me
// without asking the parent-groups endpoint again.
func TestSCIMFallbackParentGroupsAreRemembered(t *testing.T) {
	isolateSCIMFallbackMemo(t)
	var parentCalls atomic.Int32
	var scimUA []string
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		return identityMeUserBody
	})
	server.Handle("GET", identityMeTransitiveParentGroupsPath, func(req testserver.Request) any {
		parentCalls.Add(1)
		return identityMeNotFound(req)
	})
	server.Handle("GET", scimMePath, func(req testserver.Request) any {
		scimUA = append(scimUA, req.Headers.Get("User-Agent"))
		return scimUserBody
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	var logs bytes.Buffer
	ctx := log.NewContext(t.Context(), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: log.LevelDebug})))
	for range 2 {
		res, err := GetUserPrincipalAndGroups(ctx, w)
		require.NoError(t, err)
		assert.Equal(t, "test-user", res.User.UserName)
		assert.True(t, res.GroupsFromSCIM)
		assert.Equal(t, []string{"2 zeta", "1 alpha"}, groupPairs(res.Groups))
	}
	assert.Equal(t, int32(1), parentCalls.Load())
	require.Len(t, scimUA, 2)
	assert.Contains(t, scimUA[0], "current-user-fallback-reason/404")
	assert.Contains(t, scimUA[1], "current-user-fallback-reason/memo")
	assert.Contains(t, logs.String(), "the identity/me parent groups failed (Me API is not enabled.")
	assert.Contains(t, logs.String(), "the identity/me parent groups failed earlier in this process; reading the groups from SCIM /Me")
}

func TestGetUserPrincipalAndGroupsUsesIdentityMeMemo(t *testing.T) {
	var meCalls, groupsCalls, scimCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(req testserver.Request) any { meCalls.Add(1); return identityMeNotFound(req) },
		func(req testserver.Request) any { groupsCalls.Add(1); return identityMeNotFound(req) },
		func(testserver.Request) any { scimCalls.Add(1); return scimUserBody })
	_, err := GetCurrentUserOnce(t.Context(), w)
	require.NoError(t, err)
	res, err := GetUserPrincipalAndGroups(t.Context(), w)
	require.NoError(t, err)
	assert.True(t, res.UserFromSCIM)
	assert.True(t, res.GroupsFromSCIM)
	assert.Equal(t, int32(1), meCalls.Load())
	assert.Zero(t, groupsCalls.Load())
	assert.Equal(t, int32(2), scimCalls.Load())
}

// Concurrent lookups share the memo safely and all return the user.
func TestSCIMFallbackMemoIsSafeForConcurrentLookups(t *testing.T) {
	isolateSCIMFallbackMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, identityMeNotFound)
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

// The concurrent reads share the command's user-agent context. With two caller entries,
// the SDK's request visitors can append to the same underlying slice.
func TestGetUserPrincipalAndGroupsSharesCommandContextRace(t *testing.T) {
	isolateSCIMFallbackMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		return identityMeUserBody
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
// are two principals, and one profile's failed read does not reach the other. A profile
// with another auth type is another principal too.
func TestSCIMFallbackIsRememberedPerProfile(t *testing.T) {
	isolateSCIMFallbackMemo(t)
	var meCalls atomic.Int32
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", identityMePath, func(testserver.Request) any {
		meCalls.Add(1)
		return errorResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED")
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
	base.Config.WorkspaceID = "78"
	lookup("alpha", "pat")
	assert.Equal(t, int32(4), meCalls.Load(), "another workspace asks identity/me")
}

// On the SCIM fallback, GetUserPrincipalUserName asks for userName alone, so the response omits
// the groups and entitlements of the full user, as the air run lookup did before identity/me.
func TestGetUserPrincipalUserNameFallbackAsksForUserNameOnly(t *testing.T) {
	var attributes atomic.Value
	var identityCalls atomic.Int32
	w := newWorkspaceWithSCIM(t,
		func(testserver.Request) any {
			identityCalls.Add(1)
			return errorResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED")
		},
		func(testserver.Request) any { return errorResponse(http.StatusNotImplemented, "NOT_IMPLEMENTED") },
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
