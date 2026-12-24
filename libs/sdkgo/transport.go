package sdkgo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/logger/httplog"
	"github.com/databricks/databricks-sdk-go/version"
)

// classicSDKSegment is the User-Agent segment that names the classic SDK.
const classicSDKSegment = "databricks-sdk-go/" + version.Version

// newHTTPClient returns the HTTP client for sdk-go. It hands each request to a classic API
// client built from cfg exactly as a classic WorkspaceClient builds its own, so the classic
// code decides the retries, timeouts and rate limit, authenticates each attempt and writes
// the debug log.
func newHTTPClient(cfg *config.Config) (*http.Client, error) {
	clientCfg, err := config.HTTPClientConfigFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	host, err := url.Parse(cfg.Host)
	if err != nil {
		return nil, err
	}
	base := cfg.HTTPTransport
	if base == nil {
		base = httptransport.NewDefault(cfg.InsecureSkipVerify)
	}
	clientCfg.Transport = sendTransport{base: base}
	// Each call appends its own visitors to these, so the slice has no spare capacity that
	// concurrent calls would write into.
	clientCfg.Visitors = slices.Clip(append(clientCfg.Visitors, copyRequest))
	// The CLI wraps the config's transport to rewrite responses to retried API DELETEs
	// (httptransport.RetriedDelete); requests to other hosts skip it, so that an *http.Transport
	// beneath it gets the response header timeout.
	otherHostBase := httptransport.Unwrap(base)
	if otherHostBase == nil {
		otherHostBase = httptransport.NewDefault(cfg.InsecureSkipVerify)
	}
	return &http.Client{Transport: transport{
		api:        httpclient.NewApiClient(clientCfg),
		otherHosts: otherHostTransport(otherHostBase, clientCfg.HTTPTimeout),
		host:       host,
	}}, nil
}

// otherHostTransport returns the transport for requests to hosts other than the config's,
// which the classic client doesn't send. sdk-go's call timeout is off, so it bounds the wait
// for a response header by the classic per-request timeout. It doesn't bound the body, which
// would cut a long transfer, as libs/filer's transfer client doesn't. A transport the config
// sets that isn't an *http.Transport, as tests set, is used as is.
func otherHostTransport(base http.RoundTripper, timeout time.Duration) http.RoundTripper {
	t, ok := base.(*http.Transport)
	if !ok {
		return base
	}
	if timeout == 0 {
		timeout = httptransport.DefaultHTTPTimeout
	}
	t = t.Clone()
	t.ResponseHeaderTimeout = timeout
	return t
}

// exchange carries one sdk-go request through the classic client, and its response back.
type exchange struct {
	// request is the request sdk-go sent.
	request *http.Request

	// stream is the body of request when the classic client gets it as a stream.
	stream io.Closer

	// queryMethodBody is the body of request when its method is GET, DELETE or HEAD. The
	// classic client sends request data on these methods as a query, so copyRequest sets it.
	queryMethodBody []byte

	// jsonBody is the JSON body that the classic client sends for request, as it logs it, or
	// nil when request has a body of a query method, a stream or none.
	jsonBody []byte

	// asksForJSON reports whether request asks for JSON or names no media type, as sdk-go's
	// requests do unless they stream a download. The classic client asks for JSON, as a
	// classic call does, and reads the response in full.
	asksForJSON bool

	// sent reports whether the classic client handed a request to its transport.
	sent bool

	// response is the response to the classic client's latest attempt.
	response *http.Response

	// body holds the body of response as the classic client read it, when request asks for
	// JSON or response has an error status.
	body bytes.Buffer
}

type exchangeKey struct{}

func exchangeFrom(ctx context.Context) *exchange {
	return ctx.Value(exchangeKey{}).(*exchange)
}

