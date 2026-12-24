package testserver

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	mathrand "math/rand/v2"
	"sync"
	"time"
	"uuid"
)

// idSource is where a workspace gets the ids, timestamps and random bytes it mints. The default,
// wallIDs, reads the wall clock and crypto/rand. A recorded workspace uses seededIDs, so that the
// same requests in the same order mint the same values and a replay rebuilds the same state.
type idSource interface {
	nowNano() int64
	nowMilli() int64
	nextTreenodeID() int64
	io.Reader
}

type wallIDs struct{}

func (wallIDs) nowNano() int64        { return nowNano() }
func (wallIDs) nowMilli() int64       { return nowMilli() }
func (wallIDs) nextTreenodeID() int64 { return nextTreenodeID() }

func (wallIDs) Read(p []byte) (int, error) { return rand.Read(p) }

// seededIDs is a fake clock that starts at seed and advances only when read, plus a random stream
// and a treenode counter of its own. Starting near the wall clock keeps the times the CLI compares
// with its own clock, such as credential expirations, plausible.
type seededIDs struct {
	mu        sync.Mutex
	now       int64
	treenodes int64
	random    *mathrand.ChaCha8
}

func newSeededIDs(seed int64) *seededIDs {
	var key [32]byte
	binary.BigEndian.PutUint64(key[:], uint64(seed))
	return &seededIDs{now: seed, random: mathrand.NewChaCha8(key)}
}

func (c *seededIDs) nowNano() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now += int64(time.Microsecond)
	return c.now
}

// nowMilli moves the clock to the next millisecond, so that it strictly increases like the
// package-level nowMilli and stays ahead of what nowNano returned.
func (c *seededIDs) nowMilli() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = (c.now/int64(time.Millisecond) + 1) * int64(time.Millisecond)
	return c.now / int64(time.Millisecond)
}

func (c *seededIDs) nextTreenodeID() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.treenodes++
	return 4_000_000_000_000_000 + c.treenodes
}

func (c *seededIDs) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.random.Read(p)
}

func (s *FakeWorkspace) nowNano() int64        { return s.ids.nowNano() }
func (s *FakeWorkspace) nowMilli() int64       { return s.ids.nowMilli() }
func (s *FakeWorkspace) nextTreenodeID() int64 { return s.ids.nextTreenodeID() }

// now is the workspace's time.Now.
func (s *FakeWorkspace) now() time.Time {
	return time.Unix(0, s.nowNano())
}

// IDs are prefixed with 7 and padded to avoid matching regex 1[78]\d{14}
func (s *FakeWorkspace) nextID() int64 {
	// offset enough so that it does not match UNIX_TIME_NANO regex
	return s.nowNano() + 7000000000000000000
}

// nextTimestamp returns a strictly-increasing RFC3339 timestamp with nanosecond
// precision. The sub-second component keeps distinct events ordered even within the
// same wall-clock second, which the dashboard publish lifecycle relies on to compare
// a draft's update_time against a published revision's revision_create_time.
func (s *FakeWorkspace) nextTimestamp() string {
	return time.Unix(0, s.nowNano()).UTC().Format(time.RFC3339Nano)
}

func (s *FakeWorkspace) nextUUID() string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[0:8], uint64(s.nextID()))
	binary.BigEndian.PutUint64(b[8:16], uint64(s.nextID()))
	return uuid.UUID(b).String()
}

func (s *FakeWorkspace) nextDashboardID() string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[0:8], uint64(s.nextID()))
	binary.BigEndian.PutUint64(b[8:16], uint64(s.nextID()))
	return fmt.Sprintf("%032x", b)
}

// randomHexID returns 32 random hex characters, the form of dashboard and Genie space ids.
func (s *FakeWorkspace) randomHexID() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(s.ids, b[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%032x", b), nil
}
