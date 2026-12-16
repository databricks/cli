package iamutil

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/iamv2"
	"github.com/databricks/databricks-sdk-go/useragent"
	"golang.org/x/sync/errgroup"
)

const (
	// groupsReadTimeout bounds one groups read. The groups are advisory, so a slow read is
	// reported as unknown groups rather than stalling the command. Groups reads are not retried.
	groupsReadTimeout = 10 * time.Second

	identityMePath                       = "/api/2.0/identity/me"
	identityMeTransitiveParentGroupsPath = "/api/2.0/identity/me/transitive-parent-groups"

	scimMePath = "/api/2.0/preview/scim/v2/Me"

	// scimGroupCallerMessage is the sentence the server answers a caller authorized by an
	// assumed group on SCIM /Me, whose response schema fits no group.
	scimGroupCallerMessage = "scim/Me is not supported when the caller is a group identity"

	// currentUserAPIKey is the user-agent key that names the API a current-user request went to,
	// so request logs show whether identity/me or the SCIM /Me fallback served it. The SCIM
	// calls that stay on SCIM by design (current-user me, the workspace-ID lookup) carry no tag.
	currentUserAPIKey          = "current-user-api"
	currentUserAPIIdentityMe   = "identity-me"
	currentUserAPISCIMFallback = "scim-me-fallback"

	// fallbackReasonKey is the user-agent key that names why a SCIM fallback request runs: the
	// HTTP status identity/me answered, transport, timeout or decode for a failure below HTTP,
	// or memo when an earlier read in this process already saw the failure. The small value
	// set keeps server request logs countable.
	fallbackReasonKey  = "current-user-fallback-reason"
	fallbackReasonMemo = "memo"
)

// errNoPrincipal is what identity/me answers when its 200 body names no user, group or
// service principal.
var errNoPrincipal = errors.New("identity/me returned no principal")

// errParentGroupsRemembered stands in for the parent-groups read when an earlier read in this
// process already saw that endpoint fail, so the groups come from SCIM /Me without asking
// identity/me again.
var errParentGroupsRemembered = errors.New("identity/me parent groups are remembered as failed")

// identityMeFailed records that an identity/me read was attempted and failed in this process.
// Deploy telemetry reports it (IdentityMeFailedInProcess), so a SCIM fallback caused by a
// failure can be told apart from one served from the per-workspace memo or the current-user
// cache.
var identityMeFailed atomic.Bool

// IdentityMeFailedInProcess reports whether an identity/me read was attempted and failed in
// this process.
func IdentityMeFailedInProcess() bool {
	return identityMeFailed.Load()
}

// ErrGroupPrincipal is returned by the GetUserPrincipal* functions when the current request is
// authorized by an assumed group, which has no user identity to deploy as. Identity/me reports
// the group; on the SCIM /Me fallback the server rejects a group caller, and that rejection is
// reported as this error too.
var ErrGroupPrincipal = errors.New("the current identity is an assumed group, but this command needs a user or service principal; authenticate as a user or service principal (for example, select another profile with --profile)")

// identityMe is the principal returned by GET /api/2.0/identity/me. Exactly one
// of the three fields is set. Groups and parent groups are not returned inline.
type identityMe struct {
	User             *iamv2.User             `json:"user,omitempty"`
	Group            *iamv2.Group            `json:"group,omitempty"`
	ServicePrincipal *iamv2.ServicePrincipal `json:"service_principal,omitempty"`
}

// currentPrincipal is the authorizing principal as an iam.User, with group set for an assumed group.
type currentPrincipal struct {
	user  *iam.User
	group bool
}

// GetCurrentUser returns the current user. It reads the authorizing principal of the current
// request from GET /api/2.0/identity/me, which also resolves an assumed group, and falls back
// to SCIM /Me on any identity/me failure, since this read starts nearly every command and
// SCIM /Me is the proven path. An assumed group is returned as the group it
// is from identity/me; on the SCIM fallback the server rejects a group caller, so the read
// fails with ErrGroupPrincipal. A user from identity/me has no Groups, Roles
// or Entitlements; GetUserPrincipalAndGroups reads the groups. A user from the SCIM fallback
// is the SCIM response as SCIM returns it, so its fields depend on the API that answered.
// Transient read failures are retried on both APIs.
func GetCurrentUser(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	p, err := readPrincipal(ctx, w, true, "")
	if err != nil {
		return nil, err
	}
	return p.user, nil
}