// transport is the transport of sdk-go's HTTP client.
type transport struct {
	api *httpclient.ApiClient

	// otherHosts sends the requests to hosts other than host.
	otherHosts http.RoundTripper

	// host is the config's host, the only one the classic client sends requests to.
	host *url.URL
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	clearDecodeError(req.Context())
	// The classic client sends a request to the config's host with the config's credentials
	// whatever its URL, so a request to another host goes out as sdk-go built it.
	if req.URL.Scheme != t.host.Scheme || req.URL.Host != t.host.Host {
		return t.otherHosts.RoundTrip(req)
	}

	accept := req.Header.Get("Accept")
	ex := &exchange{request: req, asksForJSON: accept == "" || accept == "application/json"}
	opts, err := requestOptions(ex)
	if err != nil {
		return nil, err
	}
	ctx := context.WithValue(req.Context(), exchangeKey{}, ex)
	// The classic client sets the Contents of responded to the body without reading it, once
	// it got a response that it doesn't turn into an error, so any error after that is the
	// decode's below. As responded isn't a raw target, such as an io.ReadCloser, the classic
	// client also asks for JSON when the request names no media type.
	var responded struct{ Contents io.ReadCloser }
	opts = append(opts, httpclient.WithResponseUnmarshal(&responded))
	// The classic client decodes the response to a request for JSON, as it decodes that of a
	// classic call, to make the classic error for a body that isn't JSON; sdk-go then decodes
	// the bytes it read. Any other response it hands back undecoded: the unread stream, or a
	// reader over the bytes of a JSON response.
	var body io.ReadCloser
	if ex.asksForJSON {
		opts = append(opts, httpclient.WithResponseUnmarshal(new(json.RawMessage)))
	} else {
		opts = append(opts, httpclient.WithResponseUnmarshal(&body))
	}
	// A classic call passes a path, so the classic client's request leaves its Host empty,
	// which the classic request log shows.
	err = t.api.Do(ctx, req.Method, req.URL.RequestURI(), opts...)
	// The classic client's transport closes a stream it sends, but no one closes one it never
	// sends, as when waiting for the rate limit fails.
	if ex.stream != nil && !ex.sent {
		_ = ex.stream.Close()
	}
	// Only sdk-go knows whether the call reads the body, so it also gets a body that the
	// classic client failed to decode, such as that of a delete, which neither SDK reads.
	if err == nil || responded.Contents != nil {
		if err != nil {
			keepDecodeError(ctx, err, ex.body.Bytes())
		} else if ex.asksForJSON {
			keepExchange(ctx, ex)
		}
		if ex.asksForJSON {
			body = io.NopCloser(bytes.NewReader(ex.body.Bytes()))
		}
		ex.response.Body = body
		return ex.response, nil
	}

	// The classic client turns an error status into an error, which sdk-go makes from the
	// response itself.
	if _, ok := errors.AsType[*apierr.APIError](err); ok && ex.response != nil && ex.response.StatusCode >= http.StatusBadRequest {
		// The classic client reads an error body it streams without closing it.
		_ = ex.response.Body.Close()
		ex.response.Body = io.NopCloser(bytes.NewReader(ex.body.Bytes()))
		return ex.response, nil
	}

	// net/http wraps an error of a transport in a *url.Error, so returning the cause of the
	// classic client's one keeps the error text of the classic path.
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return nil, urlErr.Err
	}
	// The classic client returns any other error without a URL, such as one reading the body.
	return nil, transportError{err: err}
}

// transportError is an error of the classic client that transport returns as is, which
// net/http wraps in a *url.Error that puts the request's method and URL in front of it.
type transportError struct {
	err error
}

func (e transportError) Error() string { return e.err.Error() }
func (e transportError) Unwrap() error { return e.err }

// UnwrapTransportError returns the error of the classic client that err, the error of an
// sdk-go call, holds in the *url.Error of net/http, so that it prints as on the classic
// path. Any other error comes back as is, as does a wrapper of one, whose own text is kept.
func UnwrapTransportError(err error) error {
	urlErr, ok := err.(*url.Error) //nolint:errorlint // Only the *url.Error itself, as a wrapper adds text.
	if !ok {
		return err
	}
	if tErr, ok := errors.AsType[transportError](urlErr.Err); ok {
		return tErr.err
	}
	return err
}

type decodeErrorKey struct{}

// decodeErrorSlot holds what classicDecodeError needs of the latest request that transport
// got on a context.
type decodeErrorSlot struct {
	mu sync.Mutex

	// err is the classic client's error decoding the response body, or nil when it had none.
	err error

	// syntax is the error of json.Unmarshal on that body. It depends only on the bytes, as
	// Unmarshal checks the whole input before decoding it, so sdk-go's decode of the same
	// body fails with an equal one.
	syntax json.SyntaxError

	// response is the classic client's response, whose Request is the request it sent, when
	// it read a JSON response in full and decoded it without an error, and nil otherwise.
	// requestBody is the JSON body of that request, which a request without one lacks, and
	// responseBody the body of response.
	response     *http.Response
	requestBody  []byte
	responseBody []byte
}

