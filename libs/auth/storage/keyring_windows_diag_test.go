//go:build windows

package storage

// TEMPORARY diagnostic for go/cli/dashboard/error/3839. Not for merge.

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/zalando/go-keyring"
	"golang.org/x/sys/windows"
)

func diagPresent(backend keyringBackend, key string) []string {
	var present []string
	for _, account := range itemsOf(key, maxTestParts) {
		_, err := backend.Get(keyringServiceName, account)
		if errors.Is(err, keyring.ErrNotFound) {
			continue
		}
		if err != nil {
			present = append(present, account+"(err:"+err.Error()+")")
			continue
		}
		present = append(present, strings.TrimPrefix(account, key))
	}
	return present
}

func diagLater(backend keyringBackend, key string) string {
	var b strings.Builder
	for _, d := range []time.Duration{time.Millisecond, 10 * time.Millisecond, 100 * time.Millisecond, time.Second} {
		time.Sleep(d)
		fmt.Fprintf(&b, " after+%s:%v", d, diagPresent(backend, key))
	}
	return b.String()
}

func diagRun(t *testing.T, name string, iterations int, stress bool, manual bool) {
	backend := zalandoBackend{}
	c := newTestStore(backend)
	var stop atomic.Bool
	defer stop.Store(true)
	var sink atomic.Pointer[uint16]
	if stress {
		go func() {
			for !stop.Load() {
				for i := range 3 {
					p, _ := windows.UTF16PtrFromString(keyringServiceName + ":" + keyringProbeAccountPrefix + uuid.New().String() + AccessTokenPartMarker + fmt.Sprint(i))
					sink.Store(p)
				}
				runtime.GC()
			}
		}()
	}

	anomalies := 0
	for it := range iterations {
		key := keyringProbeAccountPrefix + uuid.New().String()
		if err := c.Put(key, Entry{Token: testToken(5000)}); err != nil {
			t.Errorf("%s it=%d put: %v", name, it, err)
			continue
		}
		before := diagPresent(backend, key)
		var trace []string
		if manual {
			for _, account := range []string{key, accessTokenPartKey(key, 2), accessTokenPartKey(key, 1), accessTokenPartKey(key, 0)} {
				start := time.Now()
				err := backend.Delete(keyringServiceName, account)
				el := time.Since(start)
				_, gerr := backend.Get(keyringServiceName, account)
				trace = append(trace, fmt.Sprintf("del(%s)=%v [%s] get=%v present=%v", strings.TrimPrefix(account, key), err, el, gerr, diagPresent(backend, key)))
			}
		} else {
			err := c.Delete(key)
			trace = append(trace, fmt.Sprintf("store.Delete=%v", err))
		}
		after := diagPresent(backend, key)
		if len(after) > 0 {
			anomalies++
			t.Errorf("%s it=%d before=%v trace=%v after=%v%s", name, it, before, trace, after, diagLater(backend, key))
		}
		for _, account := range itemsOf(key, maxTestParts) {
			_ = backend.Delete(keyringServiceName, account)
		}
	}
	t.Logf("%s: %d anomalies in %d iterations", name, anomalies, iterations)
}

func TestDiagWindowsKeyringDelete(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("CI only")
	}
	diagRun(t, "store", 300, false, false)
	diagRun(t, "manual", 300, false, true)
	diagRun(t, "store+gcstress", 300, true, false)
	diagRun(t, "manual+gcstress", 300, true, true)
}
