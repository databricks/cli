package dstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// WALStore holds the write-ahead logs of deployment states and their side files, keyed by path.
// The file store is the default; tests inject a MemoryWALStore with WithWALStore so a run's WAL
// never touches the disk.
type WALStore interface {
	// Exists reports whether there is a file at path.
	Exists(path string) (bool, error)
	// Create creates the file at path for appending, failing if it already exists. Its errors are
	// ready to be shown. The file store also creates the parent directory; the state file save
	// creates it again, so nothing relies on it.
	Create(path string) (io.WriteCloser, error)
	// Open opens the file at path for reading.
	Open(path string) (io.ReadCloser, error)
	// WriteFile writes data to path, replacing what was there.
	WriteFile(path string, data []byte) error
	// Remove removes the file at path.
	Remove(path string) error
}

type walStoreKey struct{}

// WithWALStore makes the deployment states opened with the returned context keep their WAL in
// store.
func WithWALStore(ctx context.Context, store WALStore) context.Context {
	return context.WithValue(ctx, walStoreKey{}, store)
}

// WALStoreFromContext returns the store WithWALStore put on ctx, or the file store.
func WALStoreFromContext(ctx context.Context) WALStore {
	if store, ok := ctx.Value(walStoreKey{}).(WALStore); ok {
		return store
	}
	return fileWALStore{}
}

// WALExists reports whether the state at statePath has a WAL in the store on ctx. An error
// checking for it counts as no WAL.
func WALExists(ctx context.Context, statePath string) bool {
	exists, err := WALStoreFromContext(ctx).Exists(statePath + walSuffix)
	return exists && err == nil
}

// RemoveWAL removes the WAL of the state at statePath, if there is one, from the store on ctx.
func RemoveWAL(ctx context.Context, statePath string) {
	_ = WALStoreFromContext(ctx).Remove(statePath + walSuffix)
}

// fileWALStore keeps the WAL in a file next to the state file.
type fileWALStore struct{}

func (fileWALStore) Exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (fileWALStore) Create(path string) (io.WriteCloser, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("failed to create state directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("failed to open WAL file %s: %w", path, err)
	}
	return f, nil
}

func (fileWALStore) Open(path string) (io.ReadCloser, error) {
	return os.Open(path)
}

func (fileWALStore) WriteFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}

func (fileWALStore) Remove(path string) error {
	return os.Remove(path)
}

// MemoryWALStore keeps WALs in memory. It is safe for concurrent use.
type MemoryWALStore struct {
	mu    sync.Mutex
	files map[string]*bytes.Buffer
}

func NewMemoryWALStore() *MemoryWALStore {
	return &MemoryWALStore{files: map[string]*bytes.Buffer{}}
}

func (s *MemoryWALStore) Exists(path string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.files[path]
	return ok, nil
}

func (s *MemoryWALStore) Create(path string) (io.WriteCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.files[path]; ok {
		return nil, fmt.Errorf("failed to open WAL file %s: %w", path, &fs.PathError{Op: "open", Path: path, Err: fs.ErrExist})
	}
	buf := &bytes.Buffer{}
	s.files[path] = buf
	return &memoryWALWriter{store: s, buf: buf}, nil
}

func (s *MemoryWALStore) Open(path string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	buf, ok := s.files[path]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	// A copy, so appends made while it is read don't reach the reader.
	return io.NopCloser(bytes.NewReader(bytes.Clone(buf.Bytes()))), nil
}

func (s *MemoryWALStore) WriteFile(path string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[path] = bytes.NewBuffer(bytes.Clone(data))
	return nil
}

func (s *MemoryWALStore) Remove(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.files[path]; !ok {
		return &fs.PathError{Op: "remove", Path: path, Err: fs.ErrNotExist}
	}
	delete(s.files, path)
	return nil
}

// memoryWALWriter appends to a file of a MemoryWALStore. Like an open file that was unlinked, it
// keeps writing to its buffer after the path is removed.
type memoryWALWriter struct {
	store  *MemoryWALStore
	buf    *bytes.Buffer
	closed bool
}

func (w *memoryWALWriter) Write(p []byte) (int, error) {
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	return w.buf.Write(p)
}

func (w *memoryWALWriter) Close() error {
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	if w.closed {
		return os.ErrClosed
	}
	w.closed = true
	return nil
}