// GetCurrentUserOnce is GetCurrentUser with a single attempt per API, for probes that should
// fail fast rather than retry transient read failures.
func GetCurrentUserOnce(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	p, err := readPrincipal(ctx, w, false, "")
	if err != nil {
		return nil, err
	}
	return p.user, nil
}

// GetUserPrincipal is GetCurrentUser for commands that act as the current user, such
// as bundle deployments and paths under /Workspace/Users. It returns ErrGroupPrincipal
// when the caller is an assumed group: identity/me reports the group, and the SCIM
// fallback's rejection of a group caller is reported the same way.
func GetUserPrincipal(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	return userPrincipal(ctx, w, true, "")
}

// GetUserPrincipalOnce is GetUserPrincipal with a single attempt, for probes that should
// fail fast rather than retry transient read failures.
func GetUserPrincipalOnce(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	return userPrincipal(ctx, w, false, "")
}

// GetUserPrincipalUserName is GetUserPrincipal for callers that need only the user name. On
// the SCIM fallback it asks SCIM for userName alone, so the response omits the groups and
// entitlements.
func GetUserPrincipalUserName(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	return userPrincipal(ctx, w, true, "userName")
}

func userPrincipal(ctx context.Context, w *databricks.WorkspaceClient, shouldRetry bool, attributes string) (*iam.User, error) {
	p, err := readPrincipal(ctx, w, shouldRetry, attributes)
	if err != nil {
		return nil, err
	}
	if p.group {
		return nil, ErrGroupPrincipal
	}
	return p.user, nil
}

// readPrincipal reads the authorizing principal from identity/me, retrying transient read
// failures when shouldRetry is set, and falls back to SCIM /Me on any other failure: any
// answer but a 200 naming a principal, a transport error, a timeout or an undecodable body.
// The caller's canceled context is returned as-is, so a Ctrl-C starts no SCIM request. A
// fallen-back read is remembered per workspace, so the rest of the process reads SCIM at once.
func readPrincipal(ctx context.Context, w *databricks.WorkspaceClient, shouldRetry bool, attributes string) (*currentPrincipal, error) {
	if !isSCIMFallbackRemembered(w, apiIdentityMe) {
		p, err := readIdentityMe(ctx, w, shouldRetry)
		if err == nil {
			return p, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}
		rememberSCIMFallback(w, apiIdentityMe)
		identityMeFailed.Store(true)
		log.Debugf(ctx, "identity/me failed (%v); reading the current user from SCIM /Me", err)
		return scimFallbackPrincipal(ctx, w, shouldRetry, attributes, fallbackReason(err))
	}
	log.Debugf(ctx, "identity/me failed earlier in this process; reading the current user from SCIM /Me")
	return scimFallbackPrincipal(ctx, w, shouldRetry, attributes, fallbackReasonMemo)
}

// scimFallbackPrincipal reads the user from the SCIM /Me fallback for readPrincipal.
func scimFallbackPrincipal(ctx context.Context, w *databricks.WorkspaceClient, shouldRetry bool, attributes, reason string) (*currentPrincipal, error) {
	u, err := scimMeFallback(ctx, w, shouldRetry, attributes, reason)
	if err != nil {
		return nil, err
	}
	return &currentPrincipal{user: u}, nil
}

// readIdentityMe reads the principal from identity/me, retrying transient read failures when
// shouldRetry is set. One retry loop: the transient failures it covers are retried here and by
// nothing below it.
func readIdentityMe(ctx context.Context, w *databricks.WorkspaceClient, shouldRetry bool) (*currentPrincipal, error) {
	c, err := newIdentityClient(w)
	if err != nil {
		return nil, err
	}
	return withRetry(ctx, shouldRetry, func(ctx context.Context) (*currentPrincipal, error) {
		return getIdentityMe(ctx, c)
	})
}

