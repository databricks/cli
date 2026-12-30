package storage

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// The helper process that TestFileStorePutFromTwoProcesses starts reads its
// arguments from these variables.
const (
	putHelperPrefixEnv = "STORAGE_TEST_PUT_HELPER_PREFIX"
	putHelperFileEnv   = "STORAGE_TEST_PUT_HELPER_FILE"
	putHelperStartEnv  = "STORAGE_TEST_PUT_HELPER_START"
)

// putsPerHelper is large enough that the two helpers' loops overlap for many
// Put calls even when one of them starts a few milliseconds late.
const putsPerHelper = 200

// TestFileStorePutHelper is the helper process of
// TestFileStorePutFromTwoProcesses. It opens the store, creates
// "<start>.<prefix>ready", waits for the start file and then saves
// putsPerHelper keys "<prefix><i>". It prints each key whose Put succeeded on
// stdout and each failed Put on stderr.
func TestFileStorePutHelper(t *testing.T) {
	prefix := os.Getenv(putHelperPrefixEnv)
	if prefix == "" {
		t.Skip("run by TestFileStorePutFromTwoProcesses")
	}
	start := os.Getenv(putHelperStartEnv)
	store, err := NewFileStore(t.Context(), WithFileLocation(os.Getenv(putHelperFileEnv)))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(start+"."+prefix+"ready", nil, ownerReadWrite))
	require.Eventually(t, func() bool {
		_, err := os.Stat(start)
		return err == nil
	}, time.Minute, time.Millisecond)
	for i := range putsPerHelper {
		key := prefix + strconv.Itoa(i)
		if err := store.Put(key, Entry{Token: &oauth2.Token{AccessToken: key}}); err != nil {
			fmt.Fprintf(os.Stderr, "put %s: %v\n", key, err)
			continue
		}
		fmt.Println(key)
	}
}

// TestFileStorePutFromTwoProcesses checks that two CLI processes that save
// tokens into one token-cache.json at the same time, such as parallel CI steps
// that share a home directory, keep each other's tokens: every key whose Put
// succeeded in either process should still be in the file afterwards. See the
// Badness note for what happens today.
func TestFileStorePutFromTwoProcesses(t *testing.T) {
	// The helpers' Put loops overlap only if the OS runs them at the same time,
	// which a loaded runner may not do in one round, so a round that loses no
	// key is retried. Today the first round almost always loses keys.
	const maxRounds = 5
	var lost, failed []string
	for round := range maxRounds {
		roundLost, roundFailed := runPutRound(t, filepath.Join(t.TempDir(), strconv.Itoa(round)))
		lost = append(lost, roundLost...)
		failed = append(failed, roundFailed...)
		if len(roundLost) > 0 {
			break
		}
	}
	t.Logf("%d saved keys are missing from the file", len(lost))
	if len(failed) > 0 {
		t.Logf("%d Put calls failed:\n%s", len(failed), strings.Join(failed, "\n"))
	}

	// Badness: Put only holds an in-process mutex around its read-modify-write
	// of the whole file, so when both processes read the file before either
	// writes it, the later write drops the key the other one saved. On Windows
	// the concurrent rename and read also make some Put calls fail with sharing
	// errors. Expected: every Put succeeds and every saved key is still in the
	// file, so this should assert that lost and failed are both empty.
	// (https://github.com/databricks/cli/issues/9483, OSS-801)
	assert.NotEmpty(t, lost)
}

// runPutRound starts two helper processes that save putsPerHelper keys each
// into a new token-cache.json in dir, starting at the same signal. It returns
// the keys whose Put succeeded but that are missing from the file afterwards,
// and the errors of the Put calls that failed.
func runPutRound(t *testing.T, dir string) (lost, failed []string) {
	require.NoError(t, os.MkdirAll(dir, ownerExecReadWrite))
	file := filepath.Join(dir, "token-cache.json")
	start := filepath.Join(dir, "start")
	_, err := NewFileStore(t.Context(), WithFileLocation(file))
	require.NoError(t, err)

	prefixes := []string{"a-", "b-"}
	helpers := make([]*exec.Cmd, len(prefixes))
	stdouts := make([]*bytes.Buffer, len(prefixes))
	stderrs := make([]*bytes.Buffer, len(prefixes))
	for i, prefix := range prefixes {
		helpers[i] = exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestFileStorePutHelper$")
		helpers[i].Env = append(os.Environ(),
			putHelperPrefixEnv+"="+prefix,
			putHelperFileEnv+"="+file,
			putHelperStartEnv+"="+start,
		)
		stdouts[i] = &bytes.Buffer{}
		stderrs[i] = &bytes.Buffer{}
		helpers[i].Stdout = stdouts[i]
		helpers[i].Stderr = stderrs[i]
		require.NoError(t, helpers[i].Start())
	}

	// Start both loops at once, after both helpers have opened the store.
	require.Eventually(t, func() bool {
		for _, prefix := range prefixes {
			if _, err := os.Stat(start + "." + prefix + "ready"); err != nil {
				return false
			}
		}
		return true
	}, time.Minute, 10*time.Millisecond)
	require.NoError(t, os.WriteFile(start, nil, ownerReadWrite))

	var saved []string
	for i, helper := range helpers {
		require.NoError(t, helper.Wait(), "helper %s printed:\n%s%s", prefixes[i], stdouts[i], stderrs[i])
		// The test framework prints its own lines, such as PASS, after the keys.
		for line := range strings.Lines(stdouts[i].String()) {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, prefixes[i]) {
				saved = append(saved, line)
			}
		}
		for line := range strings.Lines(stderrs[i].String()) {
			if line = strings.TrimSpace(line); line != "" {
				failed = append(failed, line)
			}
		}
	}
	require.NotEmpty(t, saved)

	store, err := NewFileStore(t.Context(), WithFileLocation(file))
	require.NoError(t, err)
	for _, key := range saved {
		if _, err := store.Lookup(key); err != nil {
			lost = append(lost, key)
		}
	}
	return lost, failed
}
