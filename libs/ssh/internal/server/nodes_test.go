package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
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
	for _, tc := range []struct {
		name string
		vars map[string]string
	}{
		{"index without hosts", map[string]string{nodeIndexEnvVar: "0"}},
		{"hosts without index", map[string]string{nodeHostsEnvVar: "a.test,b.test"}},
		{"index past the last node", map[string]string{nodeIndexEnvVar: "2", nodeHostsEnvVar: "a.test,b.test"}},
		{"negative index", map[string]string{nodeIndexEnvVar: "-1", nodeHostsEnvVar: "a.test,b.test"}},
		{"index not a number", map[string]string{nodeIndexEnvVar: "one", nodeHostsEnvVar: "a.test,b.test"}},
		{"empty host", map[string]string{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,"}},
		{"host with a port", map[string]string{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,evil.test:22"}},
		{"host with a path", map[string]string{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,evil.test/path"}},
		{"host with a query", map[string]string{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,evil.test?x"}},
		{"host with a fragment", map[string]string{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,evil.test#x"}},
		{"host with user info", map[string]string{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,user@evil.test"}},
		{"host with a space", map[string]string{nodeIndexEnvVar: "0", nodeHostsEnvVar: "a.test,evil test"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NodesFromEnv(envOf(tc.vars))
			assert.Error(t, err)
		})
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
	h := routeToNode(Nodes{Index: 1, Hosts: []string{"a.test", "b.test"}}, 7772, proxy.NewConnectionsManager(10, time.Hour), localHandler())
	code, body := get(t, h, "/ssh?id=x&node=1")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "local", body)
}

func TestRouteToNodeServesNoNodeOnNodeZero(t *testing.T) {
	h := routeToNode(Nodes{Index: 0, Hosts: []string{"a.test", "b.test"}}, 7772, proxy.NewConnectionsManager(10, time.Hour), localHandler())
	code, body := get(t, h, "/ssh?id=x")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "local", body)
}

// A forwarded request for another node means the nodes disagree on the host list: it is refused,
// not passed on again.
func TestRouteToNodeNeverForwardsTwice(t *testing.T) {
	h := routeToNode(Nodes{Index: 1, Hosts: []string{"a.test", "b.test"}}, 7772, proxy.NewConnectionsManager(10, time.Hour), localHandler())
	req := httptest.NewRequest(http.MethodGet, "/ssh?id=x&node=0", nil)
	req.Header.Set(forwardedHeader, "0")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.Contains(t, rec.Body.String(), "node 1 received a connection for node 0 from another node")
}

func TestRouteToNodeSingleNodeServesOnlyNodeZero(t *testing.T) {
	h := routeToNode(Nodes{}, 7772, proxy.NewConnectionsManager(10, time.Hour), localHandler())
	code, body := get(t, h, "/ssh?id=x&node=0")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "local", body)

	code, body = get(t, h, "/ssh?id=x&node=1")
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, body, "node 1 is not one of this session's 1 node(s)")
}

func TestRouteToNodeRejectsAnUnknownNode(t *testing.T) {
	h := routeToNode(Nodes{Index: 0, Hosts: []string{"a.test", "b.test"}}, 7772, proxy.NewConnectionsManager(10, time.Hour), localHandler())
	for _, node := range []string{"2", "-1", "x"} {
		code, _ := get(t, h, "/ssh?id=x&node="+node)
		assert.Equal(t, http.StatusBadRequest, code, node)
	}
}

// relayThroughPeer runs routeToNode for entry on node entryIndex of two nodes, with the other node
// served by a test peer, dials query over a WebSocket and returns the reply to "hello" and what the
// peer received. It checks that the entry counts the relay as a client while the stream is live,
// and stops counting it once the stream ends.
func relayThroughPeer(t *testing.T, entryIndex int, query string) (string, *http.Request) {
	connections := proxy.NewConnectionsManager(10, time.Hour)
	peerRequests := make(chan *http.Request, 1)
	upgrader := websocket.Upgrader{}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ssh" {
			http.NotFound(w, r)
			return
		}
		peerRequests <- r
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			kind, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(kind, append([]byte("peer:"), msg...))
		}
	}))
	defer peer.Close()
	host, rawPort, err := net.SplitHostPort(strings.TrimPrefix(peer.URL, "http://"))
	require.NoError(t, err)
	port, err := strconv.Atoi(rawPort)
	require.NoError(t, err)

	hosts := []string{host, host}
	hosts[entryIndex] = "unused.test"
	entry := httptest.NewServer(routeToNode(Nodes{Index: entryIndex, Hosts: hosts}, port, connections, localHandler()))
	defer entry.Close()

	header := http.Header{"Authorization": {"Bearer secret"}, "Cookie": {"session=secret"}}
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(entry.URL, "http")+"/driver-proxy-http/ssh?"+query, header)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte("hello")))
	_, reply, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.Equal(t, 1, connections.Count(), "a live relay is one of the entry node's clients")

	require.NoError(t, conn.Close())
	assert.Eventually(t, func() bool { return connections.Count() == 0 }, 5*time.Second, 10*time.Millisecond,
		"the relay stops counting once its stream ends")
	return string(reply), <-peerRequests
}

