package filer

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dbfsServer serves the DBFS API from the test server's fake workspace. The
// first dropAddBlock add-block calls and the first dropClose close calls find
// their stream handle gone, like the real backend does when it loses a stream.
// The first dupAddBlock add-block calls append their block twice, like an
// add-block that the SDK retries after the backend applied it.
type dbfsServer struct {
	mu           sync.Mutex
	dropAddBlock int
	dropClose    int
	dupAddBlock  int
	creates      []string
	getStatuses  int
	// failGetStatus makes every get-status fail with a 500.
	failGetStatus bool
	// failDelete makes every delete fail with a 500.
	failDelete bool
	// failGetStatusTimes makes the first get-status calls fail, with failGetStatusWith or else 500.
	failGetStatusTimes int
	failGetStatusWith  int
	// failCreateFrom makes the create calls from this one on (1-based) fail with a 500.
	failCreateFrom int
	// onFailedCreate runs when a create fails through failCreateFrom.
	onFailedCreate func()
	// loseAddBlock makes the first add-block calls answer OK without appending, so the file is
	// too short.
	loseAddBlock int
}

// dropHandle closes the request's stream on the fake and then runs handler, which
// fails with the backend's "No such stream with handle" error. Closing commits
// the partial file, so a restarted upload without overwrite would conflict with it.
func dropHandle(req testserver.Request, handler func(testserver.Request) testserver.Response) testserver.Response {
	req.Workspace.DbfsClose(req)
	return handler(req)
}

func newDbfsClientWithServer(t *testing.T, d *dbfsServer) *DbfsClient {
	t.Helper()
	// Don't wait between the size check's attempts.
	t.Setenv(retry.IntervalMsVariable, "1")
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/dbfs/get-status", func(req testserver.Request) any {
		d.mu.Lock()
		d.getStatuses++
		fail := d.failGetStatus || d.failGetStatusTimes > 0
		d.failGetStatusTimes--
		status := cmp.Or(d.failGetStatusWith, 500)
		d.mu.Unlock()
		if fail {
			return testserver.Response{StatusCode: status, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "injected"}}
		}
		return req.Workspace.DbfsGetStatus(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/delete", func(req testserver.Request) any {
		d.mu.Lock()
		fail := d.failDelete
		d.mu.Unlock()
		if fail {
			return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "injected"}}
		}
		return req.Workspace.DbfsDelete(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/mkdirs", func(req testserver.Request) any {
		return req.Workspace.DbfsMkdirs(req)
	})
	server.Handle("GET", "/api/2.0/dbfs/read", func(req testserver.Request) any {
		return req.Workspace.DbfsRead(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/create", func(req testserver.Request) any {
		d.mu.Lock()
		d.creates = append(d.creates, string(req.Body))
		fail := d.failCreateFrom > 0 && len(d.creates) >= d.failCreateFrom
		onFail := d.onFailedCreate
		d.mu.Unlock()
		if fail && onFail != nil {
			onFail()
		}
		if fail {
			return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "injected"}}
		}
		return req.Workspace.DbfsCreate(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/add-block", func(req testserver.Request) any {
		d.mu.Lock()
		drop := d.dropAddBlock > 0
		d.dropAddBlock--
		dup := d.dupAddBlock > 0
		d.dupAddBlock--
		lose := d.loseAddBlock > 0
		d.loseAddBlock--
		d.mu.Unlock()
		if lose {
			return map[string]any{}
		}
		if drop {
			return dropHandle(req, req.Workspace.DbfsAddBlock)
		}
		if dup {
			req.Workspace.DbfsAddBlock(req)
		}
		return req.Workspace.DbfsAddBlock(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/close", func(req testserver.Request) any {
		d.mu.Lock()
		drop := d.dropClose > 0
		d.dropClose--
		d.mu.Unlock()
		if drop {
			return dropHandle(req, req.Workspace.DbfsClose)
		}
		return req.Workspace.DbfsClose(req)
	})

	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	f, err := NewDbfsClient(client, "/tmp/root")
	require.NoError(t, err)
	return f.(*DbfsClient)
}

func readDbfsFile(t *testing.T, f *DbfsClient, name string) string {
	t.Helper()
	r, err := f.Read(t.Context(), name)
	require.NoError(t, err)
	b, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(b)
}

func TestDbfsClientRestartsUploadWhenAddBlockLosesHandle(t *testing.T) {
	d := &dbfsServer{dropAddBlock: 1}
	f := newDbfsClientWithServer(t, d)

	// The source is a non-seekable stream and the write does not overwrite: the
	// restart must replay the buffered bytes and replace its own partial file.
	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	require.NoError(t, err)
	assert.Equal(t, "abc", readDbfsFile(t, f, "hello"))
	assert.Equal(t, []string{
		`{"path":"/tmp/root/hello"}`,
		`{"overwrite":true,"path":"/tmp/root/hello"}`,
	}, d.creates)
}

