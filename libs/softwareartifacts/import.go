package softwareartifacts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dockercredentials"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	sdkauth "github.com/databricks/databricks-sdk-go/config/experimental/auth"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/partial"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
)

// oauthAuthTypes are the auth types that give a Databricks OAuth token, the only token DAR accepts.
// An allowlist makes a new SDK auth type fail closed.
var oauthAuthTypes = []string{"databricks-cli", "oauth-m2m", "github-oidc", "azure-devops-oidc", "env-oidc", "file-oidc"}

// Result describes an image that Import wrote to Databricks Artifact Registry.
type Result struct {
	Name              string `json:"name"`
	UnityCatalogImage string `json:"unity_catalog_image"`
	RegistryImage     string `json:"registry_image"`
	Digest            string `json:"digest"`
}

// Import copies a source image into Databricks Artifact Registry, authenticated as w. A registry image or index is
// copied as is, and a local image keeps its config.
func Import(ctx context.Context, w *databricks.WorkspaceClient, opts Options) (*Result, error) {
	if err := checkAuthType(w.Config.AuthType); err != nil {
		return nil, err
	}
	n, err := resolveNames(ctx, opts)
	if err != nil {
		return nil, err
	}
	src, err := name.ParseReference(n.source)
	if err != nil {
		return nil, fmt.Errorf("invalid source image %q: %w", n.source, err)
	}
	var store *localStore
	if !opts.Pull {
		store, err = openLocalStore(ctx)
		if err != nil {
			return nil, err
		}
		defer store.close(ctx)
	}
	host, err := registryHost(ctx, w)
	if err != nil {
		return nil, err
	}
	return push(ctx, src, n, destination{
		host:      host,
		tokens:    w.Config.GetTokenSource(),
		identity:  profileOrHost(w.Config),
		limitsURL: darLimitationsURL(w.Config),
	}, store, progressInterval)
}

func checkAuthType(authType string) error {
	if slices.Contains(oauthAuthTypes, authType) {
		return nil
	}
	return fmt.Errorf("auth type %q is not supported: Databricks Artifact Registry requires OAuth. Run databricks auth login, or use OAuth M2M with DATABRICKS_CLIENT_ID and DATABRICKS_CLIENT_SECRET", authType)
}

func registryHost(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	workspaceID, err := auth.ResolveWorkspaceID(ctx, w)
	if err != nil {
		return "", fmt.Errorf("resolve workspace ID: %w", err)
	}
	summary, err := w.Metastores.Summary(ctx)
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr.ErrorCode == "METASTORE_DOES_NOT_EXIST" {
		return "", fmt.Errorf("the workspace has no Unity Catalog metastore, which Databricks Artifact Registry requires: %w", err)
	}
	if err != nil {
		return "", fmt.Errorf("resolve workspace region: %w", err)
	}
	if strings.TrimSpace(summary.Region) == "" {
		return "", errors.New("resolve workspace region: metastore summary did not include a region")
	}
	return dockercredentials.RegistryHost(workspaceID, summary.Region, w.Config.Host)
}

type destination struct {
	host      string
	tokens    sdkauth.TokenSource
	identity  string
	limitsURL string
}

func profileOrHost(cfg *config.Config) string {
	if cfg.Profile != "" {
		return fmt.Sprintf("profile %q", cfg.Profile)
	}
	return "host " + cfg.Host
}

