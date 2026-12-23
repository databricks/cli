package gitwebhooks

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithJSONBody(t *testing.T) {
	r, err := http.NewRequest(http.MethodDelete, "https://example.test", nil)
	require.NoError(t, err)
	require.NoError(t, withJSONBody([]byte(`{"a":1}`))(r))

	assert.Equal(t, int64(7), r.ContentLength)
	assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
	for _, body := range []io.Reader{r.Body, mustGetBody(t, r), mustGetBody(t, r)} {
		b, err := io.ReadAll(body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"a":1}`, string(b))
	}
}

// mustGetBody returns a fresh body reader, as the transport does to replay a request.
func mustGetBody(t *testing.T, r *http.Request) io.Reader {
	body, err := r.GetBody()
	require.NoError(t, err)
	return body
}
