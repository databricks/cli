// Package cache is a best-effort local disk cache for CLI features. Entries
// live in a product-named directory under the base directory, are scoped by
// component, key, and a structural fingerprint of the cached Go type, and
// expire based on timestamps stored in each entry. See README.md for
// the on-disk format and invariants.
package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
)

const (
	envEnabled = "DATABRICKS_CACHE_ENABLED"
	envDir     = "DATABRICKS_CACHE_DIR"

	// storeDirName is a product-specific directory under the base directory so
	// it does not collide with other files the CLI keeps there. The base
	// directory is still owned by the CLI: `databricks cache clear` removes it
	// entirely.
	storeDirName  = "databricks-cli-cache"
	sweepFileName = ".sweep"
	formatDirName = "v1"
	formatVersion = 1

	maxMetaFileBytes = 4 << 10
)

var (
	errSymlink          = errors.New("cache: refusing to use a symbolic link")
	errInvalidComponent = errors.New("cache: invalid component name")
	errNotRegular       = errors.New("cache: not a regular file")
	errTooLarge         = errors.New("cache: size limit exceeded")
	errChanged          = errors.New("cache: file changed while opening")
)

// warnedStoreDirs records store directories already reported as unusable at
// warning level, so a misconfigured DATABRICKS_CACHE_DIR warns once per
// process rather than once per Store.
var warnedStoreDirs sync.Map // map[string]struct{}

// Outcome is the result of a GetOrCompute call.
type Outcome int

const (
	// OutcomeHit reports that GetOrCompute served a fresh cached value.
	OutcomeHit Outcome = iota + 1 // zero is not a valid Outcome
	// OutcomeMiss reports that GetOrCompute missed and computed a value.
	OutcomeMiss
	// OutcomeComputeError reports that GetOrCompute missed and compute failed.
	OutcomeComputeError
)

// Event describes one GetOrCompute call on an enabled store that got past the
// up-front context check.
type Event struct {
	Component string
	Outcome   Outcome
	// ComputeDuration is the wall-clock duration of compute on OutcomeMiss.
	ComputeDuration time.Duration
}

type config struct {
	baseDir         string
	now             func() time.Time
	observe         func(Event)
	releaseID       string
	maxClockSkew    time.Duration
	maxSweepSkew    time.Duration
	sweepInterval   time.Duration
	tempGrace       time.Duration
	maxSweepEntries int
	maxReadBytes    int64
}

func newConfig(opts []Option) config {
	c := config{
		now:             time.Now,
		releaseID:       build.GetInfo().GetSanitizedVersion(),
		maxClockSkew:    5 * time.Minute,
		maxSweepSkew:    24 * time.Hour,
		sweepInterval:   time.Hour,
		tempGrace:       10 * time.Minute,
		maxSweepEntries: 256,
		maxReadBytes:    16 << 20,
	}
	for _, opt := range opts {
		opt(&c)
	}
	return c
}

// Option configures Open.
type Option func(*config)

// WithBaseDir sets the base directory, taking precedence over DATABRICKS_CACHE_DIR.
func WithBaseDir(dir string) Option { return func(c *config) { c.baseDir = dir } }

// WithObserver registers a callback that receives one Event per GetOrCompute
// call on an enabled store, except when ctx is already canceled. It runs
// synchronously on the caller's goroutine, possibly concurrently when the Store
// is shared, and on a miss before the computed value is written. A nil callback
// is ignored.
func WithObserver(fn func(Event)) Option {
	return func(c *config) {
		if fn != nil {
			c.observe = fn
		}
	}
}

func (s *Store) emit(ev Event) {
	if s.cfg.observe != nil {
		s.cfg.observe(ev)
	}
}

// Store is a handle to the on-disk cache. It is safe for concurrent use.
// Operations fail open and degrade to misses on disk errors.
type Store struct {
	cfg                config
	enabled            bool
	storeDir           string
	userConfiguredRoot bool

	mu             sync.Mutex
	initFailed     bool
	nextSweepCheck time.Time
}

// Open returns a Store configured from opts and the environment without
// touching the cache directory; the store directory is opened or created on
// first use.
func Open(ctx context.Context, opts ...Option) *Store {
	cfg := newConfig(opts)
	s := &Store{cfg: cfg, enabled: true}
	if enabled, ok := env.GetBool(ctx, envEnabled); ok && !enabled {
		s.enabled = false
	}
	base, userConfigured, err := resolveBaseDir(ctx, cfg)
	if err != nil {
		if s.enabled {
			log.Debugf(ctx, "[Local Cache] disabled: %v", err)
		}
		s.enabled = false
		return s
	}
	s.storeDir = filepath.Join(base, storeDirName)
	s.userConfiguredRoot = userConfigured
	return s
}

// BaseDir returns the absolute base directory without creating it.
func BaseDir(ctx context.Context) (string, error) {
	dir, _, err := resolveBaseDir(ctx, config{})
	return dir, err
}

func resolveBaseDir(ctx context.Context, cfg config) (string, bool, error) {
	dir := cfg.baseDir
	if dir == "" {
		dir = env.Get(ctx, envDir)
	}
	userConfigured := dir != ""
	if !userConfigured {
		ucd, err := os.UserCacheDir()
		if err != nil {
			return "", false, fmt.Errorf("cannot resolve user cache directory: %w", err)
		}
		dir = filepath.Join(ucd, "databricks")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false, fmt.Errorf("cannot resolve cache directory %s: %w", filepath.ToSlash(dir), err)
	}
	return abs, userConfigured, nil
}