// withDecodeErrorSlot returns ctx with a slot for what classicDecodeError needs.
func withDecodeErrorSlot(ctx context.Context) context.Context {
	return context.WithValue(ctx, decodeErrorKey{}, &decodeErrorSlot{})
}

// clearDecodeError empties the slot of ctx, when ctx has one.
func clearDecodeError(ctx context.Context) {
	if slot, ok := ctx.Value(decodeErrorKey{}).(*decodeErrorSlot); ok {
		slot.mu.Lock()
		defer slot.mu.Unlock()
		slot.err = nil
		slot.response = nil
		slot.requestBody = nil
		slot.responseBody = nil
	}
}

// keepExchange puts the response of ex, which the classic client read in full and decoded
// without an error, in the slot of ctx with the bodies of both, when ctx has one.
func keepExchange(ctx context.Context, ex *exchange) {
	slot, ok := ctx.Value(decodeErrorKey{}).(*decodeErrorSlot)
	if !ok {
		return
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	slot.response = ex.response
	slot.requestBody = ex.jsonBody
	slot.responseBody = ex.body.Bytes()
}

// keepDecodeError puts err, the classic client's error decoding body, in the slot of ctx,
// when ctx has one.
func keepDecodeError(ctx context.Context, err error, body []byte) {
	slot, ok := ctx.Value(decodeErrorKey{}).(*decodeErrorSlot)
	if !ok {
		return
	}
	syntax, ok := errors.AsType[*json.SyntaxError](json.Unmarshal(body, new(json.RawMessage)))
	if !ok {
		return
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	slot.err = err
	slot.syntax = *syntax
}

// classicDecodeError returns err, the error of a call through sdk-go on ctx, with the
// classic error's bug-report prompt and request log, which sdk-go's error decoding a
// response body lacks, when err is that error for the body of the latest request that
// transport got on ctx. For a body that isn't JSON, it returns the classic client's own
// error. For JSON with a value of the wrong type for sdk-go's message, which the classic
// client decoded into a json.RawMessage, it returns the JSON error with the prefix and the
// report of the classic client's error. Any other error comes back as is, as does a wrapper.
func classicDecodeError(ctx context.Context, err error) error {
	slot, ok := ctx.Value(decodeErrorKey{}).(*decodeErrorSlot)
	if !ok {
		return err
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	// sdk-go wraps the error of json.Unmarshal once (decodeJSONResponse in genhelper.go).
	switch jsonErr := errors.Unwrap(err).(type) { //nolint:errorlint // Only sdk-go's own wrapper.
	case *json.SyntaxError:
		if slot.err != nil && *jsonErr == slot.syntax {
			return slot.err
		}
	case *json.UnmarshalTypeError:
		// Unlike a syntax error, a type error depends on sdk-go's message, which isn't known
		// here, so the latest JSON response stands for the body that failed to decode.
		if slot.response != nil {
			report := unexpectedResponse(slot.response, slot.requestBody, slot.responseBody)
			return fmt.Errorf("failed to unmarshal response body: %w. %s", jsonErr, report)
		}
	}
	return err
}

// unexpectedResponse returns the report that the classic client appends to its error
// decoding the body of resp (makeUnexpectedResponse in httpclient/response.go).
func unexpectedResponse(resp *http.Response, requestBody, responseBody []byte) string {
	rts := httplog.RoundTripStringer{
		Request:                  resp.Request,
		Response:                 resp,
		RequestBody:              requestBody,
		ResponseBody:             responseBody,
		DebugHeaders:             true,
		DebugTruncateBytes:       10 * 1024,
		DebugAuthorizationHeader: false,
	}
	return fmt.Sprintf("This is likely a bug in the Databricks SDK for Go or the underlying REST API. Please report this issue with the following debugging information to the SDK issue tracker at https://github.com/databricks/databricks-sdk-go/issues. Request log:\n```\n%s\n```", rts.String())
}

// requestOptions hands the body of ex's request to the classic client. A JSON body, which
// sdk-go holds in memory, goes as bytes, which the classic client replays on a retry and shows
// in its debug log, as it does the JSON of a classic call. Any other body goes as a stream,
// which it sends once, as it does the io.Reader of a classic call.
func requestOptions(ex *exchange) ([]httpclient.DoOption, error) {
	req := ex.request
	if req.Body == nil {
		return nil, nil
	}
	queryMethod := req.Method == http.MethodGet || req.Method == http.MethodDelete || req.Method == http.MethodHead
	if !queryMethod && !strings.HasPrefix(req.Header.Get("Content-Type"), "application/json") {
		ex.stream = req.Body
		return []httpclient.DoOption{httpclient.WithRequestData(req.Body)}, nil
	}
	body, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, err
	}
	if queryMethod {
		ex.queryMethodBody = body
		return nil, nil
	}
	body, err = sortedJSON(body)
	if err != nil {
		return nil, err
	}
	ex.jsonBody = body
	return []httpclient.DoOption{httpclient.WithRequestData(body)}, nil
}

// sortedJSON returns the JSON document body with the keys of each object in sorted
// order, as the classic SDK writes a request body: its marshal.Marshal turns a message
// into a map, which encoding/json writes in key order. sdk-go writes the fields of a
// message in proto order.
func sortedJSON(body []byte) ([]byte, error) {
	if len(body) == 0 {
		return body, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	// Keep each number as sdk-go wrote it, such as an int64 above 2^53.
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// copyRequest is a classic request visitor that copies sdk-go's request onto the classic one.
// It sets the headers the classic client didn't set: the classic client authenticates each
// attempt itself, so its auth headers stay.
func copyRequest(r *http.Request) error {
	ex := exchangeFrom(r.Context())
	if len(ex.queryMethodBody) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(ex.queryMethodBody))
		r.ContentLength = int64(len(ex.queryMethodBody))
	} else if ex.stream != nil {
		// The classic client can't tell the length of a stream. It knows the length of
		// a JSON body, which can differ from sdk-go's once its keys are sorted.
		r.ContentLength = ex.request.ContentLength
	}
	for key, values := range ex.request.Header {
		if _, ok := r.Header[key]; ok {
			continue
		}
		for _, value := range values {
			r.Header.Add(key, value)
		}
	}
	return nil
}

// sendTransport is the classic client's transport. It records each response for transport,
// and names sdk-go instead of the classic SDK in the User-Agent.
type sendTransport struct {
	base http.RoundTripper
}

func (t sendTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ex := exchangeFrom(req.Context())
	ex.sent = true
	// The classic client sets the User-Agent after its visitors run, so only its transport can
	// replace it. The header is set on the request in place because the classic client builds
	// the request for this attempt alone and logs its headers after sending it.
	req.Header.Set("User-Agent", userAgent(req.Header.Get("User-Agent"), ex.request.Header.Get("User-Agent")))
	ex.response = nil
	ex.body.Reset()
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if ex.asksForJSON || resp.StatusCode >= http.StatusBadRequest {
		// The classic client reads the body in full, to decode it or to make an error of it;
		// keep a copy for sdk-go.
		resp.Body = readCloser{Reader: io.TeeReader(resp.Body, &ex.body), Closer: resp.Body}
	}
	ex.response = resp
	return resp, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}

// userAgent returns the classic User-Agent with the segment that names the classic SDK
// replaced by the segments of sdk-go's User-Agent that name sdk-go and its modules. The
// product, cli/<version>, stays the first segment, as the classic SDK sends it, because usage
// monitoring attributes a request to the CLI by that segment.
func userAgent(classic, modular string) string {
	var sdk []string
	for segment := range strings.FieldsSeq(modular) {
		if strings.HasPrefix(segment, "sdk-go-") {
			sdk = append(sdk, segment)
		}
	}
	segments := strings.Fields(classic)
	i := slices.Index(segments, classicSDKSegment)
	if i < 0 {
		// The request of a redirect copies the headers of the one it follows, whose
		// User-Agent was already replaced.
		return classic
	}
	return strings.Join(slices.Replace(segments, i, i+1, sdk...), " ")
}
