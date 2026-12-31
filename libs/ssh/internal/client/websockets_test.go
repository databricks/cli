package client

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/databricks-sdk-go"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An answer without a node count is one node; no answer is an unknown count.
func TestServerCapabilities(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   capabilities
	}{
		{
			// An older server, or a node whose server isn't up yet: unknown, left to the server.
			name:   "old server",
			status: http.StatusNotFound,
			body:   "not found",
			want:   capabilities{},
		},
		{
			name:   "server not serving yet",
			status: http.StatusBadGateway,
			body:   "bad gateway",
			want:   capabilities{},
		},
		{
			name:   "faulty v1 server",
			status: http.StatusOK,
			body:   `{"resume":true}`,
			want:   capabilities{NodeCount: 1},
		},
		{
			name:   "single-node server",
			status: http.StatusOK,
			body:   `{"resume_version":2}`,
			want:   capabilities{Resumable: true, NodeCount: 1},
		},
		{
			name:   "unknown protocol",
			status: http.StatusOK,
			body:   `{"resume_version":3}`,
			want:   capabilities{NodeCount: 1},
		},
		{
			name:   "multi-node server",
			status: http.StatusOK,
			body:   `{"resume_version":2,"node_count":4}`,
			want:   capabilities{Resumable: true, NodeCount: 4},
		},
		{
			name:   "invalid response",
			status: http.StatusOK,
			body:   `{`,
			want:   capabilities{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /driver-proxy-api/o/123/cluster/7772/capabilities", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token", WorkspaceID: "123", AuthType: "pat"})
			require.NoError(t, err)
			got, err := serverCapabilities(t.Context(), client, "cluster", 7772, "")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCreateWebsocketConnectionReattachRejected(t *testing.T) {
	for _, tc := range []struct {
		status   int
		rejected bool
	}{
		{http.StatusGone, true},
		{http.StatusConflict, true},
		{http.StatusUnauthorized, false},
		{http.StatusForbidden, false},
		{http.StatusRequestTimeout, false},
		{http.StatusTooManyRequests, false},
		{http.StatusServiceUnavailable, false},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /driver-proxy-api/o/123/cluster/7772/ssh", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token", WorkspaceID: "123", AuthType: "pat"})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			_, err = createWebsocketConnection(ctx, client, proxy.DialRequest{ConnID: "test", ResumeCapable: true, Reattach: true}, "cluster", 7772, 0, "")
			require.Error(t, err)
			if tc.rejected {
				assert.ErrorIs(t, err, proxy.ErrReattachRejected)
			} else {
				assert.NotErrorIs(t, err, proxy.ErrReattachRejected)
			}
		})
	}
}

func TestCreateWebsocketConnectionRetriesRequestTimeout(t *testing.T) {
	var reattachments atomic.Int32
	// The server does not track hijacked connections, so server.Close does not wait for the
	// handlers. The test waits for them itself, so their assertions run before it returns.
	var handlers sync.WaitGroup
	mux := http.NewServeMux()
	mux.HandleFunc("GET /driver-proxy-api/o/123/cluster/7772/ssh", func(w http.ResponseWriter, r *http.Request) {
		handlers.Add(1)
		defer handlers.Done()
		reattach := r.URL.Query().Get("reattach") == "1"
		if reattach && reattachments.Add(1) == 1 {
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer conn.Close()
		// Read every frame the client sends before closing. Closing a socket with unread data
		// makes the OS reset the connection, and on Windows the reset discards what the client
		// had not read yet, so the frames written here could be lost and the test would see an
		// extra drop.
		assert.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
		if !reattach {
			assert.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte("before")))
			// Drop the connection only once the client has acknowledged "before".
			waitForDelivered(t, conn, 6)
			return
		}
		assert.Equal(t, "6", r.URL.Query().Get("delivered"))
		assert.NoError(t, conn.WriteJSON(map[string]int{"delivered": 0}))
		assert.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte("after")))
		assert.NoError(t, conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "finished")))
		// Wait for the client's close frame, discarding its acknowledgments.
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				assert.True(t, websocket.IsCloseError(err, websocket.CloseNormalClosure), "unexpected read error: %v", err)
				return
			}
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token", WorkspaceID: "123", AuthType: "pat"})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	input, writer := io.Pipe()
	defer writer.Close()
	var output bytes.Buffer
	err = proxy.RunClientProxy(ctx, input, &output, func() <-chan time.Time { return nil }, time.Hour, true,
		func(ctx context.Context, req proxy.DialRequest) (*websocket.Conn, error) {
			return createWebsocketConnection(ctx, client, req, "cluster", 7772, 0, "")
		})
	// The client dials nothing more once RunClientProxy returns, so no handler can start after
	// this Wait begins.
	handlersDone := make(chan struct{})
	go func() {
		handlers.Wait()
		close(handlersDone)
	}()
	select {
	case <-handlersDone:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the server handlers to return")
	}
	require.NoError(t, err)
	assert.NoError(t, ctx.Err())
	assert.Equal(t, int32(2), reattachments.Load())
	assert.Equal(t, "beforeafter", output.String())
}

// waitForDelivered reads the client's acknowledgments until one reports exactly delivered bytes
// written to its output, failing the test if the read deadline passes first.
func waitForDelivered(t *testing.T, conn *websocket.Conn, delivered int) {
	for {
		var msg struct {
			Delivered int `json:"delivered"`
		}
		if err := conn.ReadJSON(&msg); !assert.NoError(t, err) {
			return
		}
		if msg.Delivered == delivered {
			return
		}
	}
}

