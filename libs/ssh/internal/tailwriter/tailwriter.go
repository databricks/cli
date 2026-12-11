package tailwriter

// Writer retains the last MaxBytes written to it, so we can inspect an external command's
// recent output without buffering an unbounded amount.
type Writer struct {
	MaxBytes int
	buf      []byte
}

func (w *Writer) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if len(w.buf) > w.MaxBytes {
		w.buf = w.buf[len(w.buf)-w.MaxBytes:]
	}
	return len(p), nil
}

func (w *Writer) String() string {
	return string(w.buf)
}