func push(ctx context.Context, src name.Reference, n names, d destination, store *localStore, interval time.Duration) (*Result, error) {
	repository := n.catalog + "." + n.schema + "." + n.artifact
	unityCatalogImage := repository + ":" + n.tag
	dst, err := name.NewTag(d.host + "/" + unityCatalogImage)
	if err != nil {
		return nil, fmt.Errorf("invalid destination image: %w", err)
	}
	// The context ends when push returns, which stops the sibling uploads that a failed push of a nested index leaves
	// running. It also ends on Ctrl-C, SIGTERM or the terminal closing, so that the deferred removal of a local export
	// runs.
	ctx, stop := signal.NotifyContext(ctx, process.InterruptSignals()...)
	defer stop()
	// After the first signal only Ctrl-C gets its default action back, because a closing terminal sends SIGHUP twice.
	// The callback is removed on return, because signal.Reset changes the whole process.
	defer context.AfterFunc(ctx, func() { signal.Reset(os.Interrupt) })()
	progress := startProgress(ctx, interval)
	defer progress.stop()
	keychain := authn.NewMultiKeychain(darKeychain{host: d.host, tokens: d.tokens}, authn.DefaultKeychain)
	options := []remote.Option{
		remote.WithContext(ctx),
		remote.WithAuthFromKeychain(keychain),
		remote.WithUserAgent(useragent.FromContext(ctx)),
	}
	guard := remote.WithTransport(darTransport{host: d.host, inner: remote.DefaultTransport})
	readOptions := options
	// The keychain gives DAR credentials to the source read only for a source on the DAR host. A source on another
	// host, such as the DAR of another workspace, can have oauthtoken credentials of its own in the Docker config.
	if src.Context().RegistryStr() == d.host {
		readOptions = append(readOptions, guard)
	}

	local, err := lookUpLocal(ctx, store, src, progress)
	if local.tempFile != "" {
		defer removeTempFile(ctx, local.tempFile)
	}
	if err != nil {
		return nil, err
	}
	var image remote.Taggable
	if local.image != nil {
		image = local.image
	} else {
		cmdio.LogString(ctx, "Reading "+n.source+" from its registry")
		desc, err := remote.Get(src, readOptions...)
		if err != nil {
			err = fmt.Errorf("read source image %s: %w", src, redactQuery(err))
			switch {
			case local.unreachable != nil:
				return nil, fmt.Errorf("%w. The local Docker image store was not checked, because %w", err, local.unreachable)
			case local.notFound:
				return nil, fmt.Errorf("%w. The local Docker image store at %s does not have it", err, store.endpoint)
			}
			return nil, err
		}
		image = desc
	}
	progress.enter(phasePush)
	if total, err := pushSize(image); err == nil {
		progress.total.Store(total)
	} else {
		// The estimate is only for the progress lines. The push reads the same manifests, and reports their errors.
		log.Debugf(ctx, "estimate the size of %s: %v", n.source, err)
	}
	// remote.WithProgress can panic when a push of a nested index fails, so the transport counts the uploaded bytes.
	upload := remote.WithTransport(darTransport{host: d.host, inner: remote.DefaultTransport, uploaded: &progress.pushed})
	// Push writes an index with its children, and writes each manifest byte for byte, so the digest of a registry source
	// stays the same.
	if err := remote.Push(dst, image, append(options, upload)...); err != nil {
		return nil, pushError(ctx, redactQuery(err), dst, n, d)
	}
	digest, err := partial.Digest(image)
	if err != nil {
		return nil, fmt.Errorf("compute the digest of %s: %w", dst, err)
	}
	return &Result{
		Name:              "software-artifacts/" + repository,
		UnityCatalogImage: unityCatalogImage,
		RegistryImage:     dst.String(),
		Digest:            digest.String(),
	}, nil
}

func pushError(ctx context.Context, err error, dst name.Tag, n names, d destination) error {
	// Only DAR answers for the schema. A 401 or 403 from a storage host,
	// such as an expired signed URL, is not about access.
	if terr, ok := errors.AsType[*transport.Error](err); ok && terr.Request.URL.Host == d.host &&
		(terr.StatusCode == http.StatusUnauthorized || terr.StatusCode == http.StatusForbidden) {
		return fmt.Errorf("push image %s: the identity of %s has no access to schema %s.%s in Databricks Artifact Registry: %w", dst, d.identity, n.catalog, n.schema, err)
	}
	// The error of a push that the user canceled can say only "context canceled", as for an HTTP/2 request, so the
	// cause says why the push stopped. A registry error that came before the cancel keeps its text and the limits link.
	if cause := context.Cause(ctx); cause != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, cause)) {
		return fmt.Errorf("push image %s: %w", dst, cause)
	}
	// DAR sets and may change its own limits, so the error links them.
	// The text does not blame size, because a push can fail for many reasons.
	return fmt.Errorf("push image %s: %w. If the registry rejected the image for its size, see the Databricks Artifact Registry image limits: %s", dst, err, d.limitsURL)
}