// scimMeFallback reads the current user from the SCIM /Me API, the fallback for an identity/me
// read that failed; reason names that failure in the request's user agent. attributes, when
// set, limits the response to those SCIM attributes. The request carries the workspace routing
// header, as on identity/me, and is tagged so it is told apart from the SCIM calls that stay
// on SCIM by design. A caller authorized by an assumed group is rejected by the server, so
// that rejection is reported as ErrGroupPrincipal, as identity/me reports the group.
func scimMeFallback(ctx context.Context, w *databricks.WorkspaceClient, shouldRetry bool, attributes, reason string) (*iam.User, error) {
	c, err := newSDKClient(w, false)
	if err != nil {
		return nil, err
	}
	u, err := scimMeWith(ctx, c, w, shouldRetry, attributes, reason)
	if err != nil {
		if scimGroupCaller(err) {
			return nil, ErrGroupPrincipal
		}
		return nil, err
	}
	return u, nil
}

// fallbackReason classifies an identity/me failure for the fallback request's user agent. The
// values are a small set - the HTTP status code, transport, timeout or decode - so server
// request logs can count failures without cardinality explosions.
func fallbackReason(err error) string {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return strconv.Itoa(apiErr.StatusCode)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, errNoPrincipal) || strings.Contains(err.Error(), "failed to unmarshal response body") {
		return "decode"
	}
	return "transport"
}

// scimGroupCaller reports whether err is SCIM /Me rejecting a caller authorized by an assumed
// group. The server gives no other signal than this sentence on the 400, so the match stays on
// exactly it.
func scimGroupCaller(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	return apiErr.StatusCode == http.StatusBadRequest && strings.Contains(apiErr.Message, scimGroupCallerMessage)
}

// scimGroupsRead reads the groups from SCIM /Me in a single attempt, for the advisory groups
// read of a workspace whose parent-groups endpoint failed; reason names that failure in the
// request's user agent.
func scimGroupsRead(ctx context.Context, w *databricks.WorkspaceClient, reason string) (*iam.User, error) {
	c, err := newSDKClient(w, true)
	if err != nil {
		return nil, err
	}
	return scimMeWith(ctx, c, w, false, "", reason)
}

// scimMeWith reads /Me with c, retrying transient read failures when shouldRetry is set. The
// request's user agent carries reason, which names the identity/me failure this read falls
// back from.
func scimMeWith(ctx context.Context, c *databricksclient.DatabricksClient, w *databricks.WorkspaceClient, shouldRetry bool, attributes, reason string) (*iam.User, error) {
	var query map[string]any
	if attributes != "" {
		query = map[string]any{"attributes": attributes}
	}
	headers := auth.WorkspaceIDHeaders(w.Config)
	ctx = useragent.InContext(ctx, currentUserAPIKey, currentUserAPISCIMFallback) //nolint:fatcontext
	ctx = useragent.InContext(ctx, fallbackReasonKey, reason)                     //nolint:fatcontext
	return withRetry(ctx, shouldRetry, func(ctx context.Context) (*iam.User, error) {
		var u iam.User
		if err := c.Do(ctx, http.MethodGet, scimMePath, headers, query, nil, &u); err != nil {
			return nil, err
		}
		return &u, nil
	})
}

// withRetry runs get once, or retries transient read failures when shouldRetry is set.
// One retry loop per API: the transport is told that With retries, so the two never stack.
func withRetry[T any](ctx context.Context, shouldRetry bool, get func(context.Context) (T, error)) (T, error) {
	if !shouldRetry {
		return get(ctx)
	}
	return retry.With(ctx, isTransientUserRead, get)
}

// Not-enabled answers fall back to SCIM at once instead of spending the retry window on an
// endpoint the workspace does not serve.
func isTransientUserRead(ctx context.Context, err error) bool {
	return !meNotEnabled(err) && retry.IsTransientRead(ctx, err)
}

// meNotEnabled reports whether err means identity/me, or its parent-groups endpoint, is not
// enabled in the workspace. The status is matched rather than the error code: a 404 whose
// body is not JSON comes back from the SDK with the code UNKNOWN, which would not match.
func meNotEnabled(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	return apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusNotImplemented ||
		slices.Contains(meNotEnabledCodes, apiErr.ErrorCode)
}

