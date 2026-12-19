package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strconv"
	"time"

	"github.com/databricks/cli/libs/cache/v2/internal/typefp"
	"github.com/databricks/cli/libs/log"
)

// Spec describes a family of cache entries.
type Spec struct {
	// Component names the feature owning the entries: 1 to 64 characters
	// from [a-z0-9_-], starting with a letter or digit.
	Component string
	// TTL bounds how long an entry is served after it was written. Reads use
	// the current TTL, so lowering it takes effect immediately.
	TTL time.Duration
	// Version is an optional schema version. Changing it invalidates all
	// entries of the spec and opts opaque interface types out of per-release
	// isolation.
	Version string
}

func prepareKey[T any](ctx context.Context, s *Store, spec Spec, key CacheKey) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := validateComponent(spec.Component); err != nil {
		return "", err
	}
	if spec.TTL <= 0 {
		return "", errors.New("cache: TTL must be positive")
	}
	if len(key.parts) == 0 {
		return "", errors.New("cache: invalid key")
	}
	fp := typefp.Of(reflect.TypeFor[T]())
	if fp.Err != nil {
		return "", fp.Err
	}
	return deriveKey(strconv.Itoa(formatVersion), spec.Component, fp.Hash, spec.Version, s.cfg.releaseID, fp.Opaque, key), nil
}

// Get returns the cached value for key and whether it was found. It never
// computes, never creates directories, and never deletes the looked-up entry
// inline (opportunistic sweeping may update .sweep and remove expired or
// corrupt entries).
func Get[T any](ctx context.Context, s *Store, spec Spec, key CacheKey) (T, bool) {
	var zero T
	if !s.enabled {
		return zero, false
	}
	key64, err := prepareKey[T](ctx, s, spec, key)
	if err != nil {
		if ctx.Err() == nil && len(key.parts) > 0 {
			log.Debugf(ctx, "[Local Cache] lookup skipped: %v", err)
		}
		return zero, false
	}
	root, ok := s.openRoot(ctx, false)
	if !ok {
		return zero, false
	}
	defer root.Close()
	v, ok := lookupByKey[T](ctx, s, root, spec, key64)
	s.maybeSweep(ctx, root)
	return v, ok
}

// GetOrCompute returns the cached value for key or calls compute and stores its
// result. Compute errors are returned and never cached; store errors are logged
// and ignored. If ctx is already canceled, compute is not called.
func GetOrCompute[T any](ctx context.Context, s *Store, spec Spec, key CacheKey, compute func(context.Context) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if !s.enabled {
		return compute(ctx)
	}

	key64, keyErr := prepareKey[T](ctx, s, spec, key)
	if keyErr == nil {
		log.Debugf(ctx, "[Local Cache] using cache key: %s", key64)
		v, ok := lookupAndSweep[T](ctx, s, spec, key64)
		if ok {
			s.emit(Event{Component: spec.Component, Outcome: OutcomeHit})
			log.Debugf(ctx, "[Local Cache] cache hit")
			return v, nil
		}
	}
	log.Debugf(ctx, "[Local Cache] cache miss, computing")

	start := time.Now()
	value, err := compute(ctx)
	if err != nil {
		s.emit(Event{Component: spec.Component, Outcome: OutcomeComputeError})
		return zero, err
	}
	s.emit(Event{Component: spec.Component, Outcome: OutcomeMiss, ComputeDuration: time.Since(start)})

	if keyErr != nil {
		log.Debugf(ctx, "[Local Cache] failed to store computed result: %v", keyErr)
		return value, nil
	}
	if err := putByKey(ctx, s, spec, key64, value, false); err != nil {
		log.Debugf(ctx, "[Local Cache] failed to store computed result: %v", err)
	} else {
		log.Debugf(ctx, "[Local Cache] computed and stored result")
	}
	return value, nil
}

// Put stores value under key for spec.TTL. It is best-effort.
func Put[T any](ctx context.Context, s *Store, spec Spec, key CacheKey, value T) {
	if !s.enabled {
		return
	}
	key64, err := prepareKey[T](ctx, s, spec, key)
	if err != nil {
		log.Debugf(ctx, "[Local Cache] put failed: %v", err)
		return
	}
	if err := putByKey(ctx, s, spec, key64, value, true); err != nil {
		log.Debugf(ctx, "[Local Cache] put failed: %v", err)
	}
}

// lookupAndSweep looks up key64 and sweeps on one root, without creating the
// store.
func lookupAndSweep[T any](ctx context.Context, s *Store, spec Spec, key64 string) (T, bool) {
	root, ok := s.openRoot(ctx, false)
	if !ok {
		var zero T
		return zero, false
	}
	defer root.Close()
	v, ok := lookupByKey[T](ctx, s, root, spec, key64)
	s.maybeSweep(ctx, root)
	return v, ok
}

func lookupByKey[T any](ctx context.Context, s *Store, root *os.Root, spec Spec, key64 string) (T, bool) {
	var zero T
	err := checkFormatDir(root)
	var data []byte
	if err == nil {
		data, err = readRegularBounded(root, entryRel(key64), s.cfg.maxReadBytes)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Debugf(ctx, "[Local Cache] lookup failed: %v", err)
		}
		return zero, false
	}

	env, ok := parseEnvelope(data)
	if !ok || env.Component != spec.Component || !checkFresh(env.CreatedAt, env.ExpiresAt, s.cfg.now(), spec.TTL, s.cfg.maxClockSkew) {
		return zero, false
	}
	var v T
	if err := json.Unmarshal(env.Payload, &v); err != nil {
		log.Debugf(ctx, "[Local Cache] lookup failed to decode payload: %v", err)
		return zero, false
	}
	return v, true
}

// putByKey writes value under key64, creating the store if needed, and sweeps
// on the same root when sweep is set. Encoding happens before the store is
// opened, so a value that can't be stored creates nothing.
func putByKey[T any](ctx context.Context, s *Store, spec Spec, key64 string, value T, sweep bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Marshal through a pointer so pointer-receiver MarshalJSON methods run.
	payload, err := json.Marshal(&value)
	if err != nil {
		return err
	}
	now := s.cfg.now()
	data, err := encodeEnvelope(spec.Component, now, now.Add(spec.TTL), payload)
	if err != nil {
		return err
	}
	if int64(len(data)) > s.cfg.maxReadBytes {
		return fmt.Errorf("%w: entry is %d bytes", errTooLarge, len(data))
	}
	root, ok := s.openRoot(ctx, true)
	if !ok {
		return errors.New("cache: store unavailable")
	}
	defer root.Close()
	err = writeFormatFileAtomic(root, entryRel(key64), key64, data, true)
	if sweep {
		s.maybeSweep(ctx, root)
	}
	return err
}
