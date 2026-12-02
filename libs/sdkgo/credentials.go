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

// modularCredentials are the configCredentials of the clients that Options builds. They mark
// a failure to authenticate as a credentialsError, so WithLegacyHint doesn't blame the
// modular SDK for an error of the credentials that both Go SDKs share. The files client
// takes configCredentials, so its errors stay as they were.
type modularCredentials struct {
	configCredentials
}

func (c modularCredentials) AuthHeaders(ctx context.Context) ([]sdkauth.Header, error) {
	headers, err := c.configCredentials.AuthHeaders(ctx)
	if err != nil {
		return nil, credentialsError{err: err}
	}
	return headers, nil
}

// credentialsError is an error of the CLI's credentials.
type credentialsError struct {
	err error
}

func (e credentialsError) Error() string {
	return e.err.Error()
}

func (e credentialsError) Unwrap() error {
	return e.err
}
