package iamutil

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// groupsReadTimeout bounds one groups read. The groups are advisory, so a slow read is
// reported as unknown groups rather than stalling the command. Groups reads are not retried.
var groupsReadTimeout = 10 * time.Second

const (
	identityMePath                       = "/api/2.0/identity/me"
	identityMeTransitiveParentGroupsPath = "/api/2.0/identity/me/transitive-parent-groups"

	scimMePath = "/api/2.0/preview/scim/v2/Me"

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
	fallbackReasonKey       = "current-user-fallback-reason"
	fallbackReasonMemo      = "memo"
	fallbackReasonTransport = "transport"
	fallbackReasonTimeout   = "timeout"
)

// errNoPrincipal is what identity/me answers when its 200 body names no user, group or
// service principal.
var errNoPrincipal = errors.New("identity/me returned no principal")

// identityMeDeadlineDivisor: identity/me gets 1/identityMeDeadlineDivisor of the
// caller's remaining deadline. Callers such as profile validation run under a short
// deadline, and a persistently failing identity/me would otherwise spend all of it
// retrying, so the SCIM fallback - which can still answer - would never run.
const identityMeDeadlineDivisor = 2

// identityMeReadContext bounds the identity/me read to its share of the caller's
// remaining deadline. Without a deadline the read is unbounded, as before.
func identityMeReadContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok {
		return context.WithTimeout(ctx, time.Until(deadline)/identityMeDeadlineDivisor)
	}
	return ctx, func() {}
}

var errIdentityMeDecode = errors.New("cannot decode identity/me response")

// ErrGroupPrincipal is returned when the request is authorized by an assumed group, which has
// no user identity to deploy as. Identity/me reports the group; SCIM /Me rejects the caller,
// and that rejection is reported as this error too.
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

// GetCurrentUser reads identity/me, falling back to SCIM /Me on failure. Identity/me omits
// Groups, Roles and Entitlements. Both routes return ErrGroupPrincipal for assumed groups.
func GetCurrentUser(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	return userPrincipal(ctx, w, true, "")
}

