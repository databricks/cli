package aircmd

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsTransientCloneFailure(t *testing.T) {
	for message, want := range map[string]bool{
		"fatal: unable to access 'https://host/repo/': Could not resolve host: host":                    true,
		"fatal: unable to access 'https://host/repo/': Failed to connect to host: Connection timed out": true,
		"fatal: unable to access 'https://host/repo/': Failed to connect to host: Connection refused":   true,
		"fatal: Remote branch mian not found in upstream origin":                                        false,
		"fatal: repository 'https://host/repo/tree/main/dir/' not found":                                false,
		`exec: "git": executable file not found in $PATH`:                                               false,
	} {
		assert.Equal(t, want, isTransientCloneFailure(errors.New(message)), message)
	}
}
