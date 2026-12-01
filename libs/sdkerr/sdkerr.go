// Package sdkerr gives the API errors of the modular Go SDK (github.com/databricks/sdk-go) the
// classic SDK's semantics and text, so that the CLI classifies and renders an error response the
// same way whichever SDK made the request.
package sdkerr

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"weak"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
	sdkapierr "github.com/databricks/sdk-go/core/apierr"
)

// APIError returns the classic SDK's API error for err: err's own classic *apierr.APIError, or
// for an sdk-go *apierr.APIError the error the classic SDK makes of the same response. Its
// fields and methods answer, as for any classic error, the status code, the error code, the
// message, the details and whether a resource is missing.
//
// sdk-go's error keeps no request. Its classic error names the request when the CLI's sdk-go
// transport made it (see Record). Otherwise it names none, and the classic SDK's overrides,
// which turn a "does not exist" 400 of some GET endpoints into a missing resource, don't apply.
func APIError(err error) (*apierr.APIError, bool) {
	if e, ok := errors.AsType[*apierr.APIError](err); ok {
		return e, true
	}
	m, ok := errors.AsType[*sdkapierr.APIError](err)
	if !ok {
		return nil, false
	}
	return classicOf(m)
}

// IsMissing reports whether err is an API error about a missing resource, as apierr.IsMissing
// does for a classic error. A 403 PERMISSION_DENIED is not missing.
func IsMissing(err error) bool {
	e, ok := APIError(err)
	return ok && e.IsMissing()
}

// Classic returns err as the classic SDK would have returned it. An sdk-go API error in err
// reads as its classic error (see APIError), so without sdk-go's "databricks-api error: "
// prefix, and the result unwraps to that classic error and to err. err comes back as is when it
// holds a classic API error or no sdk-go one.
//
// Only an sdk-go error whose text ends err's text, as fmt.Errorf("...: %w") puts it, reads as
// classic. err also comes back as is when a wrapper describes the sdk-go error in a text of its
// own, as the files client does for one without a message, so that it renders as it did and
// isn't described twice.
func Classic(err error) error {
	if _, ok := errors.AsType[*apierr.APIError](err); ok {
		return err
	}
	m, ok := errors.AsType[*sdkapierr.APIError](err)
	if !ok {
		return err
	}
	c, ok := classicOf(m)
	if !ok {
		return err
	}
	wrapperText, ok := strings.CutSuffix(err.Error(), m.Error())
	if !ok {
		return err
	}
	return &classicError{msg: wrapperText + c.Error(), classic: c, err: err}
}

type classicError struct {
	msg     string
	classic *apierr.APIError
	err     error
}

func (e *classicError) Error() string { return e.msg }

// Unwrap lists the classic error first, so that a search for a classic API error finds it.
func (e *classicError) Unwrap() []error { return []error{e.classic, e.err} }

func classicOf(m *sdkapierr.APIError) (*apierr.APIError, bool) {
	// sdk-go makes API errors of error statuses, and gives -1 for an error without a response.
	if m.HTTPStatusCode() < http.StatusBadRequest {
		return nil, false
	}
	key := weak.Make(m)
	if e, ok := pinned.Load(key); ok {
		return e.(*apierr.APIError), true
	}
	if e := recorded(m); e != nil {
		if _, loaded := pinned.LoadOrStore(key, e); !loaded {
			runtime.AddCleanup(m, unpin, key)
		}
		return e, true
	}
	return parse(m), true
}

// pinned holds the classic error of each sdk-go error that APIError found a record for, as long
// as the sdk-go error lives, so that its answers stay the same after Record drops the record.
var pinned sync.Map

func unpin(key weak.Pointer[sdkapierr.APIError]) {
	pinned.Delete(key)
}

// parse makes the classic error of m's response with the classic SDK's own parser. sdk-go keeps
// no request, so the parser gets one without a method or URL, which none of its overrides
// match, and the error then names no request.
func parse(m *sdkapierr.APIError) *apierr.APIError {
	status := m.HTTPStatusCode()
	req := &http.Request{URL: &url.URL{}}
	resp := &http.Response{
		StatusCode: status,
		// sdk-go keeps no status line. Over HTTP/2, which Databricks hosts serve, net/http builds
		// this one; the classic parser reads its text for an HTML body's error code.
		Status:  strconv.Itoa(status) + " " + http.StatusText(status),
		Header:  m.HTTPHeader(),
		Request: req,
	}
	// The parser takes the request's context for its trace logs, as the classic client gives it.
	err := apierr.GetAPIError(req.Context(), common.ResponseWrapper{
		Response:   resp,
		ReadCloser: io.NopCloser(bytes.NewReader(m.HTTPBody())),
	})
	resp.Request = nil
	return err.(*apierr.APIError) //nolint:errorlint // GetAPIError returns a bare *APIError for an error status.
}

// recordedErrors is how many classic errors Record keeps, the latest ones. Go can't tie a record
// to the life of the header map that sdk-go keeps, so the records are bounded instead. An
// sdk-go error finds its record when APIError first sees it before that many later error
// responses came through the transport, as when the CLI classifies or renders it right after
// the call, and keeps it from then on (see pinned).
const recordedErrors = 256

var records struct {
	sync.Mutex
	errs [recordedErrors]*apierr.APIError
	next int
}

// Record keeps e, the classic error of an error response that the CLI's sdk-go transport hands
// sdk-go, for APIError to give the sdk-go error made of that response. sdk-go keeps the
// response's header map, which is how the two are matched. Only what the CLI renders of the
// response is kept, so that a kept error holds no request body or context.
func Record(e *apierr.APIError) {
	resp := e.ResponseWrapper.Response
	kept := *e
	kept.ResponseWrapper = &common.ResponseWrapper{Response: &http.Response{
		Status:     resp.Status,
		StatusCode: resp.StatusCode,
		Header:     resp.Header,
		Request:    &http.Request{Method: resp.Request.Method, URL: resp.Request.URL},
	}}
	records.Lock()
	defer records.Unlock()
	records.errs[records.next] = &kept
	records.next = (records.next + 1) % recordedErrors
}

// recorded returns the classic error that Record kept for m's response, or nil.
func recorded(m *sdkapierr.APIError) *apierr.APIError {
	header := m.HTTPHeader()
	if header == nil {
		return nil
	}
	// Map identity: a kept map stays alive, so no other response's map can take its address.
	key := reflect.ValueOf(header).UnsafePointer()
	records.Lock()
	defer records.Unlock()
	for _, e := range records.errs {
		if e != nil && reflect.ValueOf(e.ResponseWrapper.Response.Header).UnsafePointer() == key {
			return e
		}
	}
	return nil
}
