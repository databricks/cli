// Package hostmetadata provides a cached implementation of the SDK's
// HostMetadataResolver, backed by the CLI's shared file cache.
//
// Importing this package (typically via a blank import from main) installs
// [config.DefaultHostMetadataResolverFactory] so every *config.Config the
// CLI constructs automatically gets the cached resolver on first EnsureResolved.
package hostmetadata

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
)

const (
	positiveCacheComponent = "host-metadata"
	negativeCacheComponent = "host-metadata-negative"
	positiveCacheTTL       = 1 * time.Hour
	negativeCacheTTL       = 60 * time.Second
)

// errNegativeHit is returned from the positive-cache compute callback when the
// negative cache already has a sentinel for the host. It signals the outer
// resolver to return (nil, nil) without running fetch or writing to positive.
var errNegativeHit = errors.New("negative cache hit")

type hostFingerprint struct {
	Host string `json:"host"`
}

// negativeSentinel marks a host whose last fetch failed. Only presence matters;
// the original error text is deliberately not persisted to disk.
type negativeSentinel struct {
	Error bool `json:"error"`
}

func init() {
	config.DefaultHostMetadataResolverFactory = func(cfg *config.Config) config.HostMetadataResolver {
		return NewResolver(cfg.DefaultHostMetadataResolver())
	}
}

// NewResolver returns a HostMetadataResolver backed by a positive and negative
// file cache. On positive hit it returns the cached metadata; on miss it
// probes the negative cache, then falls through to fetch and records failures
// so subsequent calls within negativeCacheTTL skip the network. The fetch
// function is invoked on miss, typically cfg.DefaultHostMetadataResolver().
func NewResolver(fetch config.HostMetadataResolver) config.HostMetadataResolver {
	// The SDK factory signature (func(cfg *config.Config) HostMetadataResolver)
	// gives us no caller ctx at construction, so Background is the only option
	// here. cache.NewCache uses ctx only for a one-time env lookup and
	// cleanup-walk logging; per-call ctx still flows through the returned
	// resolver below.
	ctx := context.Background() //nolint:gocritic // forced by SDK factory signature; see comment above.
	positive := cache.NewCache(ctx, positiveCacheComponent, positiveCacheTTL, nil)
	negative := cache.NewCache(ctx, negativeCacheComponent, negativeCacheTTL, nil)

	return func(ctx context.Context, host string) (*config.HostMetadata, error) {
		fp := hostFingerprint{Host: host}

		// Positive cache wraps the whole miss path so that the happy path (hit)
		// is a single disk read — no synthetic probe, no negative-cache traffic.
		meta, err := cache.GetOrCompute[*config.HostMetadata](ctx, positive, fp, func(ctx context.Context) (*config.HostMetadata, error) {
			if sentinel, ok := cache.Get[*negativeSentinel](ctx, negative, fp); ok && sentinel != nil && sentinel.Error {
				log.Debugf(ctx, "[hostmetadata] negative cache hit for %s", host)
				return nil, errNegativeHit
			}
			return fetchWithRetry(ctx, fetch, host)
		})
		if err == nil {
			return meta, nil
		}
		if errors.Is(err, errNegativeHit) {
			return nil, nil
		}
		// Transient errors (cancellation, deadline) say nothing about the
		// host's long-term availability — don't write a negative sentinel.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, nil
		}
		// The Warn text is stable (host only) for user visibility. The raw
		// error is env-dependent (DNS vs TLS vs HTTP) and would make
		// acceptance goldens brittle, so it stays at Debug.
		// A host that doesn't answer in time or answers with a transient
		// status (408, 429, 5xx other than 501) is still cached, so the next commands don't wait
		// on it again, but such a failure says nothing about the host's config
		// and the SDK falls back to the user config, so it is logged at Debug
		// too.
		if isSDKInactivityTimeout(err) || isTransientHTTPError(err) {
			log.Debugf(ctx, "[hostmetadata] failed to fetch host metadata for %s, will skip for %s", host, negativeCacheTTL)
		} else {
			log.Warnf(ctx, "[hostmetadata] failed to fetch host metadata for %s, will skip for %s", host, negativeCacheTTL)
		}
		log.Debugf(ctx, "[hostmetadata] fetch error for %s: %v", host, err)
		cache.Put(ctx, negative, fp, &negativeSentinel{Error: true})
		return nil, nil
	}
}

