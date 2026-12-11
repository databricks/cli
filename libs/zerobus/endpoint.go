package zerobus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
)

// Flag and profile key names, used in the advice printed with errors.
const (
	FlagEndpoint       = "--endpoint"
	FlagRegion         = "--region"
	ProfileKeyEndpoint = "zerobus_endpoint"
	ProfileKeyRegion   = "zerobus_region"
)

// regionFromMetastore is the region source when the CLI looked the region up.
const regionFromMetastore = "the workspace's metastore"

// EndpointFormatHint explains what a given endpoint must look like and what to
// do when unsure.
func EndpointFormatHint() string {
	return fmt.Sprintf("The format is https://<workspace-id>.zerobus.<region>.<cloud domain>, and workspaces with private networking "+
		"or in a non-public cloud such as GovCloud have their own endpoint. If you are not sure of the endpoint, remove it and pass only the region with %s",
		FlagRegion)
}

// WorkspaceIDFromEndpoint reads the workspace ID from the first label of the
// Zerobus host (https://<workspace-id>.zerobus.<region>...), as the SDK does.
func WorkspaceIDFromEndpoint(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid Zerobus endpoint %q", endpoint)
	}
	id, _, _ := strings.Cut(u.Hostname(), ".")
	if id == "" || strings.Trim(id, "0123456789") != "" {
		return "", fmt.Errorf("the Zerobus endpoint %q does not start with a numeric workspace ID", endpoint)
	}
	return id, nil
}

// cloudDomains maps the workspace's cloud to the public DNS domain of its
// Zerobus endpoints.
var cloudDomains = map[string]string{
	"aws":   "cloud.databricks.com",
	"azure": "azuredatabricks.net",
	"gcp":   "gcp.databricks.com",
}

// publicHostSuffixes are the workspace host domains of the public clouds. Hosts
// outside them (for example GovCloud's cloud.databricks.us) get no derived
// endpoint, so the CLI never points them at a public host.
var publicHostSuffixes = []string{".databricks.com", ".azuredatabricks.net"}

// deriveEndpoint builds the Zerobus endpoint the same way the Zerobus service
// does: https://<workspace-id>.zerobus.<region>.[staging.]<cloud domain>. The
// caller checks the host with checkPublicHost first.
func deriveEndpoint(host, workspaceID, cloud, region string) (string, error) {
	u, err := url.Parse(host)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("the workspace host %q is not a valid URL", host)
	}
	h := strings.ToLower(u.Hostname())
	env := ""
	if strings.Contains(h, ".staging.") {
		// A workspace on a staging host writes to the staging Zerobus domain.
		env = "staging."
	}
	domain, ok := cloudDomains[strings.ToLower(cloud)]
	if !ok {
		return "", fmt.Errorf("the workspace reports an unknown cloud %q", cloud)
	}
	if region == "" {
		return "", errors.New("the metastore reports no region")
	}
	if _, err := strconv.ParseUint(workspaceID, 10, 64); err != nil {
		return "", fmt.Errorf("the workspace ID %q is not numeric", workspaceID)
	}
	return fmt.Sprintf("https://%s.zerobus.%s.%s%s", workspaceID, region, env, domain), nil
}

var regionPattern = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
})

// ValidRegion reports whether region looks like a cloud region name, such as
// us-west-2 (AWS), westeurope (Azure) or us-east1 (GCP). It only catches typos
// such as spaces or capitals; whether the region exists shows when connecting.
func ValidRegion(region string) bool {
	return regionPattern().MatchString(region)
}

// BuiltEndpoint is an endpoint the CLI built from parts, with where the region
// came from, so that errors can name the part to check.
type BuiltEndpoint struct {
	Endpoint    string
	WorkspaceID string
	Cloud       string
	Region      string
	// RegionSource is the flag or profile key that gave the region, or regionFromMetastore.
	RegionSource string
}

// regionFromUser reports whether the user gave the region.
func (b BuiltEndpoint) regionFromUser() bool {
	return b.RegionSource != regionFromMetastore
}

