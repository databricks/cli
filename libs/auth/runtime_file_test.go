package auth

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

// stalledRead stands in for a read from a stalled workspace filesystem: it
// returns data only once release is closed, and reports each read it starts.
type stalledRead struct {
	started chan struct{}
	release chan struct{}
	data    []byte
}

func newStalledRead(t *testing.T, data string) *stalledRead {
	s := &stalledRead{started: make(chan struct{}, 10), release: make(chan struct{}), data: []byte(data)}
	// Unblock the reader goroutines so the test leaves none behind.
	t.Cleanup(func() { s.unblock() })
	return s
}

func (s *stalledRead) readFile(string) ([]byte, error) {
	s.started <- struct{}{}
	<-s.release
	return s.data, nil
}

func (s *stalledRead) unblock() {
	select {
	case <-s.release:
	default:
		close(s.release)
	}
}

func (s *stalledRead) file() *runtimeFile {
	return &runtimeFile{path: "token", readFile: s.readFile}
}

// A stalled workspace filesystem must not hold a request past its deadline.
func TestRuntimeFile_StalledRead(t *testing.T) {
	stalled := newStalledRead(t, runtimeTestToken)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	_, err := readRuntimeToken(ctx, stalled.file())

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("readRuntimeToken() = %v, want %v", err, context.DeadlineExceeded)
	}
}

// Requests that overlap a stalled read share it rather than start their own,
// and each stops at its own deadline.
func TestRuntimeFile_OverlappingReadsShareOne(t *testing.T) {
	stalled := newStalledRead(t, runtimeTestToken)
	file := stalled.file()
	type result struct {
		data []byte
		err  error
	}
	firstDone := make(chan result, 1)
	go func() {
		data, err := file.read(t.Context())
		firstDone <- result{data, err}
	}()
	select {
	case <-stalled.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the first read did not start")
	}
	second, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := file.read(second); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("second read() = %v, want %v", err, context.DeadlineExceeded)
	}

	stalled.unblock()

	select {
	case r := <-firstDone:
		if r.err != nil || string(r.data) != runtimeTestToken {
			t.Errorf("first read() = %q, %v; want %q", r.data, r.err, runtimeTestToken)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first read did not return after the release")
	}
	select {
	case <-stalled.started:
		t.Error("the second read started its own read of the file")
	default:
	}
}

// A credentials chain's dry run sends a request without a deadline while Config
// holds its auth lock, so a stalled read must still give up.
func TestRuntimeTokenHeader_RequestWithoutDeadline(t *testing.T) {
	stalled := newStalledRead(t, runtimeTestToken)
	cp := runtimeTokenHeader(stalled.file(), 100*time.Millisecond)

	err := cp.SetHeaders(&http.Request{Header: http.Header{}})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("SetHeaders() = %v, want %v", err, context.DeadlineExceeded)
	}
}
