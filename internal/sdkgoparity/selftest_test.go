package sdkgoparity

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func baseRequest() recordedRequest {
	return recordedRequest{
		Method: http.MethodPost,
		Path:   "/api/2.0/things/a%20b",
		Query:  "flag=true&name=a%20b",
		Header: http.Header{
			"Accept":         {"application/json"},
			"Content-Length": {"21"},
			"Content-Type":   {"application/json"},
			"Traceparent":    {"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"},
			"User-Agent":     {"cli/0.0.0 databricks-sdk-go/0.204.0 go/1.27 os/linux auth/pat"},
		},
		Body: []byte(`{"a":1,"b":{"c":"d"}}`),
	}
}

// TestCompareRequestsFindsEachPart injects a difference into each compared part of a request
// and checks that the comparison reports it in that part.
func TestCompareRequestsFindsEachPart(t *testing.T) {
	sdkGoUserAgent := "cli/0.0.0 sdk-go-core/0.1.0 go/1.27 os/linux auth/pat sdk-go-files/0.9.0"
	tests := []struct {
		name   string
		inject func(r *recordedRequest)
		part   string
	}{
		{
			name:   "method",
			inject: func(r *recordedRequest) { r.Method = http.MethodPut },
			part:   "method",
		},
		{
			name:   "path escaping",
			inject: func(r *recordedRequest) { r.Path = "/api/2.0/things/a b" },
			part:   "path",
		},
		{
			name:   "query order",
			inject: func(r *recordedRequest) { r.Query = "name=a%20b&flag=true" },
			part:   "query",
		},
		{
			name:   "query encoding",
			inject: func(r *recordedRequest) { r.Query = "flag=true&name=a+b" },
			part:   "query",
		},
		{
			name:   "query value",
			inject: func(r *recordedRequest) { r.Query = "flag=True&name=a%20b" },
			part:   "query",
		},
		{
			name:   "query order beside an extra key",
			inject: func(r *recordedRequest) { r.Query = "name=a%20b&extra=1&flag=true" },
			part:   "query",
		},
		{
			name:   "repeated query key",
			inject: func(r *recordedRequest) { r.Query = "flag=true&flag=true&name=a%20b" },
			part:   "query",
		},
		{
			name:   "header value",
			inject: func(r *recordedRequest) { r.Header.Set("Accept", "*/*") },
			part:   "header:Accept",
		},
		{
			name:   "missing header",
			inject: func(r *recordedRequest) { r.Header.Del("Content-Type") },
			part:   "header:Content-Type",
		},
		{
			name:   "User-Agent segment",
			inject: func(r *recordedRequest) { r.Header.Set("User-Agent", "cli/0.0.0 sdk-go-core/0.1.0 go/1.27 os/linux") },
			part:   "user-agent",
		},
		{
			name:   "User-Agent first segment",
			inject: func(r *recordedRequest) { r.Header.Set("User-Agent", "go/1.27 cli/0.0.0 os/linux auth/pat") },
			part:   "user-agent",
		},
		{
			name:   "traceparent format",
			inject: func(r *recordedRequest) { r.Header.Set("Traceparent", "not-a-trace") },
			part:   "traceparent",
		},
		{
			name:   "missing traceparent",
			inject: func(r *recordedRequest) { r.Header.Del("Traceparent") },
			part:   "traceparent",
		},
		{
			name:   "body key order",
			inject: func(r *recordedRequest) { r.Body = []byte(`{"b":{"c":"d"},"a":1}`) },
			part:   "body",
		},
		{
			name:   "body value",
			inject: func(r *recordedRequest) { r.Body = []byte(`{"a":"1","b":{"c":"d"}}`) },
			part:   "body",
		},
		{
			name:   "body field",
			inject: func(r *recordedRequest) { r.Body = []byte(`{"a":1,"b":{"c":"d","e":2}}`) },
			part:   "body",
		},
		{
			name:   "body whitespace",
			inject: func(r *recordedRequest) { r.Body = []byte(`{"a":1, "b":{"c":"d"}}`) },
			part:   "body",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			classic, sdkGo := baseRequest(), baseRequest()
			// The SDK segments of the User-Agent differ by design.
			sdkGo.Header.Set("User-Agent", sdkGoUserAgent)
			assert.Empty(t, compareRequests(classic, sdkGo))

			tc.inject(&sdkGo)
			var parts []string
			for _, d := range compareRequests(classic, sdkGo) {
				parts = append(parts, d.part)
			}
			assert.Contains(t, parts, tc.part)
		})
	}
}

