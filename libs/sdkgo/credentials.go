package sdkgo

import (
	"context"
	"net/http"

	"github.com/databricks/databricks-sdk-go/config"
	sdkauth "github.com/databricks/sdk-go/auth"
)

// configCredentials adapts the CLI's resolved SDK config into the credentials
// interface expected by sdk-go clients. It signs a throwaway
// request with config.Authenticate and hands the resulting headers to the
// client, so an sdk-go client reuses the exact auth the rest of the CLI
// already resolved instead of re-reading a profile.
type configCredentials struct {
	cfg *config.Config

	// markLoginErrors makes AuthHeaders return a failure to authenticate as a loginError.
	markLoginErrors bool
}

// Name reports the resolved auth mechanism (e.g. "pat", "oauth-m2m"), which an
// sdk-go client folds into its User-Agent. The CLI resolves auth when it
// builds the workspace client, so AuthType is normally set before an sdk-go
// client is created; fall back to "unk" when it is empty because sdk-go clients
// reject an empty auth name with an "invalid value" error at construction.
func (c configCredentials) Name() string {
	if c.cfg.AuthType == "" {
		return "unk"
	}
	return c.cfg.AuthType
}

func (c configCredentials) AuthHeaders(ctx context.Context) ([]sdkauth.Header, error) {
	// The URL is irrelevant: config.Authenticate only reads it to pick the auth
	// scheme, and every sdk-go request targets the same host.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.Host, nil)
	if err != nil {
		return nil, err
	}
	if err := c.cfg.Authenticate(req); err != nil {
		if c.markLoginErrors {
			return nil, loginError{err}
		}
		return nil, err
	}

	headers := make([]sdkauth.Header, 0, len(req.Header))
	for key, values := range req.Header {
		for _, value := range values {
			headers = append(headers, sdkauth.Header{Key: key, Value: value})
		}
	}
	return headers, nil
}

// loginError is a failure to authenticate with the CLI's credentials, which both Go SDKs share,
// so WithLegacyHint returns it as is.
type loginError struct {
	error
}

func (e loginError) Unwrap() error {
	return e.error
}
