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
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"golang.org/x/oauth2"
)

// Flag and profile key names, used in the advice printed with errors.
const (
	FlagEndpoint       = "--endpoint"
	FlagRegion         = "--region"
	ProfileKeyEndpoint = "zerobus_endpoint"
	ProfileKeyRegion   = "zerobus_region"
)

// RegionFromMetastore is the region source when the CLI looked the region up.
const RegionFromMetastore = "the workspace's metastore"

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

// cloudDomains maps the metastore's cloud to the public DNS domain of its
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
// does: https://<workspace-id>.zerobus.<region>.[staging.]<cloud domain>. It
// covers workspaces in the public clouds only.
func deriveEndpoint(host, workspaceID, cloud, region string) (string, error) {
	u, err := url.Parse(host)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("the workspace host %q is not a valid URL", host)
	}
	h := strings.ToLower(u.Hostname())
	if err := checkPublicHost(host); err != nil {
		return "", err
	}
	env := ""
	if strings.Contains(h, ".staging.") {
		// A workspace on a staging host writes to the staging Zerobus domain.
		env = "staging."
	}
	domain, ok := cloudDomains[strings.ToLower(cloud)]
	if !ok {
		return "", fmt.Errorf("the metastore reports an unknown cloud %q", cloud)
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
	Endpoint     string
	WorkspaceID  string
	Cloud        string
	Region       string
	RegionSource string // the flag or profile key, or RegionFromMetastore
}

// regionFromUser reports whether the user gave the region.
func (b BuiltEndpoint) regionFromUser() bool {
	return b.RegionSource != RegionFromMetastore
}

// ResolveEndpoint builds the Zerobus endpoint of the workspace w is logged in
// to, with hc for the public lookups. The workspace ID comes from the profile,
// else from the API. The cloud comes from the workspace's public
// /.well-known/databricks-config, else from the metastore. The region is
// region if given, else the metastore's. Only the API lookups need the caller
// to have workspace access.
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
			if credentialsRejected(err) {
				return b, rejectedCredentials(w.Config)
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
			if credentialsRejected(err) {
				return b, rejectedCredentials(w.Config)
			}
			return b, WithExit(ExitConfig, regionLookupError(err, b.Region != ""))
		}
		if b.Region == "" {
			b.Region, b.RegionSource = summary.Region, RegionFromMetastore
		}
		if b.Cloud == "" {
			b.Cloud = summary.Cloud
		}
	}
	// The user's region was validated before this call; the metastore's region
	// goes through the same check, so a bad value doesn't reach the endpoint.
	if b.RegionSource == RegionFromMetastore && !ValidRegion(b.Region) {
		return b, WithExit(ExitConfig, fmt.Errorf("the metastore reports the region %q, which is not a cloud region name such as us-west-2 (AWS), westeurope (Azure) or us-east1 (GCP). Pass the region with %s, or the full endpoint with %s",
			b.Region, FlagRegion, FlagEndpoint))
	}
	endpoint, err := deriveEndpoint(host, b.WorkspaceID, b.Cloud, b.Region)
	if err != nil {
		return b, WithExit(ExitConfig, fmt.Errorf("can't build the Zerobus endpoint (%w). Pass the full endpoint with %s, or set %s in the profile", err, FlagEndpoint, ProfileKeyEndpoint))
	}
	b.Endpoint = endpoint
	return b, nil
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
		return fmt.Errorf("the workspace host %s is not in a public Databricks cloud (for example GovCloud)", h)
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
		return ""
	}
	// On a unified host the document is account-scoped unless the request is
	// routed to the workspace.
	for name, value := range auth.WorkspaceIDHeaders(cfg) {
		req.Header.Set(name, value)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var meta struct {
		CloudProvider string `json:"cloud_provider"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&meta) != nil {
		return ""
	}
	return strings.ToLower(meta.CloudProvider)
}

// credentialsRejected reports whether err is the workspace's token endpoint
// rejecting the service principal's client ID or secret. The SDK mints the
// workspace token with the same client-credentials grant as the Zerobus mint,
// so the OAuth error codes match.
func credentialsRejected(err error) bool {
	retrieveErr, ok := errors.AsType[*oauth2.RetrieveError](err)
	if !ok {
		return false
	}
	return retrieveErr.Response.StatusCode == http.StatusUnauthorized ||
		retrieveErr.ErrorCode == oauthInvalidClient ||
		retrieveErr.ErrorCode == oauthInvalidGrant
}

// rejectedCredentials returns the error for a service principal whose
// credentials the workspace rejected during a lookup: the same class as a
// rejected Zerobus token mint.
func rejectedCredentials(cfg *config.Config) error {
	source := "profile " + cfg.Profile
	return WithExit(ExitCredentialsRejected, fmt.Errorf(
		"the service principal credentials from %s were rejected: the client ID or secret is wrong, or the secret expired; fix client_id and client_secret in %s", source, source))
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
