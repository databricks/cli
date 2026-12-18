package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// enteredReader signals once a Read is blocked, so a test can end the session while the sending
// loop waits on src, which is where start's cleanup finds it.
type enteredReader struct {
	io.Reader
	entered chan struct{}
}

func (r *enteredReader) Read(b []byte) (int, error) {
	select {
	case r.entered <- struct{}{}:
	default:
	}
	return r.Reader.Read(b)
}

func runSendingLoopInBackground(pc *proxyConnection, ctx context.Context, src io.Reader) <-chan error {
	result := make(chan error, 1)
	go func() { result <- pc.runSendingLoop(ctx, src) }()
	return result
}

func TestSendingLoopReportsCancellationWhenSourceClosedAfterCancel(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	src := &enteredReader{Reader: reader, entered: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := runSendingLoopInBackground(newProxyConnection(nil), ctx, src)
	<-src.entered
	cancel()
	// What start's cleanup does to unblock the read.
	require.NoError(t, reader.Close())
	assert.ErrorIs(t, <-result, context.Canceled)
}

func TestSendingLoopReportsCancellationWhenConnectionClosedAfterCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	conn, response, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	response.Body.Close()
	pc := newProxyConnection(nil)
	pc.conn.Store(conn)

	reader, writer := io.Pipe()
	defer reader.Close()
	src := &enteredReader{Reader: reader, entered: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := runSendingLoopInBackground(pc, ctx, src)
	<-src.entered
	cancel()
	// start's cleanup closes the connection while the read is about to return data.
	require.NoError(t, conn.Close())
	go func() { _, _ = writer.Write([]byte("late output")) }()
	assert.ErrorIs(t, <-result, context.Canceled)
}