// meNotEnabledCodes are the error codes identity/me and its parent-groups endpoint return in
// a workspace that does not serve them yet, when the status is not 404 or 501. Those two
// statuses fall back whatever the body, since a gateway may answer them with a body the SDK
// cannot parse.
var meNotEnabledCodes = []string{"ENDPOINT_NOT_FOUND", "FEATURE_DISABLED", "NOT_IMPLEMENTED"}

// identityClient sends GETs to the identity endpoints. Build one per command and reuse it
// across retries and pages.
type identityClient struct {
	client  *databricksclient.DatabricksClient
	headers map[string]string
}

func newIdentityClient(w *databricks.WorkspaceClient) (*identityClient, error) {
	c, err := newSDKClient(w, false)
	if err != nil {
		return nil, err
	}
	return &identityClient{client: c, headers: auth.WorkspaceIDHeaders(w.Config)}, nil
}

// newSingleAttemptIdentityClient is newIdentityClient for the advisory groups reads: one attempt
// per request. The SDK would otherwise retry 429, 503 and some transport errors until the
// groups timeout, holding the command for that long.
func newSingleAttemptIdentityClient(w *databricks.WorkspaceClient) (*identityClient, error) {
	c, err := newSDKClient(w, true)
	if err != nil {
		return nil, err
	}
	return &identityClient{client: c, headers: auth.WorkspaceIDHeaders(w.Config)}, nil
}

// newSDKClient removes the CLI transport's read retrier so the single-attempt reads make one attempt;
// the retried reads run in retry.With.
// For advisory groups reads it also disables the SDK retry layer.
func newSDKClient(w *databricks.WorkspaceClient, singleAttempt bool) (*databricksclient.DatabricksClient, error) {
	clientCfg, err := config.HTTPClientConfigFromConfig(w.Config)
	if err != nil {
		return nil, err
	}
	clientCfg.Transport = httptransport.WithoutReadRetries(clientCfg.Transport)
	if singleAttempt {
		// The SDK retries some connection errors regardless of ErrorRetriable.
		clientCfg.ErrorRetriable = func(context.Context, error) bool { return false }
		clientCfg.TransientErrors = nil
		clientCfg.RetryTimeout = time.Nanosecond
	}
	return databricksclient.NewWithClient(w.Config, httpclient.NewApiClient(clientCfg))
}

// get sends a GET to path and decodes the response into out.
func (c *identityClient) get(ctx context.Context, path string, query map[string]any, out any) error {
	ctx = useragent.InContext(ctx, currentUserAPIKey, currentUserAPIIdentityMe)
	return c.client.Do(ctx, http.MethodGet, path, c.headers, query, nil, out)
}

func getIdentityMe(ctx context.Context, c *identityClient) (*currentPrincipal, error) {
	var me identityMe
	if err := c.get(ctx, identityMePath, nil, &me); err != nil {
		return nil, err
	}
	user, err := meToUser(&me)
	if err != nil {
		return nil, err
	}
	return &currentPrincipal{user: user, group: me.Group != nil}, nil
}

// meToUser maps a principal from identity/me onto an iam.User, setting Id, UserName,
// Name, DisplayName, Active, ExternalId and Emails. identity/me returns the given and
// family names separately, so Name is taken as is (nil when both are empty) and
// DisplayName joins them. A service principal's UserName is its application ID, not its
// name.
func meToUser(me *identityMe) (*iam.User, error) {
	switch {
	case me.User != nil:
		u := me.User
		var name *iam.Name
		if u.FullName.GivenName != "" || u.FullName.FamilyName != "" {
			name = &iam.Name{GivenName: u.FullName.GivenName, FamilyName: u.FullName.FamilyName}
		}
		return &iam.User{
			Id:          u.UserId,
			UserName:    u.Username,
			Name:        name,
			DisplayName: strings.TrimSpace(u.FullName.GivenName + " " + u.FullName.FamilyName),
			Active:      u.AccountUserStatus == iamv2.StateActive,
			ExternalId:  u.ExternalId,
			Emails:      []iam.ComplexValue{{Value: u.Username, Primary: true}},
		}, nil
	case me.ServicePrincipal != nil:
		sp := me.ServicePrincipal
		return &iam.User{
			Id:          sp.ServicePrincipalId,
			UserName:    sp.ApplicationId,
			DisplayName: sp.DisplayName,
			Active:      sp.AccountSpStatus == iamv2.StateActive,
			ExternalId:  sp.ExternalId,
		}, nil
	case me.Group != nil:
		g := me.Group
		return &iam.User{
			Id:          g.GroupId,
			UserName:    g.GroupName,
			DisplayName: g.GroupName,
		}, nil
	default:
		return nil, errNoPrincipal
	}
}

