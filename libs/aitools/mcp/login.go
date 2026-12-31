package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/databricks/cli/libs/browser"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// SignInPollInterval and SignInWaitTimeout are the polling settings of provider sign-in.
const (
	SignInPollInterval = 2 * time.Second
	SignInWaitTimeout  = 5 * time.Minute
)

// SignInTimeoutError means the caller's credential did not become ACTIVE before the wait ended. LastCheck is the
// failure of the last poll, when that poll failed; a poll that reads the credential clears it.
type SignInTimeoutError struct {
	LastCheck error
}

// Error implements error.
func (e *SignInTimeoutError) Error() string {
	return "sign-in did not complete before the timeout"
}

// Unwrap returns the failure of the last poll, so that errors.Is and errors.As see it.
func (e *SignInTimeoutError) Unwrap() error {
	return e.LastCheck
}

// ErrSignInFailed means the credential reached the FAILED provisioning state.
var ErrSignInFailed = errors.New("sign-in failed")

// SignInOptions controls how SignIn waits. Poll and Timeout are required. Profile names the profile in the notice
// before the page. Open, when set, opens the page in the background; it is not called when BROWSER=none, because the URL
// is already printed. OnPoll, when set, is called on each poll of the wait.
type SignInOptions struct {
	Profile string
	Poll    time.Duration
	Timeout time.Duration
	Open    func(ctx context.Context, url string) error
	OnPoll  func()
}

// CredentialState returns the provisioning state of the caller's sign-in to a sign-in-required
// service. It is "" when the caller has not signed in: the API answers NOT_FOUND until then.
func CredentialState(ctx context.Context, w *databricks.WorkspaceClient, service string) (catalog.ProvisioningInfoState, error) {
	cred, err := w.AiGateway.GetMcpServiceUserMappedCredential(ctx, catalog.GetMcpServiceUserMappedCredentialRequest{
		Name: serviceResourceName(service),
	})
	if IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if cred.ProvisioningInfo == nil {
		return "", nil
	}
	return cred.ProvisioningInfo.State, nil
}

// SignIn signs the caller in to a sign-in-required service, at url from SignInURL. When the caller is already signed in
// it returns alreadySignedIn true and nil, and prints nothing and opens no page. Otherwise it deletes a FAILED credential
// left by an earlier attempt or a DEGRADED one, prints url to out, opens it, and polls until the credential is ACTIVE.
// urlShown reports whether url was printed, which is not so when a read or the delete of such a credential fails first. A poll that
// fails with a server error or a network error is polled again until the wait ends; any other failed poll ends the
// sign-in. The errors are a *SignInTimeoutError, ErrSignInFailed, or an API error.
func SignIn(ctx context.Context, w *databricks.WorkspaceClient, url, service string, out io.Writer, opts SignInOptions) (alreadySignedIn, urlShown bool, err error) {
	state, err := CredentialState(ctx, w, service)
	if err != nil {
		return false, false, err
	}
	switch state {
	case catalog.ProvisioningInfoStateActive:
		return true, false, nil
	case catalog.ProvisioningInfoStateFailed, catalog.ProvisioningInfoStateDegraded:
		// A FAILED credential is left by an earlier attempt, and a DEGRADED one no longer works. Either is deleted, so that
		// the state seen while waiting is the result of this attempt, and so that the page starts from no credential.
		if _, err := SignOut(ctx, w, service); err != nil {
			return false, false, err
		}
	case catalog.ProvisioningInfoStateDeleting, catalog.ProvisioningInfoStateProvisioning, catalog.ProvisioningInfoStateUpdating:
		// Not a state this sign-in starts from; the wait below handles it.
	}

	fmt.Fprintf(out, "Sign in with the same account you use for Databricks profile %s.\n", opts.Profile)
	fmt.Fprintf(out, "Open this URL to sign in to %s:\n%s\n", service, url)
	// The page opens in the background. A browser command can run for as long as the browser is open, and the wait does
	// not depend on it. Its failure is reported when it returns, if that is before the sign-in completes.
	var opened <-chan error
	if !browser.IsDisabled(ctx) && opts.Open != nil {
		done := make(chan error, 1)
		go func() { done <- opts.Open(ctx, url) }()
		opened = done
	}
	fmt.Fprintln(out, "Waiting for sign-in...")

	// The timeout cancels the wait from a timer, not a context deadline: the SDK's rate limiter refuses a request whose
	// wait would exceed the deadline, which would hide the timeout (https://github.com/golang/time/blob/v0.14.0/rate/rate.go).
	// A poll still in flight is cut off too.
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(opts.Timeout, cancel)
	defer timer.Stop()
	ticker := time.NewTicker(opts.Poll) //nolint:forbidigo // sign-in poll runs in real time beside the real timeout above it
	defer ticker.Stop()

	// lastCheck is the failure of the last poll, if that poll failed. The timeout reports it.
	var lastCheck error
	for {
		select {
		case <-waitCtx.Done():
			return false, true, waitEnded(ctx, lastCheck)
		case err := <-opened:
			opened = nil
			if err != nil {
				fmt.Fprintf(out, "Could not open a browser (%v). Open the URL above.\n", err)
			}
		case <-ticker.C:
		}
		if opts.OnPoll != nil {
			opts.OnPoll()
		}

		state, err := CredentialState(waitCtx, w, service)
		if err != nil {
			if waitCtx.Err() != nil {
				return false, true, waitEnded(ctx, lastCheck)
			}
			if !transientPollError(err) {
				return false, true, err
			}
			lastCheck = err
			continue
		}
		lastCheck = nil
		// Other states (PROVISIONING, UPDATING, ...) mean the login has not completed yet.
		switch state {
		case catalog.ProvisioningInfoStateActive:
			return false, true, nil
		case catalog.ProvisioningInfoStateFailed:
			return false, true, ErrSignInFailed
		case catalog.ProvisioningInfoStateDegraded, catalog.ProvisioningInfoStateDeleting,
			catalog.ProvisioningInfoStateProvisioning, catalog.ProvisioningInfoStateUpdating:
			// The login has not completed yet.
		}
	}
}

// transientPollError reports whether a failed poll is worth polling again: a server error, or a network failure. Any
// other error, such as a refused credential, ends the sign-in. The CLI's OAuth client reports an error response as an
// HTTP error inside a URL error, so that error's status decides before the network failure does.
func transientPollError(err error) bool {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode >= http.StatusInternalServerError
	}
	if httpErr, ok := errors.AsType[*httpclient.HttpError](err); ok {
		return httpErr.StatusCode >= http.StatusInternalServerError
	}
	_, ok := errors.AsType[*url.Error](err)
	return ok
}

// waitEnded returns why the sign-in wait ended: the caller's cancellation, or else the timeout, with the failure of the
// last poll.
func waitEnded(ctx context.Context, lastCheck error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return &SignInTimeoutError{LastCheck: lastCheck}
}

// SignOut deletes the caller's sign-in to a service. It reports false when the caller was not
// signed in, which is not an error.
func SignOut(ctx context.Context, w *databricks.WorkspaceClient, service string) (bool, error) {
	_, err := w.AiGateway.DeleteMcpServiceUserMappedCredential(ctx, catalog.DeleteMcpServiceUserMappedCredentialRequest{
		Name: serviceResourceName(service),
	})
	if IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
