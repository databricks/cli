package httptransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceKeyHeaders(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get(ResourceKeyHeader))
	}))
	defer server.Close()
	client := &http.Client{Transport: ResourceKeyHeaders(nil)}

	tests := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{
			name: "no key",
			ctx:  t.Context(),
		},
		{
			name: "a resource",
			ctx:  WithResourceKey(t.Context(), "resources.jobs.foo"),
			want: "resources.jobs.foo",
		},
		{
			name: "a permissions node",
			ctx:  WithResourceKey(t.Context(), "resources.jobs.foo.permissions"),
			want: "resources.jobs.foo.permissions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got = nil
			req, err := http.NewRequestWithContext(tt.ctx, http.MethodGet, server.URL, nil)
			require.NoError(t, err)
			resp, err := client.Do(req)
			require.NoError(t, err)
			resp.Body.Close()
			assert.Equal(t, []string{tt.want}, got)
			// The caller's request is left as it was.
			assert.Empty(t, req.Header.Get(ResourceKeyHeader))
		})
	}
}

func TestResourceKeyHeadersUnwrap(t *testing.T) {
	base := &http.Transport{}
	rt := ResourceKeyHeaders(base)
	assert.Same(t, base, ConfiguredTransport(rt))
	assert.Same(t, base, ConfiguredTransport(&readRetrier{base: rt}))
	// Past the retries, the header stays.
	assert.Same(t, rt, WithoutReadRetries(&readRetrier{base: rt}))
	unwrapped, ok := Unwrap(&readRetrier{base: rt}).(*readRetrier)
	if assert.True(t, ok) {
		assert.Equal(t, &resourceKeyTransport{base: base}, unwrapped.base)
	}
	// A nil base, the default picked per request, stays nil.
	assert.Nil(t, Unwrap(ResourceKeyHeaders(nil)))
}
