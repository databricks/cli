package hostmetadata

import (
	"net"
	"net/url"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A reset can't be reproduced reliably with a real server: on Unix the SDK
// retries it until RetryTimeout, so the test would depend on where the
// deadline lands. Check the errno the OS reports instead.
func TestIsConnectionDropped_Errnos(t *testing.T) {
	for _, errno := range connectionDroppedErrnos {
		err := &url.Error{Op: "Get", URL: "https://example.test", Err: &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", errno)}}
		assert.True(t, isConnectionDropped(err), "errno %d", uintptr(errno))
	}
}
