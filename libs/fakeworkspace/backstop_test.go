package fakeworkspace

import (
	"net"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackstopRefusesConnections(t *testing.T) {
	prevTransport := http.DefaultTransport
	prevResolver := net.DefaultResolver
	restore := InstallBackstop()
	t.Cleanup(restore)

	// The default client.
	_, err := http.Get("https://my-workspace.test/api/2.0/preview/scim/v2/Me")
	assert.ErrorIs(t, err, ErrConnectionRefused)

	// A clone of the default transport, as libs/filer makes one.
	clone := http.DefaultTransport.(*http.Transport).Clone()
	_, err = (&http.Client{Transport: clone}).Get("https://my-workspace.test/")
	assert.ErrorIs(t, err, ErrConnectionRefused)

	// An IP address through the default transport.
	_, err = http.Get("http://127.0.0.1:1/")
	assert.ErrorIs(t, err, ErrConnectionRefused)

	// A transport of its own, by host name: the name cannot be resolved. net.DNSError keeps
	// only the text of the error.
	own := &http.Transport{DialContext: (&net.Dialer{}).DialContext}
	_, err = (&http.Client{Transport: own}).Get("https://my-workspace.example.com/")
	assert.ErrorContains(t, err, ErrConnectionRefused.Error())

	// A dialer of its own, by host name.
	_, err = net.Dial("tcp", "my-workspace.example.com:443")
	assert.ErrorContains(t, err, ErrConnectionRefused.Error())

	restore()
	assert.Same(t, prevTransport, http.DefaultTransport)
	assert.Same(t, prevResolver, net.DefaultResolver)
}

func TestBackstopKeepsTransportType(t *testing.T) {
	t.Cleanup(InstallBackstop())

	// Code in the CLI type-asserts the default transport.
	_, ok := http.DefaultTransport.(*http.Transport)
	require.True(t, ok)
}
