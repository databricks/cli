package fakeworkspace

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/databricks/cli/libs/databrickscfg/profile"
)

// credentialHeaders are the headers the SDK authenticates a request with. A request to an
// external fake carries none of them but the dummy token.
var credentialHeaders = []string{
	"Authorization",
	"X-Databricks-Azure-SP-Management-Token",
	"X-Databricks-GCP-SA-Access-Token",
}

// externalBackend sends the requests addressed to the workspace to a fake that listens on a
// loopback address. The fake keeps its own state.
type externalBackend struct {
	// workspaceHost is the host the requests are addressed to, the workspace stood in for.
	workspaceHost string

	// fake is where the fake listens: a scheme and a loopback host.
	fake *url.URL

	transport *http.Transport
}

// newExternalBackend connects to a fake that runs outside the CLI. The mode's name is a
// profile, of which only the host is used: the address where the fake listens.
func newExternalBackend(ctx context.Context, opts BackendOptions) (Backend, error) {
	fake, err := externalFakeURL(ctx, opts.Name)
	if err != nil {
		return nil, fmt.Errorf("%s=%s: %w", EnvVar, opts.Name, err)
	}
	workspace, err := url.Parse(opts.Identity.Host)
	if err != nil || workspace.Host == "" {
		return nil, fmt.Errorf("%s=%s: invalid workspace host %q", EnvVar, opts.Name, opts.Identity.Host)
	}

	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		// A name such as localhost resolves through the system. Control sees the resolved
		// address before the connection is made, and refuses one that is not loopback.
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
				return fmt.Errorf("%s=%s: %s is not a loopback address", EnvVar, opts.Name, address)
			}
			return nil
		},
	}
	transport := &http.Transport{
		// No proxy: the fake is on this machine, and nothing may leave it.
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
	}

	return &externalBackend{
		workspaceHost: strings.ToLower(workspace.Host),
		fake:          fake,
		transport:     transport,
	}, nil
}

// externalFakeURL reads where the fake named name listens: the host of the profile name.
// Nothing else is read from the profile.
func externalFakeURL(ctx context.Context, name string) (*url.URL, error) {
	profiles, err := profile.GetProfiler(ctx).LoadProfiles(ctx, profile.WithName(name))
	if err != nil {
		return nil, err
	}
	if len(profiles) == 0 {
		return nil, fmt.Errorf("no profile %q with a host: add one whose host is where the fake listens, such as http://127.0.0.1:8080", name)
	}
	host := profiles[0].Host
	u, err := url.Parse(host)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("profile %q: host %q is not an http or https URL", name, host)
	}
	if !isLoopbackHost(u.Hostname()) {
		return nil, fmt.Errorf("profile %q: host %q is not a loopback address: an external fake must listen on this machine", name, host)
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// RoundTrip sends a request addressed to the workspace to the fake, still addressed to the
// workspace in its Host header, with the dummy token as its only credential. A request the
// fake addressed to itself, at exactly the scheme, host and port of its profile, such as one to
// a URL it handed out, goes there as it is. Any other request is refused without being sent,
// also one to another loopback port: a local port can be a tunnel to a real workspace.
func (b *externalBackend) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	switch {
	case strings.EqualFold(req.URL.Host, b.workspaceHost):
		out.URL.Scheme = b.fake.Scheme
		out.URL.Host = b.fake.Host
		out.Host = req.URL.Host
	case req.URL.Scheme == b.fake.Scheme && strings.EqualFold(req.URL.Host, b.fake.Host):
	default:
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, fmt.Errorf("the fake workspace does not answer requests to %s", req.URL.Host)
	}

	for _, h := range credentialHeaders {
		out.Header.Del(h)
	}
	out.Header.Set("Authorization", "Bearer "+DummyToken)

	resp, err := b.transport.RoundTrip(out)
	if err != nil {
		return nil, err
	}
	resp.Request = req
	return resp, nil
}

// Close releases the connections. The fake keeps its own state, so nothing is saved.
func (b *externalBackend) Close(ctx context.Context) error {
	b.transport.CloseIdleConnections()
	return nil
}