func TestDbfsClientRestartsUploadWhenCloseLosesHandle(t *testing.T) {
	d := &dbfsServer{dropClose: 1}
	f := newDbfsClientWithServer(t, d)

	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	require.NoError(t, err)
	assert.Equal(t, "abc", readDbfsFile(t, f, "hello"))
	assert.Len(t, d.creates, 2)
}

func TestDbfsClientRestartsSeekableUploadFromStartOffset(t *testing.T) {
	d := &dbfsServer{dropAddBlock: 1}
	f := newDbfsClientWithServer(t, d)

	r := bytes.NewReader([]byte("xxabc"))
	_, err := r.Seek(2, io.SeekStart)
	require.NoError(t, err)

	// The seekable source is not buffered, even when it exceeds the buffer size.
	setDbfsReplayBufferSize(t, 1)
	err = f.Write(t.Context(), "hello", r, CreateParentDirectories, OverwriteIfExists)
	require.NoError(t, err)
	assert.Equal(t, "abc", readDbfsFile(t, f, "hello"))
	assert.Len(t, d.creates, 2)
}

func TestDbfsClientRestartsUploadOnlyOnce(t *testing.T) {
	d := &dbfsServer{dropAddBlock: 2}
	f := newDbfsClientWithServer(t, d)

	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	assert.ErrorContains(t, err, "No such stream with handle")
	assert.Len(t, d.creates, 2)
}

func TestDbfsClientDoesNotRestartLargeNonSeekableUpload(t *testing.T) {
	d := &dbfsServer{dropAddBlock: 1}
	f := newDbfsClientWithServer(t, d)
	setDbfsReplayBufferSize(t, 2)

	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	assert.ErrorContains(t, err, "No such stream with handle")
	assert.Len(t, d.creates, 1)
}

func TestDbfsClientRestartsLargeNonSeekableUploadThatFailsEarly(t *testing.T) {
	d := &dbfsServer{dropAddBlock: 1}
	f := newDbfsClientWithServer(t, d)

	// The first add-block fails after one 1 MiB block was read: the buffered
	// block is replayed and the rest of the source is streamed after it.
	content := strings.Repeat("a", 1024*1024) + strings.Repeat("b", 1024*1024) + "c"
	setDbfsReplayBufferSize(t, 1024*1024+10)
	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader(content)}, CreateParentDirectories)
	require.NoError(t, err)
	assert.Equal(t, content, readDbfsFile(t, f, "hello"))
	assert.Len(t, d.creates, 2)
}

func TestDbfsClientRestartsNonSeekableUploadOfBufferSize(t *testing.T) {
	d := &dbfsServer{dropAddBlock: 1}
	f := newDbfsClientWithServer(t, d)
	setDbfsReplayBufferSize(t, 3)

	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	require.NoError(t, err)
	assert.Equal(t, "abc", readDbfsFile(t, f, "hello"))
}

func TestDbfsClientRestartsUploadWhenAddBlockIsAppliedTwice(t *testing.T) {
	d := &dbfsServer{dupAddBlock: 1}
	f := newDbfsClientWithServer(t, d)

	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	require.NoError(t, err)
	assert.Equal(t, "abc", readDbfsFile(t, f, "hello"))
	assert.Equal(t, []string{
		`{"path":"/tmp/root/hello"}`,
		`{"overwrite":true,"path":"/tmp/root/hello"}`,
	}, d.creates)
}

