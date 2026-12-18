package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// enteredReader signals when the sending loop has passed its context check and called Read, so a
// test can cancel while the loop is reading src, which is where start's cleanup finds it.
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

// waitFor bounds a wait so a regressed sending loop fails the test instead of hanging the package.
func waitFor[T any](t *testing.T, ch <-chan T, failure string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal(failure)
		var zero T
		return zero
	}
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
	waitFor(t, src.entered, "the sending loop never reached its read")
	cancel()
	// What start's cleanup does to unblock the read.
	require.NoError(t, reader.Close())
	assert.ErrorIs(t, waitFor(t, result, "the sending loop never returned"), context.Canceled)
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
	conn, err := createTestWebsocketConnection("ws" + strings.TrimPrefix(server.URL, "http"))
	require.NoError(t, err)
	pc := newProxyConnection(nil)
	pc.conn.Store(conn)

	reader, writer := io.Pipe()
	defer reader.Close()
	src := &enteredReader{Reader: reader, entered: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := runSendingLoopInBackground(pc, ctx, src)
	waitFor(t, src.entered, "the sending loop never reached its read")
	cancel()
	// start's cleanup closes the connection while the read is about to return data.
	require.NoError(t, conn.Close())
	written := make(chan error, 1)
	go func() { _, err := writer.Write([]byte("late output")); written <- err }()
	assert.ErrorIs(t, waitFor(t, result, "the sending loop never returned"), context.Canceled)
	require.NoError(t, waitFor(t, written, "the late write never completed"))
}
