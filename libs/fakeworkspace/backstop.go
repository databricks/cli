package fakeworkspace

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
)

// ErrConnectionRefused is the error of a connection that the backstop refuses.
var ErrConnectionRefused = errors.New("fake workspace mode: refusing to open a network connection; requests must go through the fake workspace")

// InstallBackstop makes this process fail to open network connections, for clients that do
// not go through a session's transport, until the returned function is called. A session's
// transport opens none, so nothing that goes through a session is affected.
//
// It replaces http.DefaultTransport with a transport that refuses every connection and uses no
// proxy, which catches http.DefaultClient, http.Get and clones of http.DefaultTransport made
// later. It replaces net.DefaultResolver with one that refuses to reach a DNS server, which
// makes every dial by host name fail, whatever transport or dialer makes it.
//
// It does not catch: a name the hosts file answers, as the resolver still reads it; a dial to a
// literal IP address through a transport or dialer of its own, which includes a proxy given as
// an IP address in HTTPS_PROXY, such as a local egress proxy, which then resolves the real host
// itself; or a child process, which keeps its network access. On Windows Go may resolve names
// without net.DefaultResolver, and on macOS the resolver is unverified. The constructors of
// real clients in cmd/root refuse in fake workspace mode, which covers the proxy case for them.
func InstallBackstop() (restore func()) {
	prevTransport := http.DefaultTransport
	prevResolver := net.DefaultResolver

	var t *http.Transport
	if base, ok := prevTransport.(*http.Transport); ok {
		t = base.Clone()
	} else {
		t = &http.Transport{}
	}
	t.Proxy = nil
	t.DialContext = refuseDial
	t.DialTLSContext = refuseDial
	http.DefaultTransport = t

	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: refuseDial}

	return func() {
		http.DefaultTransport = prevTransport
		net.DefaultResolver = prevResolver
	}
}

func refuseDial(_ context.Context, network, address string) (net.Conn, error) {
	return nil, fmt.Errorf("%w (%s %s)", ErrConnectionRefused, network, address)
}