func TestDbfsClientFailsWhenAddBlockIsAppliedTwiceAfterRestart(t *testing.T) {
	d := &dbfsServer{dupAddBlock: 2}
	f := newDbfsClientWithServer(t, d)

	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	assert.EqualError(t, err, "dbfs upload to /tmp/root/hello wrote 3 bytes, but the file has 6 bytes; removed the file")
	assert.Len(t, d.creates, 2)
	_, err = f.Stat(t.Context(), "hello")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestDbfsClientRemovesLargeNonSeekableUploadWithBlockAppliedTwice(t *testing.T) {
	d := &dbfsServer{dupAddBlock: 1}
	f := newDbfsClientWithServer(t, d)
	setDbfsReplayBufferSize(t, 2)

	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	assert.EqualError(t, err, "dbfs upload to /tmp/root/hello wrote 3 bytes, but the file has 6 bytes; removed the file")
	assert.Len(t, d.creates, 1)
	_, err = f.Stat(t.Context(), "hello")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestDbfsClientReportsAFileOfTheWrongSizeItCouldNotRemove(t *testing.T) {
	d := &dbfsServer{dupAddBlock: 1, failDelete: true}
	f := newDbfsClientWithServer(t, d)
	setDbfsReplayBufferSize(t, 2)

	err := f.Write(t.Context(), "hello", onlyReader{strings.NewReader("abc")}, CreateParentDirectories)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dbfs upload to /tmp/root/hello wrote 3 bytes, but the file has 6 bytes; removing the file failed: ")
	assert.Contains(t, err.Error(), "injected")
	info, err := f.Stat(t.Context(), "hello")
	require.NoError(t, err)
	assert.EqualValues(t, 6, info.Size())
}

func TestDbfsClientRemovesTheTooLongFileWhenTheRestartFails(t *testing.T) {
	d := &dbfsServer{dupAddBlock: 1, failCreateFrom: 2}
	f := newDbfsClientWithServer(t, d)

	err := f.Write(t.Context(), "hello", strings.NewReader("abc"), CreateParentDirectories)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dbfs upload to /tmp/root/hello wrote 3 bytes, but the file has 6 bytes; restarting the upload failed: ")
	assert.Contains(t, err.Error(), "; removed the file")
	_, err = f.Stat(t.Context(), "hello")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestDbfsClientRemovesTheTooLongFileWhenTheRestartIsCancelled(t *testing.T) {
	// In fs cp -r, a sibling copy's failure cancels the context while this copy restarts.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := &dbfsServer{dupAddBlock: 1, failCreateFrom: 2, onFailedCreate: cancel}
	f := newDbfsClientWithServer(t, d)

	err := f.Write(ctx, "hello", strings.NewReader("abc"), CreateParentDirectories)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "; removed the file")
	_, err = f.Stat(t.Context(), "hello")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestDbfsClientRetriesTheSizeCheck(t *testing.T) {
	// The size check retries what the other DBFS reads behind fs retry (retry.IsTransientRead).
	for _, status := range []int{500, 502, 504} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			d := &dbfsServer{failGetStatusTimes: 1, failGetStatusWith: status}
			f := newDbfsClientWithServer(t, d)

			require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc"), CreateParentDirectories))
			assert.Equal(t, 2, d.getStatuses)
			assert.Equal(t, "abc", readDbfsFile(t, f, "hello"))
		})
	}
}

func TestDbfsClientReportsATooShortFileWithoutRemovingIt(t *testing.T) {
	d := &dbfsServer{loseAddBlock: 1}
	f := newDbfsClientWithServer(t, d)

	err := f.Write(t.Context(), "hello", strings.NewReader("abc"), CreateParentDirectories)
	assert.EqualError(t, err, "dbfs upload to /tmp/root/hello wrote 3 bytes, but the file has 0 bytes")
	assert.Len(t, d.creates, 1)
	_, err = f.Stat(t.Context(), "hello")
	assert.NoError(t, err)
}

func TestDbfsClientReportsFailedSizeCheck(t *testing.T) {
	d := &dbfsServer{failGetStatus: true}
	f := newDbfsClientWithServer(t, d)

	err := f.Write(t.Context(), "hello", strings.NewReader("abc"), CreateParentDirectories)
	assert.EqualError(t, err, "dbfs upload to /tmp/root/hello finished, but checking its size failed: injected")
	assert.Len(t, d.creates, 1)
}

func TestDbfsClientDoesNotCheckSizeOfEmptyUpload(t *testing.T) {
	d := &dbfsServer{}
	f := newDbfsClientWithServer(t, d)

	require.NoError(t, f.Write(t.Context(), "empty", strings.NewReader(""), CreateParentDirectories))
	assert.Equal(t, 0, d.getStatuses)
	assert.Empty(t, readDbfsFile(t, f, "empty"))
}

func TestDbfsClientDoesNotRestartOnOtherErrors(t *testing.T) {
	d := &dbfsServer{}
	f := newDbfsClientWithServer(t, d)

	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc"), CreateParentDirectories))
	err := f.Write(t.Context(), "hello", strings.NewReader("def"), CreateParentDirectories)
	assert.ErrorIs(t, err, fileAlreadyExistsError{"/tmp/root/hello"})
	assert.Len(t, d.creates, 2)
	assert.Equal(t, "abc", readDbfsFile(t, f, "hello"))
}

func setDbfsReplayBufferSize(t *testing.T, n int) {
	old := dbfsReplayBufferSize
	dbfsReplayBufferSize = n
	t.Cleanup(func() { dbfsReplayBufferSize = old })
}
