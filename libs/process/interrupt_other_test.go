//go:build !unix

package process

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInterruptExitCode(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		err := &InterruptError{Signal: sig}
		assert.Equal(t, 130, err.ExitCode())
	}
}
