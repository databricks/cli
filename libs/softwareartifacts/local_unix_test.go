//go:build unix

package softwareartifacts

import (
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/process"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPushRemovesTheExportFileWhenTheTerminalCloses(t *testing.T) {
	if !slices.Contains(process.InterruptSignals(), os.Signal(syscall.SIGHUP)) {
		t.Skip("the test process ignores SIGHUP, as under nohup")
	}
	isolateHome(t)
	tempDir := isolateTempDir(t)
	img, err := random.Image(1024, 1)
	require.NoError(t, err)
	// The test also catches SIGHUP, so that a push that does not catch it fails the test and does not end the process.
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, syscall.SIGHUP)
	defer signal.Stop(caught)
	export := &hangupExport{dir: tempDir}

	_, err = push(cmdio.MockDiscard(t.Context()), parseReference(t, localSource), localNames(), destination{host: "dar.invalid", tokens: staticTokens(darToken)}, &localStore{client: &fakeDocker{image: img, export: export}}, progressInterval)

	assert.EqualError(t, err, "export "+localSource+" from the local Docker image store: hangup signal received")
	assert.Equal(t, 1, export.files)
	assert.Empty(t, exportFiles(t, tempDir))
}

// hangupExport sends SIGHUP to the test process at its first read, as a terminal that closes does, and then gives
// no bytes. Its read fails after 10 seconds.
type hangupExport struct {
	dir      string
	files    int
	deadline time.Time
}

func (e *hangupExport) Read([]byte) (int, error) {
	if e.deadline.IsZero() {
		files, err := filepath.Glob(filepath.Join(e.dir, exportFilePattern))
		if err != nil {
			return 0, err
		}
		e.files = len(files)
		e.deadline = time.Now().Add(10 * time.Second)
		if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
			return 0, err
		}
	}
	if time.Now().After(e.deadline) {
		return 0, errors.New("the push did not stop on SIGHUP")
	}
	time.Sleep(time.Millisecond)
	return 0, nil
}