// ResolveEndpoint builds the Zerobus endpoint of the workspace w is logged in
// to. The caller validates a user region with ValidRegion first; this function
// checks only the metastore's region. The workspace ID comes from the profile,
// else from the API, and is written to w.Config.WorkspaceID. The cloud comes
// from the workspace's public /.well-known/databricks-config, with hc for the
// public lookup, else from the metastore. The region is region if given, else
// the metastore's. Only the API lookups need the caller to have workspace
// access. Errors are exit errors: exit 10 when the endpoint can't be built or a
// lookup fails, exit 12 when the lookups reject the service principal's
// credentials, and exit 17 when a lookup stays unavailable.
func ResolveEndpoint(ctx context.Context, w *databricks.WorkspaceClient, hc *http.Client, region, regionSource string) (BuiltEndpoint, error) {
	if err := checkPublicHost(w.Config.Host); err != nil {
		return BuiltEndpoint{}, WithExit(ExitConfig, fmt.Errorf("%w. The Zerobus endpoint of such workspaces can't be built from the region, so %s and %s don't help: pass the full endpoint with %s, or set %s in the profile",
			err, FlagRegion, ProfileKeyRegion, FlagEndpoint, ProfileKeyEndpoint))
	}
	return resolveBuiltEndpoint(ctx, w, hc, region, regionSource)
}

// resolveBuiltEndpoint does the lookups of ResolveEndpoint for a host that
// passed checkPublicHost. It is separate so tests can run the lookups against
// a local test server, which checkPublicHost refuses.
func resolveBuiltEndpoint(ctx context.Context, w *databricks.WorkspaceClient, hc *http.Client, region, regionSource string) (BuiltEndpoint, error) {
	b := BuiltEndpoint{Region: region, RegionSource: regionSource}
	host := w.Config.Host
	b.WorkspaceID = w.Config.WorkspaceID
	if b.WorkspaceID == "" {
		n, err := w.CurrentWorkspaceID(ctx)
		if err != nil {
			// A canceled run is not a configuration problem: return its error as is.
			if ctx.Err() != nil {
				return b, err
			}
			if credentialsRejected(err) {
				return b, rejectedCredentials(w.Config, err)
			}
			if lookupUnavailable(ctx, err) {
				return b, unavailableLookupError("workspace ID", err)
			}
			return b, WithExit(ExitConfig, fmt.Errorf("can't find the workspace ID, which the Zerobus endpoint starts with (%w). Set workspace_id = <id> in the profile (the number after ?o= in the workspace URL), or pass the full endpoint with %s, or set %s in the profile",
				err, FlagEndpoint, ProfileKeyEndpoint))
		}
		b.WorkspaceID = strconv.FormatInt(n, 10)
		// The well-known lookup below routes to the workspace with this ID, and
		// the routing header helper reads the ID from the config.
		w.Config.WorkspaceID = b.WorkspaceID
	}
	b.Cloud = publicCloud(ctx, w.Config, hc)

	if b.Region == "" || b.Cloud == "" {
		summary, err := w.Metastores.Summary(ctx)
		if err != nil {
			// A canceled run is not a configuration problem: return its error as is.
			if ctx.Err() != nil {
				return b, err
			}
			if credentialsRejected(err) {
				return b, rejectedCredentials(w.Config, err)
			}
			if lookupUnavailable(ctx, err) {
				return b, unavailableLookupError("metastore", err)
			}
			return b, WithExit(ExitConfig, regionLookupError(err, b.Region != ""))
		}
		if b.Region == "" {
			b.Region, b.RegionSource = summary.Region, regionFromMetastore
		}
		if b.Cloud == "" {
			b.Cloud = summary.Cloud
		}
	}
	// The user's region was validated before this call; the metastore's region
	// goes through the same check, so a bad value doesn't reach the endpoint.
	if !b.regionFromUser() && !ValidRegion(b.Region) {
		return b, WithExit(ExitConfig, fmt.Errorf("the metastore reports the region %q, which is not a cloud region name such as us-west-2 (AWS), westeurope (Azure) or us-east1 (GCP). Pass the region with %s or set %s in the profile, or pass the full endpoint with %s or set %s in the profile",
			b.Region, FlagRegion, ProfileKeyRegion, FlagEndpoint, ProfileKeyEndpoint))
	}
	endpoint, err := deriveEndpoint(host, b.WorkspaceID, b.Cloud, b.Region)
	if err != nil {
		return b, WithExit(ExitConfig, fmt.Errorf("can't build the Zerobus endpoint (%w). Pass the full endpoint with %s, or set %s in the profile", err, FlagEndpoint, ProfileKeyEndpoint))
	}
	b.Endpoint = endpoint
	return b, nil
}

