package iamutil

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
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
// process already saw that endpoint was not enabled, so the groups come from SCIM /Me.
var errParentGroupsRemembered = errors.New("identity/me parent groups are remembered as failed")

// IdentityMeFailedInProcess distinguishes a failure-caused fallback from a cached SCIM user.
// It reports whether the user read failed or the parent-groups endpoint was not enabled in this process.
func IdentityMeFailedInProcess() bool {
	failed := false
	scimFallbackMemo.Range(func(_, _ any) bool {
		failed = true
		return false
	})
	return failed
}

// ErrGroupPrincipal is returned when the current request is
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

// GetCurrentUser reads identity/me, falling back to SCIM /Me on failure. Identity/me returns
// assumed groups as groups and omits Groups, Roles and Entitlements. SCIM rejects assumed
// groups and returns ErrGroupPrincipal. The SCIM fallback retries transient read failures.
func GetCurrentUser(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	p, err := readPrincipal(ctx, w, true, "")
	if err != nil {
		return nil, err
	}
	return p.user, nil
}

// GetCurrentUserOnce is GetCurrentUser without CLI retries on the SCIM fallback.
func GetCurrentUserOnce(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	p, err := readPrincipal(ctx, w, false, "")
	if err != nil {
		return nil, err
	}
	return p.user, nil
}

// GetUserPrincipal is GetCurrentUser for commands that act as a user or service principal,
// such as bundle deployments and paths under /Workspace/Users. It rejects assumed groups.
func GetUserPrincipal(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	return userPrincipal(ctx, w, true, "")
}

// GetUserPrincipalOnce is GetUserPrincipal without CLI retries on the SCIM fallback.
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

// readPrincipal remembers failures per workspace; a canceled caller never starts a fallback.
func readPrincipal(ctx context.Context, w *databricks.WorkspaceClient, shouldRetry bool, attributes string) (*currentPrincipal, error) {
	reason := fallbackReasonMemo
	if !isSCIMFallbackRemembered(w, apiIdentityMe) {
		p, err := readIdentityMe(ctx, w)
		if err == nil {
			return p, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rememberSCIMFallback(w, apiIdentityMe)
		log.Debugf(ctx, "identity/me failed (%v); reading the current user from SCIM /Me", err)
		reason = fallbackReason(err)
	}
	u, err := scimMeFallback(ctx, w, shouldRetry, attributes, reason)
	if err != nil {
		return nil, err
	}
	return &currentPrincipal{user: u}, nil
}

func readIdentityMe(ctx context.Context, w *databricks.WorkspaceClient) (*currentPrincipal, error) {
	c, err := newIdentityClient(w, false)
	if err != nil {
		return nil, err
	}
	return getIdentityMe(ctx, c)
}

// scimMeFallback reads the requested SCIM attributes and maps a group caller's rejection.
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

func fallbackReason(err error) string {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return strconv.Itoa(apiErr.StatusCode)
	}
	if errors.Is(err, errParentGroupsRemembered) {
		return fallbackReasonMemo
	}
	if errors.Is(err, context.DeadlineExceeded) || retry.IsInactivityTimeout(err) {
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

// scimGroupsRead makes a single attempt because groups are advisory.
func scimGroupsRead(ctx context.Context, w *databricks.WorkspaceClient, reason string) (*iam.User, error) {
	c, err := newSDKClient(w, true)
	if err != nil {
		return nil, err
	}
	return scimMeWith(ctx, c, w, false, "", reason)
}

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

func withRetry[T any](ctx context.Context, shouldRetry bool, get func(context.Context) (T, error)) (T, error) {
	if !shouldRetry {
		return get(ctx)
	}
	return retry.With(ctx, retry.IsTransientRead, get)
}

// identityClient sends GETs to the identity endpoints and is reused across pages.
type identityClient struct {
	client  *databricksclient.DatabricksClient
	headers map[string]string
}

func newIdentityClient(w *databricks.WorkspaceClient, singleAttempt bool) (*identityClient, error) {
	c, err := newSDKClient(w, singleAttempt)
	if err != nil {
		return nil, err
	}
	return &identityClient{client: c, headers: auth.WorkspaceIDHeaders(w.Config)}, nil
}

// newSDKClient removes the transport's read retrier; SCIM user retries are managed above it.
// Advisory groups reads also disable SDK retries to keep them within their timeout.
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
	c, err := newIdentityClient(w, true)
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
	// UserFromSCIM and GroupsFromSCIM report which values came from SCIM /Me.
	UserFromSCIM   bool
	GroupsFromSCIM bool
}

// GetUserPrincipalAndGroups reads the principal and advisory groups concurrently. The groups
// read is bounded by groupsReadTimeout. If the user read fails, SCIM supplies both; if the
// groups endpoint is not enabled, SCIM supplies the groups. Other groups failures set GroupsErr.
// Assumed groups are rejected, including when SCIM rejects the caller on fallback.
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
		p, err := readIdentityMe(gctx, w)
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
			return nil, ctx.Err()
		}
		rememberSCIMFallback(w, apiIdentityMe)
		log.Debugf(ctx, "identity/me failed (%v); reading the current user from SCIM /Me", err)
		return scimUserAndGroups(ctx, w, fallbackReason(err))
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	res := &CurrentUserAndGroups{User: principal.user}
	switch {
	case groupsErr == nil:
		res.Groups = groupValues(parents)
	case !parentGroupsNotEnabled(groupsErr):
		res.GroupsErr = groupsErr
	default:
		reason := fallbackReason(groupsErr)
		log.Debugf(ctx, "the identity/me parent groups failed (%v); reading the groups from SCIM /Me", groupsErr)
		gc, cancel := context.WithTimeout(ctx, groupsReadTimeout)
		defer cancel()
		u, err := scimGroupsRead(gc, w, reason)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if reason != fallbackReasonMemo {
			rememberSCIMFallback(w, apiParentGroups)
		}
		if err != nil {
			res.GroupsErr = err
		} else {
			res.Groups = u.Groups
			res.GroupsFromSCIM = true
		}
	}
	return res, nil
}

func parentGroupsNotEnabled(err error) bool {
	if errors.Is(err, errParentGroupsRemembered) {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	return apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusNotImplemented ||
		slices.Contains([]string{"ENDPOINT_NOT_FOUND", "FEATURE_DISABLED", "NOT_IMPLEMENTED"}, apiErr.ErrorCode)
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