func TestBuildProxyWebsocketURL(t *testing.T) {
	tests := []struct {
		name string
		host string
		node int
		dial proxy.DialRequest
		want string
	}{
		{
			// The server of a multi-node AI Runtime session passes the connection on to that node.
			name: "a node other than 0 is named",
			host: "http://127.0.0.1:8080",
			node: 2,
			dial: proxy.DialRequest{ConnID: "conn-1", ResumeCapable: true},
			want: "ws://127.0.0.1:8080/driver-proxy-api/o/900800700600/1234-567890-abc/7772/ssh?delivered=0&id=conn-1&node=2&resume_version=2",
		},
		{
			name: "https host is dialed over wss",
			host: "https://my-workspace.cloud.databricks.test",
			dial: proxy.DialRequest{ConnID: "conn-1"},
			want: "wss://my-workspace.cloud.databricks.test/driver-proxy-api/o/900800700600/1234-567890-abc/7772/ssh?id=conn-1",
		},
		{
			name: "plaintext http host is dialed over ws",
			host: "http://127.0.0.1:8080",
			dial: proxy.DialRequest{ConnID: "conn-1"},
			want: "ws://127.0.0.1:8080/driver-proxy-api/o/900800700600/1234-567890-abc/7772/ssh?id=conn-1",
		},
		{
			// A server that does not speak the resume protocol must see the URL it always saw,
			// so no resume parameters leak out when the capability probe said no.
			name: "a non-resumable dial carries no resume parameters",
			host: "http://127.0.0.1:8080",
			dial: proxy.DialRequest{ConnID: "conn-1", Delivered: 4096, Reattach: true},
			want: "ws://127.0.0.1:8080/driver-proxy-api/o/900800700600/1234-567890-abc/7772/ssh?id=conn-1",
		},
		{
			// The offset travels on every dial, not just a reattach: its presence is what tells
			// the server to start buffering its own output for replay.
			name: "a resumable dial always carries the delivered offset",
			host: "http://127.0.0.1:8080",
			dial: proxy.DialRequest{ConnID: "conn-1", ResumeCapable: true},
			want: "ws://127.0.0.1:8080/driver-proxy-api/o/900800700600/1234-567890-abc/7772/ssh?delivered=0&id=conn-1&resume_version=2",
		},
		{
			name: "a reattach states its intent and its offset",
			host: "http://127.0.0.1:8080",
			dial: proxy.DialRequest{ConnID: "conn-1", ResumeCapable: true, Delivered: 4096, Reattach: true},
			want: "ws://127.0.0.1:8080/driver-proxy-api/o/900800700600/1234-567890-abc/7772/ssh?delivered=4096&id=conn-1&reattach=1&resume_version=2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildProxyWebsocketURL(tt.host, "900800700600", "1234-567890-abc", 7772, tt.node, tt.dial)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// ChooseNode is asked only when the session's server reports more than one node. Otherwise the
// node stays as it was: a single-node answer checks it, and no answer leaves it to the server.
func TestResolveNode(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		node      int
		noChoose  bool
		chooseErr error
		asked     int
		want      int
		wantErr   string
	}{
		{
			name:   "single-node session",
			status: http.StatusOK,
			body:   `{"resume_version":2}`,
		},
		{
			name:   "multi-node session",
			status: http.StatusOK,
			body:   `{"resume_version":2,"node_count":3}`,
			asked:  3,
			want:   2,
		},
		{
			name:   "no answer keeps the node",
			status: http.StatusNotFound,
			body:   "not found",
			node:   2,
			want:   2,
		},
		{
			// --node, with no picker.
			name:     "--node in range",
			status:   http.StatusOK,
			body:     `{"resume_version":2,"node_count":3}`,
			node:     2,
			noChoose: true,
			want:     2,
		},
		{
			name:     "--node out of range",
			status:   http.StatusOK,
			body:     `{"resume_version":2,"node_count":2}`,
			node:     2,
			noChoose: true,
			wantErr:  "node 2 is not in this session, which has nodes 0 to 1",
		},
		{
			// A Ctrl-C at the picker ends the connect with the picker's error.
			name:      "picker interrupted",
			status:    http.StatusOK,
			body:      `{"resume_version":2,"node_count":3}`,
			asked:     3,
			chooseErr: cmdio.ErrCtrlC,
			wantErr:   cmdio.ErrCtrlC.Error(),
		},
		{
			// The picked node is checked like --node.
			name:    "out of range",
			status:  http.StatusOK,
			body:    `{"resume_version":2,"node_count":2}`,
			node:    2,
			asked:   2,
			wantErr: "node 2 is not in this session, which has nodes 0 to 1",
		},
		{
			name:    "single-node answer checks the node",
			status:  http.StatusOK,
			body:    `{"resume_version":2}`,
			node:    2,
			wantErr: "node 2 is not in this session, which has only node 0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /driver-proxy-api/o/123/cluster/7772/capabilities", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token", WorkspaceID: "123", AuthType: "pat"})
			require.NoError(t, err)
			asked := 0
			opts := ClientOptions{Node: tc.node}
			if !tc.noChoose {
				opts.ChooseNode = func(_ context.Context, nodeCount int) (int, error) {
					asked = nodeCount
					return 2, tc.chooseErr
				}
			}
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{}))
			node, err := resolveNode(ctx, client, "cluster", 7772, opts)
			// With a chooser and no node count, the user hears that the session went to node 0.
			if tc.status != http.StatusOK && !tc.noChoose {
				assert.Contains(t, stderr.String(), "Couldn't read this session's node count; connecting to node 0.")
			}
			assert.Equal(t, tc.asked, asked)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, node)
		})
	}
}
