//go:build windows

package ptyterm

import (
	"context"
	"os"
)

// Start is not implemented on Windows until the ConPTY phase. It returns
// ErrUnsupported so that the package compiles and its callers fail clearly.
func Start(ctx context.Context, argv []string, opts Options) (*Session, error) {
	return nil, ErrUnsupported
}

// Signal is not implemented on Windows; no Session can exist there yet.
func (s *Session) Signal(sig os.Signal) error {
	return ErrUnsupported
}

// Kill is not implemented on Windows; no Session can exist there yet.
func (s *Session) Kill() error {
	return ErrUnsupported
}

// Close is not implemented on Windows; no Session can exist there yet.
func (s *Session) Close() error {
	return ErrUnsupported
}