// GetCurrentUserOnce is GetCurrentUser without CLI retries on the SCIM fallback.
func GetCurrentUserOnce(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	return userPrincipal(ctx, w, false, "")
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

// authenticateForRead runs the SDK's credential setup once, on an empty request that no
// credentials provider reads, before the identity reads. Every SDK request re-runs the setup
// while it keeps failing, each with its own retry window, so an unreachable workspace would
// otherwise spend a window on identity/me, on the groups read and again on the fallback. SCIM
// needs the same credentials, so a setup failure is returned as is instead of falling back.
func authenticateForRead(ctx context.Context, w *databricks.WorkspaceClient) error {
	req, err := http.NewRequestWithContext(ctx, "", "", nil)
	if err != nil {
		return err
	}
	return w.Config.Authenticate(req)
}

// readPrincipal remembers failures per workspace; a canceled caller never starts a fallback.
func readPrincipal(ctx context.Context, w *databricks.WorkspaceClient, shouldRetry bool, attributes string) (*currentPrincipal, error) {
	if err := authenticateForRead(ctx, w); err != nil {
		return nil, err
	}
	tagReason := fallbackReasonMemo
	if !isSCIMFallbackRemembered(w, apiIdentityMe) {
		readCtx, cancel := identityMeReadContext(ctx)
		p, err := readIdentityMe(readCtx, w)
		cancel()
		if err == nil {
			return p, nil
		}
		// The caller's context decides: a Ctrl-C or an expired overall deadline must not
		// start the SCIM read. An expired read window alone falls through to it.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tagReason = fallbackReason(err)
		rememberSCIMFallback(w, apiIdentityMe)
		log.Debugf(ctx, "identity/me failed (%v); reading the current user from SCIM /Me", err)
	}
	u, err := scimMeFallback(ctx, w, shouldRetry, attributes, tagReason)
	if err != nil {
		return nil, err
	}
	return &currentPrincipal{user: u}, nil
}

// readIdentityMe makes one CLI-level attempt; the SDK manages its own retries.
func readIdentityMe(ctx context.Context, w *databricks.WorkspaceClient) (*currentPrincipal, error) {
	c, err := newIdentityClient(w, false)
	if err != nil {
		return nil, err
	}
	var body []byte
	if err := c.get(ctx, identityMePath, nil, &body); err != nil {
		return nil, err
	}
	var me identityMe
	if len(body) > 0 {
		if err := json.Unmarshal(body, &me); err != nil {
			return nil, fmt.Errorf("%w: %w", errIdentityMeDecode, err)
		}
	}
	user, err := meToUser(&me)
	if err != nil {
		return nil, err
	}
	return &currentPrincipal{user: user, group: me.Group != nil}, nil
}

func scimMeFallback(ctx context.Context, w *databricks.WorkspaceClient, shouldRetry bool, attributes, tagReason string) (*iam.User, error) {
	// A transport failure or timeout may affect both endpoints, so the SCIM read in the call
	// that saw it gets one attempt. Reads served from the memo keep SCIM's retries: they skip
	// identity/me, so either way they spend at most one window.
	singleAttempt := tagReason == fallbackReasonTransport || tagReason == fallbackReasonTimeout
	c, err := newSDKClient(w, singleAttempt)
	if err != nil {
		return nil, err
	}
	u, err := scimMeWith(ctx, c, w, shouldRetry && !singleAttempt, attributes, tagReason)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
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
	if errors.Is(err, context.DeadlineExceeded) || retry.IsInactivityTimeout(err) {
		return fallbackReasonTimeout
	}
	if errors.Is(err, errNoPrincipal) || errors.Is(err, errIdentityMeDecode) {
		return "decode"
	}
	return fallbackReasonTransport
}

// SCIM identifies a group caller only through this sentence on a 400 response.
func scimGroupCaller(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	return apiErr.StatusCode == http.StatusBadRequest && strings.Contains(apiErr.Message, scimGroupCallerMessage)
}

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
	get := func(ctx context.Context) (*iam.User, error) {
		var u iam.User
		if err := c.Do(ctx, http.MethodGet, scimMePath, headers, query, nil, &u); err != nil {
			return nil, err
		}
		return &u, nil
	}
	if shouldRetry {
		return retry.With(ctx, retry.IsTransientRead, get)
	}
	return get(ctx)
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
	headers := auth.WorkspaceIDHeaders(w.Config)
	if headers == nil {
		headers = make(map[string]string)
	}
	// The SDK does not set Accept when reading raw response bytes.
	headers["Accept"] = "application/json"
	return &identityClient{client: c, headers: headers}, nil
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

// meToUser maps a principal from identity/me onto an iam.User, setting Id, UserName,
// Name, DisplayName, Active, ExternalId and Emails. identity/me returns the given and
// family names separately, so Name is taken as is (nil when both are empty) and
// DisplayName joins them. A service principal's UserName is its application ID, not its
// name. A 200 naming a user without a username, or a service principal without an
// application ID, is reported as no principal: callers pass the name on to filters and
// paths, and an empty name there changes what they match.
func meToUser(me *identityMe) (*iam.User, error) {
	switch {
	case me.User != nil:
		u := me.User
		if strings.TrimSpace(u.Username) == "" {
			return nil, errNoPrincipal
		}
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
		if strings.TrimSpace(sp.ApplicationId) == "" {
			return nil, errNoPrincipal
		}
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

// listCurrentUserParentGroups returns the groups the current principal belongs to,
// directly or through parent groups, following every page. The response also names
// workspace-local groups such as admins and users, which the account group list lacks.
func listCurrentUserParentGroups(ctx context.Context, w *databricks.WorkspaceClient) ([]iamv2.MeTransitiveParentGroup, error) {
	c, err := newIdentityClient(w, true)
	if err != nil {
		return nil, err
	}
	var groups []iamv2.MeTransitiveParentGroup
	pageToken := ""
	seenTokens := map[string]bool{}
	for {
		query := map[string]any{}
		if pageToken != "" {
			query["page_token"] = pageToken
		}
		var page iamv2.ListMeTransitiveParentGroupsResponse
		if err := c.get(ctx, identityMeTransitiveParentGroupsPath, query, &page); err != nil {
			return nil, err
		}
		groups = append(groups, page.MeTransitiveParentGroups...)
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
func groupValues(parents []iamv2.MeTransitiveParentGroup) []iam.ComplexValue {
	var groups []iam.ComplexValue
	for _, g := range parents {
		groups = append(groups, iam.ComplexValue{Value: g.GroupId, Display: g.GroupName})
	}
	slices.SortFunc(groups, func(a, b iam.ComplexValue) int {
		return strings.Compare(a.Display, b.Display)
	})
	return groups
}

// CurrentUserAndGroups is the result of GetUserPrincipalAndGroups. User has no Groups, Roles or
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

// GetUserPrincipalAndGroups reads the principal and advisory groups concurrently. If the user
// read fails, SCIM supplies both; if the groups endpoint is not enabled, SCIM supplies the
// groups. Other groups failures set GroupsErr.
func GetUserPrincipalAndGroups(ctx context.Context, w *databricks.WorkspaceClient) (*CurrentUserAndGroups, error) {
	if err := authenticateForRead(ctx, w); err != nil {
		return nil, err
	}
	if isSCIMFallbackRemembered(w, apiIdentityMe) {
		log.Debugf(ctx, "identity/me failed earlier in this process; reading the current user from SCIM /Me")
		return scimUserAndGroups(ctx, w, fallbackReasonMemo)
	}
	// Set the tag before forking to avoid concurrent appends to the shared context.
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

	var parents []iamv2.MeTransitiveParentGroup
	var groupsErr error
	groupsRemembered := isSCIMFallbackRemembered(w, apiParentGroups)
	if !groupsRemembered {
		g.Go(func() error {
			// A groups failure must not cancel the identity/me read.
			gc, cancel := context.WithTimeout(gctx, groupsReadTimeout)
			defer cancel()
			parents, groupsErr = listCurrentUserParentGroups(gc, w)
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		// A 200 naming a group is identity/me's answer, not a failure to fall back from.
		if errors.Is(err, ErrGroupPrincipal) {
			return nil, err
		}
		// The caller's context is done: a Ctrl-C must not start the SCIM read.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		reason := fallbackReason(err)
		rememberSCIMFallback(w, apiIdentityMe)
		log.Debugf(ctx, "identity/me failed (%v); reading the current user from SCIM /Me", err)
		return scimUserAndGroups(ctx, w, reason)
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	res := &CurrentUserAndGroups{User: principal.user}
	switch {
	case !groupsRemembered && groupsErr == nil:
		res.Groups = groupValues(parents)
	case !groupsRemembered && !parentGroupsNotEnabled(groupsErr):
		identityMeFailed.Store(true)
		res.GroupsErr = groupsErr
	default:
		reason := fallbackReasonMemo
		if !groupsRemembered {
			reason = fallbackReason(groupsErr)
		}
		if groupsRemembered {
			log.Debugf(ctx, "the identity/me parent groups failed earlier in this process; reading the groups from SCIM /Me")
		} else {
			log.Debugf(ctx, "the identity/me parent groups failed (%v); reading the groups from SCIM /Me", groupsErr)
		}
		gc, cancel := context.WithTimeout(ctx, groupsReadTimeout)
		defer cancel()
		u, err := scimGroupsRead(gc, w, reason)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !groupsRemembered {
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

// parentGroupsNotEnabled matches 404/501 by status because gateway bodies can decode as UNKNOWN.
func parentGroupsNotEnabled(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	return apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusNotImplemented ||
		slices.Contains([]string{"ENDPOINT_NOT_FOUND", "FEATURE_DISABLED", "NOT_IMPLEMENTED"}, apiErr.ErrorCode)
}

// scimUserAndGroups reads the user and groups from one SCIM /Me call.
func scimUserAndGroups(ctx context.Context, w *databricks.WorkspaceClient, tagReason string) (*CurrentUserAndGroups, error) {
	u, err := scimMeFallback(ctx, w, true, "", tagReason)
	if err != nil {
		return nil, err
	}
	return &CurrentUserAndGroups{User: u, Groups: u.Groups, UserFromSCIM: true, GroupsFromSCIM: true}, nil
}
