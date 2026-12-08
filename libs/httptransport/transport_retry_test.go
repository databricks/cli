package httptransport_test

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHealthCheckedTransportReplacesDeadConnection(t *testing.T) {
	transport := httptransport.NewHealthCheckedTransport(false)
	transport.HTTP2.SendPingTimeout = time.Second
	transport.HTTP2.PingTimeout = time.Second
	proxy, get := httptransport.SetupDeadConnection(t, transport)

	// A request sent on the dead connection fails once the health check closes it, with an error
	// libs/retry retries. If the health check closed the connection before the request was sent,
	// the request already goes out on a new connection.
	_, err := get(10 * time.Second)
	if err != nil {
		require.ErrorContains(t, err, "http2: client connection lost")
		assert.True(t, retry.IsTransient(t.Context(), err))
	}

	proto, err := get(10 * time.Second)
	require.NoError(t, err)
	assert.Equal(t, "HTTP/2.0", proto)
	assert.EqualValues(t, 2, proxy.Accepted())
}