// unavailableLookupError is the exit 17 error for a workspace lookup that stayed
// unavailable. The workspace may recover, so the next step is to run again.
func unavailableLookupError(what string, err error) error {
	return WithExit(ExitUnavailable, fmt.Errorf("the workspace stayed unavailable while the CLI looked up its %s for the Zerobus endpoint (%w). Run the command again; if it keeps failing, check the workspace host in the profile", what, err))
}

// lookupUnavailable reports whether a workspace lookup failed because the
// workspace was throttled, failing or unreachable, which a retry may fix. The
// SDK maps those statuses to apierr sentinels, for API calls and the token
// endpoint alike. A 502 has no sentinel, so an API error's status is checked too.
// ctx is the caller's context, to tell the SDK giving up from the user canceling.
func lookupUnavailable(ctx context.Context, err error) bool {
	if errors.Is(err, apierr.ErrTooManyRequests) || errors.Is(err, apierr.ErrInternalError) ||
		errors.Is(err, apierr.ErrTemporarilyUnavailable) || errors.Is(err, apierr.ErrDeadlineExceeded) {
		return true
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && unavailableStatus(apiErr.StatusCode) {
		return true
	}
	// The SDK's HTTP client gives up with a timeout error, which IsUnavailable
	// doesn't see.
	if urlErr, ok := errors.AsType[*url.Error](err); ok && urlErr.Timeout() {
		return true
	}
	// The SDK retries a failing token endpoint (for example a 502) under its own
	// time limit, then gives up with that context's error: deadline exceeded,
	// or canceled on the async refresh path. Our context is still alive then,
	// so it is not the user canceling or our own deadline.
	if (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) && ctx.Err() == nil {
		return true
	}
	return IsUnavailable(err)
}

// unavailableStatus reports whether an HTTP status means the service is
// throttled or failing.
func unavailableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= http.StatusInternalServerError
}

// regionLookupError lists every way to give the part the CLI couldn't look up.
// With haveRegion, the region was given and only the cloud was missing.
func regionLookupError(err error, haveRegion bool) error {
	why := ""
	if errors.Is(err, apierr.ErrPermissionDenied) {
		why = " The service principal has no workspace access, which this lookup needs."
	}
	if haveRegion {
		return fmt.Errorf("can't find the workspace's cloud for the Zerobus endpoint (%w).%s Pass the full endpoint with %s https://<workspace-id>.zerobus.<region>.<cloud domain>, or set %s in the profile",
			err, why, FlagEndpoint, ProfileKeyEndpoint)
	}
	return fmt.Errorf("can't look up the workspace region for the Zerobus endpoint (%w).%s Do one of these:\n"+
		"  - pass the region with %s <region>, for example %s us-west-2, or set %s = <region> in the profile;\n"+
		"  - pass the full endpoint with %s https://<workspace-id>.zerobus.<region>.<cloud domain>, or set %s in the profile;\n"+
		"  - ask an admin to give the service principal the workspace access entitlement, so the CLI can look the region up",
		err, why, FlagRegion, FlagRegion, ProfileKeyRegion, FlagEndpoint, ProfileKeyEndpoint)
}

