package server

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func envOf(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func TestNodesFromEnvSingleNode(t *testing.T) {
	nodes, err := NodesFromEnv(envOf(nil))
	require.NoError(t, err)
	assert.Equal(t, Nodes{}, nodes)
	assert.Equal(t, 1, nodes.Count())
}

func TestNodesFromEnvMultiNode(t *testing.T) {
	nodes, err := NodesFromEnv(envOf(map[string]string{
		nodeIndexEnvVar: "1",
		nodeHostsEnvVar: "0.ai-daemon.app.test,1.ai-daemon.app.test",
	}))
	require.NoError(t, err)
	assert.Equal(t, Nodes{Index: 1, Hosts: []string{"0.ai-daemon.app.test", "1.ai-daemon.app.test"}}, nodes)
	assert.Equal(t, 2, nodes.Count())
}

func TestNodesFromEnvInvalid(t *testing.T) {
	for _, vars := range []map[string]string{
		{nodeIndexEnvVar: "0"},
		{nodeHostsEnvVar: "a.test,b.test"},
		{nodeIndexEnvVar: "2", nodeHostsEnvVar: "a.test,b.test"},
		{nodeIndexEnvVar: "-1", nodeHostsEnvVar: "a.test,b.test"},
		{nodeIndexEnvVar: "one", nodeHostsEnvVar: "a.test,b.test"},
		{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,"},
		{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,evil.test:22"},
		{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,evil.test/path"},
	} {
		_, err := NodesFromEnv(envOf(vars))
		assert.Error(t, err, "%v", vars)
	}
}

func localHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "local")
	})
}

func get(t *testing.T, h http.Handler, target string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec.Code, rec.Body.String()
}

func TestRouteToNodeServesThisNodeLocally(t *testing.T) {
	h := routeToNode(Nodes{Index: 1, Hosts: []string{"a.test", "b.test"}}, 7772, localHandler())
	for _, target := range []string{"/ssh?id=x", "/ssh?id=x&node=1"} {
		code, body := get(t, h, target)
		assert.Equal(t, http.StatusOK, code, target)
		assert.Equal(t, "local", body, target)
	}
}

func TestRouteToNodeSingleNodeServesOnlyNodeZero(t *testing.T) {
	h := routeToNode(Nodes{}, 7772, localHandler())
	code, body := get(t, h, "/ssh?id=x&node=0")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "local", body)

	code, body = get(t, h, "/ssh?id=x&node=1")
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, body, "node 1 is not one of this session's 1 node(s)")
}

func TestRouteToNodeRejectsAnUnknownNode(t *testing.T) {
	h := routeToNode(Nodes{Index: 0, Hosts: []string{"a.test", "b.test"}}, 7772, localHandler())
	for _, node := range []string{"2", "-1", "x"} {
		code, _ := get(t, h, "/ssh?id=x&node="+node)
		assert.Equal(t, http.StatusBadRequest, code, node)
	}
}

// A WebSocket request for another node reaches that node's server with the session's own query
// parameters and no node parameter, and carries frames both ways.
func TestRouteToNodePassesAWebSocketToThePeer(t *testing.T) {
	var peerQuery url.Values
	upgrader := websocket.Upgrader{}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ssh" {
			http.NotFound(w, r)
			return
		}
		peerQuery = r.URL.Query()
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		kind, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.WriteMessage(kind, append([]byte("peer:"), msg...))
	}))
	defer peer.Close()
	host, rawPort, err := net.SplitHostPort(strings.TrimPrefix(peer.URL, "http://"))
	require.NoError(t, err)
	port, err := strconv.Atoi(rawPort)
	require.NoError(t, err)

	entry := httptest.NewServer(routeToNode(Nodes{Index: 0, Hosts: []string{"unused.test", host}}, port, localHandler()))
	defer entry.Close()

	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(entry.URL, "http")+"/driver-proxy-http/ssh?id=abc&delivered=0&node=1", nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	defer conn.Close()
	require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte("hello")))
	_, reply, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.Equal(t, "peer:hello", string(reply))
	assert.Equal(t, "abc", peerQuery.Get("id"))
	assert.Equal(t, "0", peerQuery.Get("delivered"))
	assert.False(t, peerQuery.Has(NodeQueryParameter))
}

func TestRouteToNodeReportsAnUnreachablePeer(t *testing.T) {
	// Port 1 on loopback refuses the connection.
	h := routeToNode(Nodes{Index: 0, Hosts: []string{"a.test", "127.0.0.1"}}, 1, localHandler())
	code, body := get(t, h, "/ssh?id=x&node=1")
	assert.Equal(t, http.StatusBadGateway, code)
	assert.Contains(t, body, "failed to reach node 1")
}
