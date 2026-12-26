package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/databricks-sdk-go"
)

// A multi-node AI Runtime session (`databricks air ssh`) runs this server on every node. The
// launcher that starts it names this node and every node, so a connection that lands on one node
// can be passed on to the node the client asked for. A single-node session sets neither.
const (
	nodeIndexEnvVar = "DATABRICKS_AIR_SSH_NODE_INDEX"
	nodeHostsEnvVar = "DATABRICKS_AIR_SSH_NODE_HOSTS"
)

// NodeQueryParameter names the node a client's /ssh request is for. Absent means node 0.
const NodeQueryParameter = proxy.NodeQueryParameter

// forwardedHeader marks a request one node passed on to another, so the receiving node serves it
// and never passes it on again.
const forwardedHeader = "X-Databricks-Ssh-Forwarded-Node"

// NodeCountCapability is the /capabilities key that says how many nodes the session has. A server
// that predates multi-node sessions doesn't send it, which a client reads as one node it can't route.
const NodeCountCapability = "node_count"

// Nodes are a session's nodes as this server sees them.
type Nodes struct {
	// This node's index into Hosts.
	Index int
	// Every node's host name, by index. Empty on a single-node session.
	Hosts []string
}

// Count is the session's node count: 1 for a single-node session.
func (n Nodes) Count() int {
	return max(len(n.Hosts), 1)
}

// NodesFromEnv reads the launcher's view of the session's nodes. Neither variable set is a
// single-node session; one without the other, or values that don't agree, is an error.
func NodesFromEnv(getenv func(string) string) (Nodes, error) {
	rawIndex, rawHosts := getenv(nodeIndexEnvVar), getenv(nodeHostsEnvVar)
	if rawIndex == "" && rawHosts == "" {
		return Nodes{}, nil
	}
	if rawIndex == "" || rawHosts == "" {
		return Nodes{}, fmt.Errorf("%s and %s must be set together", nodeIndexEnvVar, nodeHostsEnvVar)
	}
	hosts := strings.Split(rawHosts, ",")
	for _, host := range hosts {
		if host == "" || strings.ContainsAny(host, ":/?#@ ") {
			return Nodes{}, fmt.Errorf("%s has an invalid host name: %q", nodeHostsEnvVar, host)
		}
	}
	index, err := strconv.Atoi(rawIndex)
	if err != nil || index < 0 || index >= len(hosts) {
		return Nodes{}, fmt.Errorf("%s=%q is not one of the session's %d nodes", nodeIndexEnvVar, rawIndex, len(hosts))
	}
	return Nodes{Index: index, Hosts: hosts}, nil
}

// hostKeyPollInterval is how often a node other than node 0 checks for node 0's host key.
var hostKeyPollInterval = 2 * time.Second

// hostKeyWaitTimeout bounds how long a node other than node 0 waits for node 0's host key.
var hostKeyWaitTimeout = 5 * time.Minute

// serverKeyPair returns the server's host key pair. On a multi-node session only node 0 creates
// it: every node serves the same host key, which the client pins once for the session, and two
// nodes creating it at once would leave one serving a key the scope no longer holds.
func serverKeyPair(ctx context.Context, client *databricks.WorkspaceClient, opts ServerOptions) ([]byte, []byte, error) {
	if opts.Nodes.Index == 0 {
		return keys.CheckAndGenerateSSHKeyPairFromSecrets(ctx, client, opts.SecretScopeName, opts.ServerPrivateKeyName, opts.ServerPublicKeyName)
	}
	log.Infof(ctx, "Waiting for node 0 to create the host key in secret scope %s", opts.SecretScopeName)
	ctx, cancel := context.WithTimeout(ctx, hostKeyWaitTimeout)
	defer cancel()
	privateKey, publicKey, err := keys.WaitForSSHKeyPairFromSecrets(ctx, client, opts.SecretScopeName, opts.ServerPrivateKeyName, opts.ServerPublicKeyName, hostKeyPollInterval)
	if err != nil {
		return nil, nil, fmt.Errorf("waiting up to %v for node 0 to create the host key in secret scope %s: %w", hostKeyWaitTimeout, opts.SecretScopeName, err)
	}
	return privateKey, publicKey, nil
}

// routeToNode serves an /ssh request for this node with local, and passes a request for another
// node, whole, to that node's server on port: the WebSocket upgrade and the session resume
// parameters reach it unchanged, so a reconnect that lands on any node finds the same session.
// A request that names no node is for node 0, because the platform may deliver a connection to
// any node. It only ever forwards to the session's own nodes, at /ssh on this server's port. A
// relayed stream counts as one of this node's clients while it lasts, so this node's idle timer and
// client limit see it.
func routeToNode(nodes Nodes, port int, relays relayCounter, local http.Handler) http.Handler {
	peers := make([]http.Handler, len(nodes.Hosts))
	for i, host := range nodes.Hosts {
		if i != nodes.Index {
			peers[i] = peerProxy(i, net.JoinHostPort(host, strconv.Itoa(port)))
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		node := 0
		if raw := r.URL.Query().Get(NodeQueryParameter); raw != "" {
			var err error
			node, err = strconv.Atoi(raw)
			if err != nil || node < 0 || node >= nodes.Count() {
				http.Error(w, fmt.Sprintf("node %s is not one of this session's %d node(s)", raw, nodes.Count()), http.StatusBadRequest)
				return
			}
		}
		if node == nodes.Index {
			local.ServeHTTP(w, r)
			return
		}
		// Only a launcher that gave the nodes different host lists gets here.
		if r.Header.Get(forwardedHeader) != "" {
			http.Error(w, fmt.Sprintf("node %d received a connection for node %d from another node", nodes.Index, node), http.StatusBadGateway)
			return
		}
		if !relays.TryAddRelay() {
			http.Error(w, "Maximum clients reached", http.StatusServiceUnavailable)
			return
		}
		defer relays.RemoveRelay()
		peers[node].ServeHTTP(w, r)
	})
}

// relayCounter counts the streams a node relays to its peers as its clients.
type relayCounter interface {
	TryAddRelay() bool
	RemoveRelay()
}

// peerProxy passes a request to node's server at hostPort as its own /ssh request for that node,
// marked as forwarded, so the peer serves it locally.
func peerProxy(node int, hostPort string) http.Handler {
	// Peers are reached directly: a proxy from the job's environment can't reach them.
	return &httputil.ReverseProxy{
		Transport: &http.Transport{
			DialContext:     (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			IdleConnTimeout: 90 * time.Second,
		},
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = hostPort
			pr.Out.URL.Path = "/ssh"
			pr.Out.URL.RawPath = ""
			query := pr.Out.URL.Query()
			query.Set(NodeQueryParameter, strconv.Itoa(node))
			pr.Out.URL.RawQuery = query.Encode()
			pr.Out.Host = hostPort
			pr.Out.Header.Set(forwardedHeader, strconv.Itoa(node))
			// The peer hop is plain HTTP inside the session, and the peer's server reads no
			// credentials, so none are passed on.
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
		},
		// SSH traffic must not wait in a buffer.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, fmt.Sprintf("failed to reach node %d: %v", node, err), http.StatusBadGateway)
		},
	}
}
