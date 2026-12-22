package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/databricks-sdk-go"
	"github.com/gorilla/websocket"
)

func createWebsocketConnection(ctx context.Context, client *databricks.WorkspaceClient, dial proxy.DialRequest, clusterID string, serverPort, node int, liteswap string) (*websocket.Conn, error) {
	proxyURL, err := getProxyURL(ctx, client, dial, clusterID, serverPort, node)
	if err != nil {
		return nil, fmt.Errorf("failed to get proxy URL: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, proxyURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	if liteswap != "" {
		req.Header.Set("x-databricks-traffic-id", "testenv://liteswap/"+liteswap)
	}
	if err := client.Config.Authenticate(req); err != nil {
		return nil, fmt.Errorf("failed to authenticate: %w", err)
	}

	// websocket connection manages lifecycle of the response object, no need to close the body
	conn, resp, err := dialWebsocket(ctx, req.URL.String(), req.Header)
	if resp != nil {
		resp.Body.Close()
	}
	if err != nil {
		// Only the server's explicit session refusals bypass the retry budget.
		// Other responses, including 408, can come from an intermediary.
		if dial.Reattach && resp != nil && (resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusGone) {
			return nil, errors.Join(proxy.ErrReattachRejected, fmt.Errorf("reattach failed (HTTP %d): %w", resp.StatusCode, err))
		}
		return nil, fmt.Errorf("failed to establish websocket connection: %w", err)
	}

	return conn, nil
}

// websocketProxy picks the proxy for the tunnel's websocket, as for gorilla's default dialer. A
// var so tests can set a proxy: [http.ProxyFromEnvironment] reads the environment once per
// process.
var websocketProxy = http.ProxyFromEnvironment

// dialWebsocket dials with gorilla's default dialer, except that it sends the CONNECT to an
// http:// proxy itself. Gorilla reports a proxy's error status as untyped text; here it is a
// *ProxyConnectError, so that [RetryWhileOffline] can tell a proxy whose upstream is unreachable
// from one that refuses the request.
func dialWebsocket(ctx context.Context, urlStr string, header http.Header) (*websocket.Conn, *http.Response, error) {
	dialer := *websocket.DefaultDialer
	// The dialer calls Proxy before it dials, and only once.
	var connectProxy *url.URL
	dialer.Proxy = func(req *http.Request) (*url.URL, error) {
		proxyURL, err := websocketProxy(req)
		if err != nil || proxyURL == nil || proxyURL.Scheme != "http" {
			return proxyURL, err
		}
		connectProxy = proxyURL
		return nil, nil
	}
	var netDialer net.Dialer
	dialer.NetDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if connectProxy == nil {
			return netDialer.DialContext(ctx, network, addr)
		}
		return dialThroughProxy(ctx, &netDialer, connectProxy, network, addr)
	}
	return dialer.DialContext(ctx, urlStr, header)
}

// dialThroughProxy opens a tunnel to addr through the http:// proxy at proxyURL, as gorilla does
// for its default dialer.
func dialThroughProxy(ctx context.Context, netDialer *net.Dialer, proxyURL *url.URL, network, addr string) (net.Conn, error) {
	proxyAddr := proxyURL.Host
	if proxyURL.Port() == "" {
		proxyAddr = net.JoinHostPort(proxyURL.Hostname(), "80")
	}
	conn, err := netDialer.DialContext(ctx, network, proxyAddr)
	if err != nil {
		return nil, err
	}
	// The dialer bounds the handshake with ctx's deadline, and sets it on the connection only
	// after this returns, so set it for the CONNECT exchange too.
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			conn.Close()
			return nil, err
		}
	}

	connectReq := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: addr},
		Host:   addr,
		Header: make(http.Header),
	}
	if user := proxyURL.User; user != nil {
		if password, ok := user.Password(); ok {
			credential := base64.StdEncoding.EncodeToString([]byte(user.Username() + ":" + password))
			connectReq.Header.Set("Proxy-Authorization", "Basic "+credential)
		}
	}
	if err := connectReq.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	// The buffered reader can be dropped: the server behind the proxy does not speak until the
	// websocket handshake is sent.
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, connectReq)
	if err != nil {
		conn.Close()
		return nil, err
	}
	// Reset the reader first, so that closing the body does not read from conn.
	br.Reset(bytes.NewReader(nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		conn.Close()
		return nil, &ProxyConnectError{StatusCode: resp.StatusCode, Status: resp.Status}
	}
	return conn, nil
}

func getProxyURL(ctx context.Context, client *databricks.WorkspaceClient, dial proxy.DialRequest, clusterID string, serverPort, node int) (string, error) {
	workspaceID, err := auth.ResolveWorkspaceID(ctx, client)
	if err != nil {
		return "", fmt.Errorf("failed to get current workspace ID: %w", err)
	}
	return buildProxyWebsocketURL(client.Config.Host, workspaceID, clusterID, serverPort, node, dial)
}

// buildProxyWebsocketURL builds the driver-proxy websocket URL for an SSH tunnel.
//
// The scheme follows the host (http -> ws, else wss) instead of being hardcoded to
// wss, so the tunnel is also dialable against the plaintext local test server.
func buildProxyWebsocketURL(host, workspaceID, clusterID string, serverPort, node int, dial proxy.DialRequest) (string, error) {
	u, err := url.Parse(host)
	if err != nil {
		return "", fmt.Errorf("failed to parse host %q: %w", host, err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	default:
		u.Scheme = "wss"
	}
	// The /driver-proxy-api/o/<workspace-id>/... path is a legacy URL form on
	// the driver-proxy endpoint and uses an "o" path segment regardless of
	// whether the workspace ID itself is the legacy or new shape.
	u.Path = fmt.Sprintf("/driver-proxy-api/o/%s/%s/%d/ssh", workspaceID, clusterID, serverPort)
	query := url.Values{"id": {dial.ConnID}}
	// Read by the server of a multi-node AI Runtime session, which passes the connection on to
	// that node. Node 0 needs no parameter, so a single-node server never sees one.
	if node > 0 {
		query.Set(proxy.NodeQueryParameter, strconv.Itoa(node))
	}
	if dial.ResumeCapable {
		query.Set(proxy.ResumeVersionParameter, strconv.Itoa(proxy.ResumeProtocolVersion))
		// Sending "delivered" at all is what tells the server this client speaks the resume
		// protocol, so it buffers its own output for replay from the start of the session.
		query.Set("delivered", strconv.FormatInt(dial.Delivered, 10))
		if dial.Reattach {
			query.Set("reattach", "1")
		}
	}
	u.RawQuery = query.Encode()
	return u.String(), nil
}