// checkPublicHost refuses hosts whose Zerobus endpoint doesn't follow the
// public pattern.
func checkPublicHost(host string) error {
	u, err := url.Parse(host)
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("the workspace host %q is not a valid URL", host)
	}
	h := strings.ToLower(u.Hostname())
	public := false
	for _, s := range publicHostSuffixes {
		public = public || strings.HasSuffix(h, s)
	}
	if !public {
		return fmt.Errorf("the workspace host %s is not in a public Databricks cloud (it may be in a non-public cloud such as GovCloud, or use a custom domain)", h)
	}
	if strings.Contains(h, ".dev.") {
		return fmt.Errorf("the workspace host %s is a development workspace", h)
	}
	return nil
}

// publicCloud reads the cloud from the host's public
// /.well-known/databricks-config, which needs no login. It returns "" when the
// host doesn't answer, so the caller can look the cloud up in the metastore.
// It reads cloud_provider, not the "cloud" field the SDK's host metadata
// client reads: the server sends the cloud only as cloud_provider, so
// cfg.Cloud stays empty and the SDK cannot fill it in.
func publicCloud(ctx context.Context, cfg *config.Config, hc *http.Client) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.Host, "/")+"/.well-known/databricks-config", nil)
	if err != nil {
		log.Debugf(ctx, "well-known config: building the request: %v", err)
		return ""
	}
	// On a unified host the document is account-scoped unless the request is
	// routed to the workspace.
	for name, value := range auth.WorkspaceIDHeaders(cfg) {
		req.Header.Set(name, value)
	}
	resp, err := hc.Do(req)
	if err != nil {
		log.Debugf(ctx, "well-known config: the request failed: %v", err)
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Debugf(ctx, "well-known config: HTTP %d, so the cloud comes from the metastore", resp.StatusCode)
		return ""
	}
	var meta struct {
		CloudProvider string `json:"cloud_provider"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&meta); err != nil {
		log.Debugf(ctx, "well-known config: decoding the response: %v", err)
		return ""
	}
	if meta.CloudProvider == "" {
		log.Debugf(ctx, "well-known config: no cloud_provider, so the cloud comes from the metastore")
		return ""
	}
	return strings.ToLower(meta.CloudProvider)
}

// credentialsRejected reports whether err is the workspace rejecting the service
// principal's client ID or secret. The SDK mints the workspace token with the
// client-credentials grant and maps the token endpoint's 401 to
// apierr.ErrUnauthenticated. The OAuth error code is not reachable through that
// sentinel, so a 400 invalid_grant, which maps to apierr.ErrBadRequest, exits 10.
func credentialsRejected(err error) bool {
	return errors.Is(err, apierr.ErrUnauthenticated)
}

// rejectedCredentials returns the error for a service principal whose
// credentials the workspace rejected during a lookup: the same class and text
// as a rejected Zerobus token mint, followed by the lookup error, since the
// sentinel carries no OAuth description.
func rejectedCredentials(cfg *config.Config, err error) error {
	return WithExit(ExitCredentialsRejected, fmt.Errorf("%s (%w)", rejectedCredentialsMessage("profile "+cfg.Profile, ""), err))
}

// BuiltEndpointHint is added to a failed write when the CLI built the endpoint.
// It names the parts the endpoint was built from and what to do if one is wrong.
func BuiltEndpointHint(b BuiltEndpoint) string {
	check := ""
	if b.regionFromUser() {
		check = fmt.Sprintf(" Check that %s is the workspace's region.", b.Region)
	}
	return fmt.Sprintf("The CLI built the Zerobus endpoint %s from workspace ID %s, cloud %s and region %s (from %s).%s "+
		"If the workspace uses private networking or a non-public cloud such as GovCloud, the endpoint is different: "+
		"pass the full endpoint with %s, or set %s in the profile",
		b.Endpoint, b.WorkspaceID, b.Cloud, b.Region, b.RegionSource, check, FlagEndpoint, ProfileKeyEndpoint)
}
