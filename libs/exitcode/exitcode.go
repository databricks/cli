// Package exitcode maps a command's error to the process exit status, so that a
// script can tell what kind of failure it was without parsing the message.
// docs/output.md lists the codes for users; they are part of the CLI's
// interface, so a code keeps its meaning once released.
package exitcode

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"slices"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/retries"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/databricks/sdk-go/core/apierr/codes"
)

const (
	// Failure is any failure not classified below, including CLI defects.
	Failure = 1

	// Usage is a command line or bundle configuration the CLI rejects: an
	// unknown command or flag, a missing argument, a bundle configuration that
	// does not validate.
	Usage = 2

	// FileSystem is a file or directory that is missing or not accessible, or
	// a program the command runs that is not installed.
	FileSystem = 3

	// Auth is missing or rejected credentials: no authentication is
	// configured, a login is missing or expired (cmd/root checks that, as
	// libs/auth/u2m depends on packages that use this one), or a service
	// answered 401 or 403. A 403 can also be a missing permission: Databricks
	// services answer 403 for an invalid token too, so the status can't tell
	// them apart.
	Auth = 4

	// Rejected is a request a service refused for a reason a retry won't fix:
	// any other 4xx answer, such as 400, 404 or 409.
	Rejected = 5

	// Transient is a failure a retry may fix: a 408, 429 or 5xx answer, a
	// network error, or a timeout.
	Transient = 6
)

// usageError marks an error as a usage error; see Usage.
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }

func (e *usageError) Unwrap() error { return e.err }

// AsUsage marks err as a usage error. Errors from argument and flag parsing
// carry no type of their own, so the code that knows a failure is a usage
// error marks it.
func AsUsage(err error) error {
	return &usageError{err: err}
}

// AsConsequence marks err as a consequence of another failure that the command reported, such as a resource skipped
// because a resource it depends on failed. It does not choose the exit status while that other failure does.
func AsConsequence(err error) error {
	return &consequenceError{err: err}
}

// IsConsequence returns whether err was marked with AsConsequence.
func IsConsequence(err error) bool {
	_, ok := errors.AsType[*consequenceError](err)
	return ok
}

type consequenceError struct{ err error }

func (e *consequenceError) Error() string { return e.err.Error() }

func (e *consequenceError) Unwrap() error { return e.err }

// WithCause returns an error whose text is message and whose chain holds cause, for code that writes its own message
// for a failure: the cause still decides the exit status, and its text stays out of the message.
func WithCause(message string, cause error) error {
	return &causeError{message: message, cause: cause}
}

type causeError struct {
	message string
	cause   error
}

func (e *causeError) Error() string { return e.message }

func (e *causeError) Unwrap() error { return e.cause }

// Join returns an error for independent failures of one command, such as runs that each failed to cancel, that
// exits with the lowest of their codes. Unlike errors.Join, whose callers also use it to add a cause to a failure, it
// says that each error is a failure of its own. Nil errors are dropped, and Join returns nil if all are nil. Its text
// is that of errors.Join.
func Join(errs ...error) error {
	errs = slices.DeleteFunc(slices.Clone(errs), func(err error) bool { return err == nil })
	if len(errs) == 0 {
		return nil
	}
	return &joinedError{errs: errs}
}

type joinedError struct{ errs []error }

func (e *joinedError) Error() string { return errors.Join(e.errs...).Error() }

func (e *joinedError) Unwrap() []error { return e.errs }

// Joined returns the failures that Join joined, when err's chain reaches them before a usage error marks it, and nil
// otherwise.
func Joined(err error) []error {
	joined, ok := errors.AsType[*joinedError](err)
	if !ok {
		return nil
	}
	// A usage error whose chain holds the join marks it as a whole.
	if usage, ok := errors.AsType[*usageError](err); ok && errors.Is(usage, joined) {
		return nil
	}
	return joined.errs
}

// Lowest returns the lowest code that classify gives the errors, as for logged diagnostics: the status does not
// depend on the order in which they were joined, and a transient code means that every failure may pass on retry.
// It is Failure when no error has a code.
func Lowest(errs []error, classify func(error) int) int {
	status := 0
	for _, err := range errs {
		if code := classify(err); code != 0 && (status == 0 || code < status) {
			status = code
		}
	}
	if status == 0 {
		return Failure
	}
	return status
}