// parentGroup is one entry of ListMeTransitiveParentGroupsResponse. The keys follow the
// IAM v2 proto, not the generic SDK response, which decodes a different key.
type parentGroup struct {
	GroupId   string `json:"group_id"`
	GroupName string `json:"group_name"`
}

// listCurrentUserParentGroups returns the groups the current principal belongs to,
// directly or through parent groups, following every page. The response also names
// workspace-local groups such as admins and users, which the account group list lacks.
func listCurrentUserParentGroups(ctx context.Context, w *databricks.WorkspaceClient) ([]parentGroup, error) {
	c, err := newSingleAttemptIdentityClient(w)
	if err != nil {
		return nil, err
	}
	var groups []parentGroup
	pageToken := ""
	seenTokens := map[string]bool{}
	for {
		query := map[string]any{}
		if pageToken != "" {
			query["page_token"] = pageToken
		}
		var page struct {
			Groups        []parentGroup `json:"me_transitive_parent_groups"`
			NextPageToken string        `json:"next_page_token,omitempty"`
		}
		if err := c.get(ctx, identityMeTransitiveParentGroupsPath, query, &page); err != nil {
			return nil, err
		}
		groups = append(groups, page.Groups...)
		if page.NextPageToken == "" {
			return groups, nil
		}
		// Following a token the server already sent would loop until the context ends.
		if seenTokens[page.NextPageToken] {
			return nil, errors.New("identity/me returned a repeated page token for the parent groups")
		}
		seenTokens[page.NextPageToken] = true
		pageToken = page.NextPageToken
	}
}

// groupValues converts parent groups to the CurrentUserGroups shape.
func groupValues(parents []parentGroup) []iam.ComplexValue {
	var groups []iam.ComplexValue
	for _, g := range parents {
		groups = append(groups, iam.ComplexValue{Value: g.GroupId, Display: g.GroupName})
	}
	slices.SortFunc(groups, func(a, b iam.ComplexValue) int {
		return strings.Compare(a.Display, b.Display)
	})
	return groups
}

// CurrentUserAndGroups is the result of GetUserPrincipalAndGroups. It has no Groups, Roles or
// Entitlements on identity/me; on the SCIM fallback User is the SCIM response as SCIM returns it.
type CurrentUserAndGroups struct {
	User   *iam.User
	Groups []iam.ComplexValue
	// GroupsErr is set when only the groups read failed. User is still set and Groups is nil.
	GroupsErr error
	// UserFromSCIM is set when identity/me is not enabled and User is the SCIM /Me user.
	UserFromSCIM bool
	// GroupsFromSCIM is set when Groups come from the SCIM /Me response, because identity/me
	// or its parent-groups endpoint is not enabled.
	GroupsFromSCIM bool
}