// openRoot opens the confined store root for one operation; the caller closes
// it. Holding no handle between operations matters on Windows, where an open
// directory handle makes `databricks cache clear` fail for every other process.
// When create is false, a missing directory returns (nil, false) without
// creating it.
func (s *Store) openRoot(ctx context.Context, create bool) (*os.Root, bool) {
	if !s.enabled {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initFailed {
		return nil, false
	}
	root, err := openStoreRoot(s.storeDir, create)
	if isTransientOpenErr(err) {
		return nil, false
	}
	if err != nil {
		s.initFailed = true
		if s.userConfiguredRoot && !alreadyWarned(s.storeDir) {
			log.Warnf(ctx, "[Local Cache] cache disabled: %v", err)
		} else {
			log.Debugf(ctx, "[Local Cache] cache disabled: %v", err)
		}
		return nil, false
	}
	return root, true
}

// isTransientOpenErr reports errors caused by concurrent creation or removal of
// the store directory that must not permanently latch initFailed or log a WARN.
func isTransientOpenErr(err error) bool {
	// Store directory does not exist yet on read, or a concurrent os.RemoveAll
	// removed it between os.MkdirAll and os.OpenRoot (or raced inside MkdirAll).
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	// A concurrent os.RemoveAll + recreate replaced databricks-cli-cache with a
	// new inode between os.Lstat and os.OpenRoot.
	if errors.Is(err, errChanged) {
		return true
	}
	return false
}

func alreadyWarned(storeDir string) bool {
	_, loaded := warnedStoreDirs.LoadOrStore(storeDir, struct{}{})
	return loaded
}

func openStoreRoot(storeDir string, create bool) (*os.Root, error) {
	info, err := os.Lstat(storeDir)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return nil, err
		}
		if err := os.MkdirAll(storeDir, 0o700); err != nil {
			// Classify by the parent's state, not the error code: on Windows,
			// MkdirAll under a regular file fails with ENOTDIR, which Go defines
			// as ERROR_PATH_NOT_FOUND and so reads as a transient ErrNotExist.
			parent := filepath.Dir(storeDir)
			if !parentAllowsMkdir(parent) {
				return nil, fmt.Errorf("%s: parent is not a directory", filepath.ToSlash(parent))
			}
			if errors.Is(err, fs.ErrExist) {
				return nil, fs.ErrNotExist
			}
			return nil, err
		}
		info, err = os.Lstat(storeDir)
	}
	if err != nil {
		return nil, err
	}
	return openRealDirRoot(storeDir, info)
}

// parentAllowsMkdir reports whether an EEXIST from os.MkdirAll is the race of a
// concurrent peer creating and removing the store directory, rather than a
// permanent problem at its parent such as a regular file or a dangling symlink.
// The parent may itself be a symlink to a directory.
func parentAllowsMkdir(parent string) bool {
	if info, err := os.Stat(parent); err == nil {
		return info.IsDir()
	}
	_, err := os.Lstat(parent)
	return errors.Is(err, fs.ErrNotExist)
}

// openRealDirRoot rejects symlinks and non-directories, opens path as an
// os.Root, and re-checks os.SameFile to close any symlink-swap window.
func openRealDirRoot(path string, info fs.FileInfo) (*os.Root, error) {
	if err := checkRealDir(path, info); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	if got, err := root.Stat("."); err != nil || !os.SameFile(info, got) {
		root.Close()
		return nil, fmt.Errorf("%s: %w", filepath.ToSlash(path), errChanged)
	}
	return root, nil
}

func checkRealDir(path string, info fs.FileInfo) error {
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s: %w", filepath.ToSlash(path), errSymlink)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: not a directory", filepath.ToSlash(path))
	}
	return nil
}

func listDir(root *os.Root, rel string) ([]string, error) {
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

// readRegularBounded reads a regular file of at most limit bytes, re-checking
// os.SameFile after Open so an internal symlink swapped in is rejected.
func readRegularBounded(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	if info.Size() > limit {
		return nil, errTooLarge
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil {
		return nil, err
	} else if !os.SameFile(info, opened) {
		return nil, errChanged
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return data, nil
}

func checkFormatDir(root *os.Root) error {
	info, err := root.Lstat(formatDirName)
	if err != nil {
		return err
	}
	return checkRealDir(formatDirName, info)
}

// writeFormatFileAtomic writes data to a unique temp file in v1/ and renames it
// over target, creating v1/ first only if mkdir is set. Cannot reuse
// libs/atomicfile because all store I/O stays inside os.Root.
func writeFormatFileAtomic(root *os.Root, target, tempBase string, data []byte, mkdir bool) error {
	if mkdir {
		if err := root.Mkdir(formatDirName, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	if err := checkFormatDir(root); err != nil {
		return err
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(formatDirName, "."+tempBase+"."+hex.EncodeToString(suffix[:])+".tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = root.Rename(tmp, target)
	}
	if werr != nil {
		_ = root.Remove(tmp)
	}
	return werr
}

func entryRel(key64 string) string { return filepath.Join(formatDirName, key64+".json") }

// validateComponent checks that name matches ^[a-z0-9][a-z0-9_-]{0,63}$.
func validateComponent(name string) error {
	if len(name) == 0 || len(name) > 64 {
		return fmt.Errorf("%w: %q", errInvalidComponent, name)
	}
	for i := range len(name) {
		c := name[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !alnum && (i == 0 || (c != '_' && c != '-')) {
			return fmt.Errorf("%w: %q", errInvalidComponent, name)
		}
	}
	return nil
}
