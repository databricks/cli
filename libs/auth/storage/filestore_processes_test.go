package storage

import (
	"bufio"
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

// Two CLI processes that save tokens at the same time, such as parallel CI
// steps that share a home directory, both use one token-cache.json.
func TestFileStorePutFromTwoProcesses(t *testing.T) {
	dir := t.TempDir()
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
		if stderrs[i].Len() > 0 {
			t.Logf("helper %s failed to save some keys:\n%s", prefixes[i], stderrs[i])
		}
		scanner := bufio.NewScanner(stdouts[i])
		// The test framework prints its own lines, such as PASS, after the keys.
		for scanner.Scan() {
			if line := strings.TrimSpace(scanner.Text()); strings.HasPrefix(line, prefixes[i]) {
				saved = append(saved, line)
			}
		}
	}
	require.NotEmpty(t, saved)

	store, err := NewFileStore(t.Context(), WithFileLocation(file))
	require.NoError(t, err)
	var lost []string
	for _, key := range saved {
		if _, err := store.Lookup(key); err != nil {
			lost = append(lost, key)
		}
	}
	t.Logf("%d of %d saved keys are missing from the file", len(lost), len(saved))

	// Badness: Put only holds an in-process mutex around its read-modify-write
	// of the whole file, so when both processes read the file before either
	// writes it, the later write drops the key the other one saved. Expected:
	// every key whose Put succeeded is still in the file, so this should be
	// assert.Empty. (https://github.com/databricks/cli/issues/9483, OSS-801)
	assert.NotEmpty(t, lost)
}