// A WebSocket request for another node reaches that node's server with the session's own query
// parameters, names that node and is marked as forwarded, and carries frames both ways.
func TestRouteToNodePassesAWebSocketToThePeer(t *testing.T) {
	reply, peerRequest := relayThroughPeer(t, 0, "id=abc&delivered=0&node=1")
	assert.Equal(t, "peer:hello", reply)
	query := peerRequest.URL.Query()
	assert.Equal(t, "abc", query.Get("id"))
	assert.Equal(t, "0", query.Get("delivered"))
	assert.Equal(t, "1", query.Get(NodeQueryParameter))
	assert.Equal(t, "1", peerRequest.Header.Get(forwardedHeader))
	assert.Empty(t, peerRequest.Header.Get("Authorization"))
	assert.Empty(t, peerRequest.Header.Get("Cookie"))
}

// A request with no node that lands on node 1 of 2, such as a reattach after a network drop, is
// for node 0, where the session is.
func TestRouteToNodePassesNoNodeOnToNodeZero(t *testing.T) {
	reply, peerRequest := relayThroughPeer(t, 1, "id=abc&reattach=true")
	assert.Equal(t, "peer:hello", reply)
	query := peerRequest.URL.Query()
	assert.Equal(t, "abc", query.Get("id"))
	assert.Equal(t, "true", query.Get("reattach"))
	assert.Equal(t, "0", query.Get(NodeQueryParameter))
}

// A relayed stream is one of the entry node's clients, so a full node refuses it.
func TestRouteToNodeCountsARelayAsAClient(t *testing.T) {
	connections := proxy.NewConnectionsManager(1, time.Hour)
	require.True(t, connections.TryAddRelay())
	h := routeToNode(Nodes{Index: 0, Hosts: []string{"a.test", "b.test"}}, 7772, connections, localHandler())
	code, body := get(t, h, "/ssh?id=x&node=1")
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Contains(t, body, "Maximum clients reached")
	assert.Equal(t, 1, connections.Count())
}

func TestRouteToNodeReportsAnUnreachablePeer(t *testing.T) {
	// A port that was just free refuses the connection.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())

	connections := proxy.NewConnectionsManager(10, time.Hour)
	h := routeToNode(Nodes{Index: 0, Hosts: []string{"a.test", "127.0.0.1"}}, port, connections, localHandler())
	code, body := get(t, h, "/ssh?id=x&node=1")
	assert.Equal(t, http.StatusBadGateway, code)
	assert.Contains(t, body, "failed to reach node 1")
	// The relay ended, so it no longer counts.
	assert.Equal(t, 0, connections.Count())
}

func TestCapabilitiesReportTheNodeCount(t *testing.T) {
	for _, tc := range []struct {
		name  string
		nodes Nodes
		want  int
	}{
		{"single node", Nodes{}, 1},
		{"three nodes", Nodes{Index: 2, Hosts: []string{"a.test", "b.test", "c.test"}}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := get(t, capabilitiesHandler(tc.nodes), "/capabilities")
			require.Equal(t, http.StatusOK, code)
			var capabilities map[string]int
			require.NoError(t, json.Unmarshal([]byte(body), &capabilities))
			assert.Equal(t, tc.want, capabilities[NodeCountCapability])
		})
	}
}

// Only node 0 creates the host key: another node reads it and never writes a secret.
func TestServerKeyPairOnAnotherNodeWaitsForNodeZero(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	secrets := m.GetMockSecretsAPI()
	opts := ServerOptions{
		Nodes:                Nodes{Index: 1, Hosts: []string{"a.test", "b.test"}},
		SecretScopeName:      "keys-scope",
		ServerPrivateKeyName: "server-private-key",
		ServerPublicKeyName:  "server-public-key",
	}
	value := func(s string) *workspace.GetSecretResponse {
		return &workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte(s))}
	}
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: "keys-scope", Key: "server-private-key"}).
		Return(nil, apierr.ErrResourceDoesNotExist).Once()
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: "keys-scope", Key: "server-private-key"}).
		Return(value("priv"), nil).Once()
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: "keys-scope", Key: "server-public-key"}).
		Return(value("pub"), nil).Once()
	// The mock fails the test on any PutSecret, since none is expected.

	defer func(interval time.Duration) { hostKeyPollInterval = interval }(hostKeyPollInterval)
	hostKeyPollInterval = time.Millisecond

	privateKey, publicKey, err := serverKeyPair(t.Context(), m.WorkspaceClient, opts)
	require.NoError(t, err)
	assert.Equal(t, "priv", string(privateKey))
	assert.Equal(t, "pub", string(publicKey))
}

func TestServerKeyPairOnAnotherNodeGivesUp(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockSecretsAPI().EXPECT().GetSecret(mock.Anything, mock.Anything).Return(nil, apierr.ErrResourceDoesNotExist)
	opts := ServerOptions{
		Nodes:                Nodes{Index: 1, Hosts: []string{"a.test", "b.test"}},
		SecretScopeName:      "keys-scope",
		ServerPrivateKeyName: "server-private-key",
		ServerPublicKeyName:  "server-public-key",
	}

	defer func(interval, timeout time.Duration) {
		hostKeyPollInterval, hostKeyWaitTimeout = interval, timeout
	}(hostKeyPollInterval, hostKeyWaitTimeout)
	hostKeyPollInterval, hostKeyWaitTimeout = time.Millisecond, 20*time.Millisecond

	_, _, err := serverKeyPair(t.Context(), m.WorkspaceClient, opts)
	assert.ErrorContains(t, err, "waiting up to 20ms for node 0 to create the host key in secret scope keys-scope")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}