// GetUserPrincipalAndGroups is GetUserPrincipal and the groups read run concurrently, so a
// command pays one round trip for both reads instead of two. The user read retries transient
// failures; the groups read is a single attempt bounded by groupsReadTimeout, since the groups
// are advisory.
//
// Only identity/me's 200 answer decides the result, and it is returned as-is, including
// ErrGroupPrincipal for an assumed group; the groups read is canceled and waited for before
// returning, so no request outlives the call. Any other identity/me failure falls back to one
// SCIM /Me call for the user and the groups, as before identity/me. When only the parent-groups
// endpoint fails, the groups come from SCIM /Me. The server rejects an assumed-group caller on
// SCIM /Me, so a fallback read fails with ErrGroupPrincipal as identity/me does. A groups
// failure is reported in GroupsErr and never as the returned error.
func GetUserPrincipalAndGroups(ctx context.Context, w *databricks.WorkspaceClient) (*CurrentUserAndGroups, error) {
	if isSCIMFallbackRemembered(w, apiIdentityMe) {
		log.Debugf(ctx, "identity/me failed earlier in this process; reading the current user from SCIM /Me")
		return scimUserAndGroups(ctx, w, fallbackReasonMemo)
	}
	// The CLI's identity tag is set once here, before the goroutines start, so this package's own
	// tagging does not append to the shared context from both of them. The SDK's request visitors
	// still append to each request's context, which derives from idCtx, and can race on that
	// slice until the SDK copies before appending. Both goroutines write the same value, so the
	// header stays the same.
	idCtx := useragent.InContext(ctx, currentUserAPIKey, currentUserAPIIdentityMe) //nolint:fatcontext
	g, gctx := errgroup.WithContext(idCtx)

	var principal *currentPrincipal
	g.Go(func() error {
		p, err := readIdentityMe(gctx, w, true)
		if err != nil {
			return err
		}
		if p.group {
			return ErrGroupPrincipal
		}
		principal = p
		return nil
	})

	var parents []parentGroup
	var groupsErr error
	g.Go(func() error {
		// Returns nil on purpose: a groups failure must neither cancel nor replace the identity/me result.
		if isSCIMFallbackRemembered(w, apiParentGroups) {
			groupsErr = errParentGroupsRemembered
			return nil
		}
		gc, cancel := context.WithTimeout(gctx, groupsReadTimeout)
		defer cancel()
		parents, groupsErr = listCurrentUserParentGroups(gc, w)
		return nil
	})

	if err := g.Wait(); err != nil {
		// A 200 naming a group is identity/me's answer, not a failure to fall back from.
		if errors.Is(err, ErrGroupPrincipal) {
			return nil, err
		}
		// The caller's context is done: a Ctrl-C must not start the SCIM read.
		if ctx.Err() != nil {
			return nil, err
		}
		rememberSCIMFallback(w, apiIdentityMe)
		identityMeFailed.Store(true)
		log.Debugf(ctx, "identity/me failed (%v); reading the current user from SCIM /Me", err)
		return scimUserAndGroups(ctx, w, fallbackReason(err))
	}

	res := &CurrentUserAndGroups{User: principal.user}
	switch {
	case groupsErr == nil:
		res.Groups = groupValues(parents)
	case ctx.Err() != nil:
		res.GroupsErr = groupsErr
	default:
		// A remembered failure names the memo in the request's user agent: this read did not
		// itself see the failure that fell back.
		reason := fallbackReason(groupsErr)
		if errors.Is(groupsErr, errParentGroupsRemembered) {
			reason = fallbackReasonMemo
		}
		rememberSCIMFallback(w, apiParentGroups)
		identityMeFailed.Store(true)
		log.Debugf(ctx, "the identity/me parent groups failed (%v); reading the groups from SCIM /Me", groupsErr)
		gc, cancel := context.WithTimeout(ctx, groupsReadTimeout)
		defer cancel()
		u, err := scimGroupsRead(gc, w, reason)
		if err != nil {
			res.GroupsErr = err
		} else {
			res.Groups = u.Groups
			res.GroupsFromSCIM = true
		}
	}
	return res, nil
}

// scimUserAndGroups reads the user and the groups from one SCIM /Me call, the fallback for a
// workspace whose identity/me read failed; reason names that failure in the request's user
// agent.
func scimUserAndGroups(ctx context.Context, w *databricks.WorkspaceClient, reason string) (*CurrentUserAndGroups, error) {
	u, err := scimMeFallback(ctx, w, true, "", reason)
	if err != nil {
		return nil, err
	}
	return &CurrentUserAndGroups{User: u, Groups: u.Groups, UserFromSCIM: true, GroupsFromSCIM: true}, nil
}
