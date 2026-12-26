package cache

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/log"
)

type sweepState struct {
	LastRun time.Time `json:"last_run"`
	Cursor  string    `json:"cursor"`
}

// maybeSweep runs one bounded sweep chunk on the root an operation opened, when
// the persisted state says one is due. It caches the next check time in memory
// to avoid rereading .sweep on every call.
func (s *Store) maybeSweep(ctx context.Context, root *os.Root) {
	if ctx.Err() != nil {
		return
	}
	now, interval := s.cfg.now(), s.cfg.sweepInterval

	s.mu.Lock()
	if !s.nextSweepCheck.IsZero() && now.Before(s.nextSweepCheck) && !s.nextSweepCheck.After(now.Add(interval)) {
		s.mu.Unlock()
		return
	}
	s.nextSweepCheck = now.Add(interval)
	s.mu.Unlock()

	state, valid := readSweepState(root)
	// Treat a last_run beyond maxClockSkew in the future as bogus so a fast
	// clock cannot suppress sweeping indefinitely.
	if valid && now.Sub(state.LastRun) < interval && !state.LastRun.After(now.Add(s.cfg.maxClockSkew)) {
		lastRun := state.LastRun
		if lastRun.After(now) {
			lastRun = now // clamp so a slightly ahead peer does not trigger re-reads
		}
		s.mu.Lock()
		s.nextSweepCheck = lastRun.Add(interval)
		s.mu.Unlock()
		return
	}
	s.sweepChunk(ctx, root, state.Cursor)
}

func readSweepState(root *os.Root) (sweepState, bool) {
	data, err := readRegularBounded(root, sweepFileName, maxMetaFileBytes)
	if err != nil {
		return sweepState{}, false
	}
	var st sweepState
	if err := json.Unmarshal(data, &st); err != nil || st.LastRun.IsZero() {
		return sweepState{}, false
	}
	return st, true
}

func (s *Store) sweepChunk(ctx context.Context, root *os.Root, cursor string) {
	now := s.cfg.now()
	if err := checkFormatDir(root); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Debugf(ctx, "[Local Cache] sweep skipped: %v", err)
		}
		return
	}
	names, err := listDir(root, formatDirName)
	if err != nil {
		log.Debugf(ctx, "[Local Cache] sweep failed to list entries: %v", err)
		return
	}
	slices.Sort(names)

	start := 0
	if cursor != "" {
		start, _ = slices.BinarySearch(names, cursor)
		if start < len(names) && names[start] == cursor {
			start++
		}
		if start >= len(names) {
			start = 0
		}
	}
	end := min(start+s.cfg.maxSweepEntries, len(names))

	last, interrupted := cursor, false
	for _, name := range names[start:end] {
		if ctx.Err() != nil {
			interrupted = true
			break
		}
		s.sweepEntry(root, name, now)
		last = name
	}

	next := sweepState{LastRun: now.UTC().Round(0)}
	if end < len(names) || interrupted {
		next.Cursor = last
	}
	if data, err := json.Marshal(next); err == nil {
		// Never recreate v1/: a concurrent RemoveAll may have removed it, and a
		// Get-triggered sweep must not create directories.
		if err := writeFormatFileAtomic(root, sweepFileName, "sweep", data, false); err != nil {
			log.Debugf(ctx, "[Local Cache] sweep failed to persist state: %v", err)
		}
	}
}

// sweepEntry removes expired/corrupt entries and aged temp files from v1/.
// A fresh entry renamed over name between inspection and unlink may be lost
// (one cache miss, never a wrong value).
func (s *Store) sweepEntry(root *os.Root, name string, now time.Time) {
	rel := filepath.Join(formatDirName, name)
	info, err := root.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	switch {
	case strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp"):
		if now.Sub(info.ModTime()) >= s.cfg.tempGrace {
			_ = root.Remove(rel)
		}
	case strings.HasSuffix(name, ".json"):
		if info.Size() > s.cfg.maxReadBytes {
			_ = root.Remove(rel)
			return
		}
		data, err := readRegularBounded(root, rel, s.cfg.maxReadBytes)
		if err != nil {
			return // likely replaced concurrently; revisit next pass
		}
		env, ok := parseEnvelope(data)
		if !ok || !now.Before(env.ExpiresAt) || env.CreatedAt.After(now.Add(s.cfg.maxSweepSkew)) {
			_ = root.Remove(rel)
		}
	}
}