// redactQuery replaces, in place, the query values in the URL of a *url.Error in err, because a storage URL for a
// blob can hold a signed query. go-containerregistry returns this error unformatted, so later messages use the new URL.
func redactQuery(err error) error {
	urlErr, ok := errors.AsType[*url.Error](err)
	if !ok {
		return err
	}
	u, parseErr := url.Parse(urlErr.URL)
	if parseErr != nil {
		// The URL of a url.Parse error does not parse.
		urlErr.URL, _, _ = strings.Cut(urlErr.URL, "?")
		return err
	}
	query := u.Query()
	for key := range query {
		query[key] = []string{"REDACTED"}
	}
	u.RawQuery = query.Encode()
	urlErr.URL = u.String()
	return err
}

// darLimitationsURL returns the DAR limitations docs for the workspace's cloud.
func darLimitationsURL(cfg *config.Config) string {
	switch {
	case cfg.IsAzure():
		return "https://learn.microsoft.com/azure/databricks/artifact-registry/?accept=text/markdown#limitations"
	case cfg.IsGcp():
		return "https://docs.databricks.com/gcp/en/artifact-registry/index.md#limitations"
	default:
		return "https://docs.databricks.com/aws/en/artifact-registry/index.md#limitations"
	}
}

type darKeychain struct {
	host   string
	tokens sdkauth.TokenSource
}

func (k darKeychain) Resolve(r authn.Resource) (authn.Authenticator, error) {
	if r.RegistryStr() != k.host {
		return authn.Anonymous, nil
	}
	return darAuthenticator(k), nil
}

// darAuthenticator gets the token for each request, so a token that refreshes during a long push takes effect.
type darAuthenticator struct {
	host   string
	tokens sdkauth.TokenSource
}

// Authorization exists to satisfy authn.Authenticator. go-containerregistry calls AuthorizationContext.
func (darAuthenticator) Authorization() (*authn.AuthConfig, error) {
	return nil, errors.New("credentials for Databricks Artifact Registry need a request context")
}

func (a darAuthenticator) AuthorizationContext(ctx context.Context) (*authn.AuthConfig, error) {
	token, err := a.tokens.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("get an OAuth token for %s: %w", a.host, err)
	}
	return &authn.AuthConfig{Username: dockercredentials.OAuthTokenUsername, Password: token.AccessToken}, nil
}

// darTransport refuses DAR credentials on a request to another host. go-containerregistry sends the credentials
// of a registry to the realm of its Bearer challenge, and that realm can be on any host. When uploaded is set, it
// adds the bytes of each upload body to uploaded, also for a redirect to another host.
type darTransport struct {
	host     string
	inner    http.RoundTripper
	uploaded *atomic.Int64
}

func (t darTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if user, _, ok := req.BasicAuth(); ok && user == dockercredentials.OAuthTokenUsername && req.URL.Host != t.host {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, fmt.Errorf("refusing to send Databricks Artifact Registry credentials to %s", req.URL.Host)
	}
	if t.uploaded != nil && req.Body != nil && req.Body != http.NoBody && (req.Method == http.MethodPatch || req.Method == http.MethodPut) {
		// A RoundTripper must not change the request of its caller.
		req = req.Clone(req.Context())
		req.Body = struct {
			io.Reader
			io.Closer
		}{io.TeeReader(req.Body, byteCounter{n: t.uploaded}), req.Body}
	}
	return t.inner.RoundTrip(req)
}