// TestCompareJSONFindsResponseDifferences injects a difference into the JSON that sdk-go
// writes of a response and checks that the comparison reports it.
func TestCompareJSONFindsResponseDifferences(t *testing.T) {
	classic := []byte(`{"id":9007199254740993,"items":[{"name":"x"}],"state":"RUNNING"}`)
	tests := []struct {
		name  string
		sdkGo string
		kind  string
	}{
		{
			name:  "key order",
			sdkGo: `{"state":"RUNNING","id":9007199254740993,"items":[{"name":"x"}]}`,
			kind:  "order",
		},
		{
			name:  "missing field",
			sdkGo: `{"id":9007199254740993,"items":[{"name":"x"}]}`,
			kind:  "drops",
		},
		{
			name:  "extra field",
			sdkGo: `{"id":9007199254740993,"items":[{"name":"x","size":1}],"state":"RUNNING"}`,
			kind:  "adds",
		},
		{
			name:  "int64 as a string",
			sdkGo: `{"id":"9007199254740993","items":[{"name":"x"}],"state":"RUNNING"}`,
			kind:  "changes",
		},
		{
			name:  "number precision",
			sdkGo: `{"id":9007199254740992,"items":[{"name":"x"}],"state":"RUNNING"}`,
			kind:  "changes",
		},
		{
			name:  "escaping",
			sdkGo: `{"id":9007199254740993,"items":[{"name":"` + "\\u0078" + `"}],"state":"RUNNING"}`,
			kind:  "encoding",
		},
		{
			name:  "no output",
			sdkGo: ``,
			kind:  "presence",
		},
		{
			name:  "key order beside an extra field",
			sdkGo: `{"state":"RUNNING","id":9007199254740993,"items":[{"name":"x"}],"size":1}`,
			kind:  "adds order",
		},
		{
			name:  "escaping beside a missing field",
			sdkGo: `{"id":9007199254740993,"items":[{"name":"` + "\\u0078" + `"}]}`,
			kind:  "drops encoding",
		},
	}
	assert.Empty(t, compareJSON(classic, classic))
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var kinds []string
			for _, d := range compareJSON(classic, []byte(tc.sdkGo)) {
				kinds = append(kinds, d.kind)
			}
			assert.Equal(t, strings.Fields(tc.kind), kinds)
		})
	}
}

// TestCompareKnownFindsUnlistedAndStale checks that the regression test fails on a
// difference that the list doesn't hold and on an entry that the run no longer measures.
func TestCompareKnownFindsUnlistedAndStale(t *testing.T) {
	kept := knownDifference{Method: "a/v1.Get", Case: caseRequest, Part: "body", Difference: "x", RootCause: "r", Fix: "f"}
	fixed := knownDifference{Method: "a/v1.List", Case: caseRequest, Part: "query", Difference: "y", RootCause: "r", Fix: "f"}
	added := knownDifference{Method: "a/v1.Put", Case: caseResponse, Part: "json", Difference: "z", RootCause: "r", Fix: "f"}
	reworded := kept
	reworded.RootCause = "another cause"

	unlisted, stale := compareKnown([]knownDifference{kept, fixed}, []knownDifference{kept, added})
	assert.Equal(t, []knownDifference{added}, unlisted)
	assert.Equal(t, []knownDifference{fixed}, stale)

	unlisted, stale = compareKnown([]knownDifference{kept}, []knownDifference{reworded})
	assert.Equal(t, []knownDifference{reworded}, unlisted)
	assert.Empty(t, stale)
}
