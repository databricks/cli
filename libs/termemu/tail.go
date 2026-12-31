package termemu

import "sync"

// Tail is an io.Writer that keeps the last n bytes written to it. It never
// fails, so it can be a raw log that a Screen feeds without an error to handle.
// It is safe for concurrent use: the writer and a reader of Bytes may be on
// different goroutines. n must not be negative.
type Tail struct {
	mu  sync.Mutex
	n   int
	buf []byte
}

// NewTail returns a Tail that keeps the last n bytes written.
func NewTail(n int) *Tail {
	return &Tail{n: n}
}

// Write keeps the last n bytes of everything written. It always consumes all of
// p and returns no error.
func (t *Tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(p) >= t.n {
		// The write alone fills the bound, so the bytes kept before it are gone.
		t.buf = append(t.buf[:0], p[len(p)-t.n:]...)
		return len(p), nil
	}
	t.buf = append(t.buf, p...)
	// Shifting in place keeps the buffer at most n bytes plus one write, so it
	// never grows with the output.
	if over := len(t.buf) - t.n; over > 0 {
		t.buf = t.buf[:copy(t.buf, t.buf[over:])]
	}
	return len(p), nil
}

// Bytes returns a copy of the kept bytes, oldest first. It is nil when nothing
// is kept.
func (t *Tail) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}