// retryFetchWithin bounds how long a failed fetch may have taken and still be
// retried. The SDK client sleeps at least a second before each of its own
// retries, so a slower failure may have been retried already, up to its
// RetryTimeout (15 minutes for bundles), or may be a slow proxy 504 or a
// timeout. Retrying it here could make the user wait as long again.
var retryFetchWithin = time.Second

// retryFetchTimeout bounds the retry. It is a full SDK call with its own
// RetryTimeout, so a fast 500 followed by 429s that the SDK retries could
// otherwise keep the command waiting for that whole budget.
var retryFetchTimeout = 5 * time.Second

// fetchWithRetry calls fetch and, if it fails fast with a transient error,
// calls it once more. Without host metadata the CLI loses the workspace_id and
// the other settings it gets from the host, so a single bad response should
// not cost the metadata for negativeCacheTTL.
//
// It doesn't use libs/retry: the fetch runs at the start of every command, so
// that package's 15s pause and its retry warning would cost more than losing
// the metadata, and its checks expect API errors, not the errors of the
// fetch's own client.
func fetchWithRetry(ctx context.Context, fetch config.HostMetadataResolver, host string) (*config.HostMetadata, error) {
	start := time.Now()
	meta, err := fetch(ctx, host)
	if err == nil || time.Since(start) >= retryFetchWithin || !shouldRetryFetch(err) {
		return meta, err
	}
	log.Debugf(ctx, "[hostmetadata] retrying fetch for %s after: %v", host, err)
	retryCtx, cancel := context.WithTimeout(ctx, retryFetchTimeout)
	defer cancel()
	meta, retryErr := fetch(retryCtx, host)
	if retryErr != nil && retryCtx.Err() != nil && ctx.Err() == nil {
		// Return the first failure so that it is logged and cached as one;
		// the retry's own deadline says nothing about the caller's context.
		log.Debugf(ctx, "[hostmetadata] retry for %s did not finish within %s: %v", host, retryFetchTimeout, retryErr)
		return nil, err
	}
	return meta, retryErr
}

func shouldRetryFetch(err error) bool {
	if isClosedConnection(err) {
		return true
	}
	// A 429 asks the client to back off, so an immediate retry would not help.
	if errors.Is(err, apierr.ErrTooManyRequests) {
		return false
	}
	return isTransientHTTPError(err)
}

// isClosedConnection reports whether the connection closed or was reset, or
// its HTTP/2 stream was reset, before the whole response arrived. The SDK
// client retries a reset only before the response starts, and returns a failed
// body read as is.
func isClosedConnection(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || httptransport.IsStreamError(err) {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "read"
}

// sdkInactivityTimeoutPrefix starts the error the SDK puts in a url.Error when
// a request sees no activity for HTTPTimeout (httpclient/api_client.go).
const sdkInactivityTimeoutPrefix = "request timed out after "

// isSDKInactivityTimeout reports whether err is the SDK's HTTP inactivity
// timeout. The SDK replaces the url.Error cause with a new unwrapped error, so
// there is no sentinel or type to match and the message text is the only
// signal; TestNewResolver_Timeout_LogsAtDebugAndCachesNegative runs the real
// SDK client and catches a change in that wording.
func isSDKInactivityTimeout(err error) bool {
	uerr, ok := errors.AsType[*url.Error](err)
	if !ok || uerr.Err == nil {
		return false
	}
	return strings.HasPrefix(uerr.Err.Error(), sdkInactivityTimeoutPrefix)
}

// transientAPIErrors are the sentinels the SDK's refresh client unwraps a
// transient HTTP status to (see tokenError in the SDK's config package).
var transientAPIErrors = []error{
	apierr.ErrTooManyRequests,
	apierr.ErrInternalError,
	apierr.ErrTemporarilyUnavailable,
	apierr.ErrDeadlineExceeded,
}

// isTransientHTTPError reports whether err is an HTTP response with a status
// that a later attempt may not repeat: 408, 429 or 5xx other than 501. The
// SDK's refresh client unwraps statuses it knows to an apierr sentinel and
// leaves others (e.g. 502) as an [httpclient.HttpError].
func isTransientHTTPError(err error) bool {
	for _, sentinel := range transientAPIErrors {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	herr, ok := errors.AsType[*httpclient.HttpError](err)
	if !ok || herr.Response == nil {
		return false
	}
	switch herr.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		return true
	case http.StatusNotImplemented:
		return false
	default:
		return herr.StatusCode >= 500
	}
}