// FromError returns the exit status for err: 0 for nil, the lowest code of the failures it joins (Join), and
// otherwise the first of the codes above whose condition the error chain meets, in the order they are checked below.
func FromError(err error) int {
	if err == nil {
		return 0
	}
	if joined := Joined(err); joined != nil {
		return Lowest(joined, FromError)
	}

	if _, ok := errors.AsType[*usageError](err); ok {
		return Usage
	}
	// An SDK waiter that gave up: its chain holds the last state it saw, which may be an error of any class. A waiter
	// that a canceled context ended reports a timeout too; that is a user who stopped the command, see below.
	if _, ok := errors.AsType[*retries.ErrTimedOut](err); ok && !errors.Is(err, context.Canceled) {
		return Transient
	}

	if errors.Is(err, config.ErrCannotConfigureDefault) {
		return Auth
	}

	// A service's answer decides first, even when a wrapper around it also
	// matches a file system condition below.
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		// A rate limit by its error code (REQUEST_LIMIT_EXCEEDED, RESOURCE_EXHAUSTED), which a service can send
		// with a status other than 429.
		if apiErr.IsTooManyRequests() {
			return Transient
		}
		return fromStatus(apiErr.StatusCode)
	}
	if apiErr, ok := errors.AsType[*sdkgoapierr.APIError](err); ok && sdkgoRateLimited(apiErr) {
		return Transient
	}
	// The newer SDK's API error (sdk-go/core/apierr), and other errors that carry the status of an HTTP
	// response, such as libs/skills.FetchError.
	if statusErr, ok := errors.AsType[interface {
		error
		HTTPStatusCode() int
	}](err); ok {
		// A status of 0 or less means the request got no response, and a 2xx one
		// that the body failed to arrive; the conditions below classify those.
		if status := fromStatus(statusErr.HTTPStatusCode()); status != Failure {
			return status
		}
	}
	// An HTTP answer that is not a Databricks API error, such as one from the OAuth token endpoint.
	if httpErr, ok := errors.AsType[*httpclient.HttpError](err); ok && httpErr.Response != nil {
		if status := fromStatus(httpErr.StatusCode); status != Failure {
			return status
		}
	}

	// A user who stopped the command (Ctrl+C) gets no class, also when the canceled context ended a connection.
	if errors.Is(err, context.Canceled) {
		return Failure
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Transient
	}
	// Only a request that timed out: a *url.Error also reports a URL that does
	// not parse and a failed TLS handshake, which no retry fixes. A network
	// error inside it matches below.
	if urlErr, ok := errors.AsType[*url.Error](err); ok && urlErr.Timeout() {
		return Transient
	}
	// The concrete types, not the net.Error interface: syscall.Errno implements
	// that interface too, so it would match every file system error.
	// A malformed address (an invalid port) and a host that does not exist fail
	// on every retry.
	if _, ok := errors.AsType[*net.AddrError](err); ok {
		return Failure
	}
	if dnsErr, ok := errors.AsType[*net.DNSError](err); ok {
		if dnsErr.IsNotFound {
			return Failure
		}
		return Transient
	}
	// A port the CLI can't listen on locally (in use, or not allowed) is not a
	// network failure, and not a file system one; only reaching a service is
	// transient.
	if opErr, ok := errors.AsType[*net.OpError](err); ok {
		if opErr.Op == "listen" {
			return Failure
		}
		return Transient
	}

	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, exec.ErrNotFound) {
		return FileSystem
	}
	// A program that could not be started for another reason, such as an
	// argument list that is too long, is not a file system error; one that is
	// missing or not permitted matched above.
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok && pathErr.Op != "fork/exec" {
		return FileSystem
	}

	return Failure
}

// sdkgoRateLimited reports whether a newer-SDK API error is a rate limit by its error code, as the classic SDK
// maps them: RESOURCE_EXHAUSTED is a canonical code, REQUEST_LIMIT_EXCEEDED is read from the response body.
func sdkgoRateLimited(apiErr *sdkgoapierr.APIError) bool {
	if apiErr.Code() == codes.ResourceExhausted {
		return true
	}
	var body struct {
		ErrorCode any `json:"error_code"`
	}
	if json.Unmarshal(apiErr.HTTPBody(), &body) != nil {
		return false
	}
	return body.ErrorCode == "REQUEST_LIMIT_EXCEEDED"
}

func fromStatus(status int) int {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return Auth
	case status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
		return Transient
	case status >= http.StatusBadRequest:
		return Rejected
	default:
		return Failure
	}
}
