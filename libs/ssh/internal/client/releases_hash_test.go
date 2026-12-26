package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingFiler records the archive writes and the deletes, can refuse the archive writes, can
// fail every Stat and every read of a recorded hash, so the upload path runs against a local
// folder.
type recordingFiler struct {
	filer.Filer
	failArchive   bool
	statErr       error
	hashReadErr   error
	deleteErr     error
	archiveWrites []string
	deletes       []string
}

func (f *recordingFiler) Stat(ctx context.Context, name string) (fs.FileInfo, error) {
	if f.statErr != nil {
		return nil, f.statErr
	}
	return f.Filer.Stat(ctx, name)
}

func (f *recordingFiler) Read(ctx context.Context, name string) (io.ReadCloser, error) {
	if f.hashReadErr != nil && path.Base(name) == binaryHashFileName {
		return nil, f.hashReadErr
	}
	return f.Filer.Read(ctx, name)
}

func (f *recordingFiler) Write(ctx context.Context, name string, reader io.Reader, mode ...filer.WriteMode) error {
	if path.Base(name) == "databricks.zip" {
		f.archiveWrites = append(f.archiveWrites, name)
		if f.failArchive {
			return errors.New("upload rejected")
		}
	}
	return f.Filer.Write(ctx, name, reader, mode...)
}

func (f *recordingFiler) Delete(ctx context.Context, name string, mode ...filer.DeleteMode) error {
	f.deletes = append(f.deletes, name)
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.Filer.Delete(ctx, name, mode...)
}

// The first launch of a commit has no recorded hash, so it makes no request to delete one; the
// upload still goes ahead and records the hash it wrote.
func TestUploadDevReleaseFirstLaunchMakesNoHashDelete(t *testing.T) {
	const version = "1.12.1-dev+abcdef123456"
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	recorder := &recordingFiler{Filer: local}
	getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("first")), nil
	}

	require.NoError(t, uploadReleases(t.Context(), recorder, getRelease, version, "", func() {}))
	for _, arch := range []string{"amd64", "arm64"} {
		hashPath := path.Join(strings.TrimSuffix(getReleaseName(arch, version), ".zip"), binaryHashFileName)
		assert.NotContains(t, recorder.deletes, hashPath)
	}
	assert.Equal(t, archiveSHA256([]byte("first")), readHashFile(t, local, "amd64", version))
}

// A matching hash whose binary can't be checked fails the launch, as the released path does, rather
// than deleting a correct hash and uploading again.
func TestUploadDevReleaseStatErrorFails(t *testing.T) {
	const version = "1.12.1-dev+abcdef123456"
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	for _, arch := range []string{"amd64", "arm64"} {
		folder := strings.TrimSuffix(getReleaseName(arch, version), ".zip")
		hash := archiveSHA256([]byte("same")) + "\n"
		require.NoError(t, local.Write(t.Context(), path.Join(folder, binaryHashFileName), strings.NewReader(hash), filer.CreateParentDirectories))
	}
	recorder := &recordingFiler{Filer: local, statErr: errors.New("workspace unavailable")}
	getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("same")), nil
	}

	err = uploadReleases(t.Context(), recorder, getRelease, version, "", func() {})
	assert.ErrorContains(t, err, "workspace unavailable")
	// The development path reports its failed step for telemetry, as the release path does.
	step, _ := binaryUploadFailure(err)
	assert.Equal(t, protos.SshTunnelBinaryUploadStepStat, step)
	assert.Empty(t, recorder.archiveWrites)
	assert.Empty(t, recorder.deletes)
}

// A recorded hash that can't be read, for example on a transient 5xx, is not trusted: it is deleted
// before the upload, so an upload that then fails leaves no stale hash behind, and the new hash is
// recorded after it.
func TestUploadDevReleaseUnreadableHashIsReplaced(t *testing.T) {
	const version = "1.12.1-dev+abcdef123456"
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	var hashPaths []string
	for _, arch := range []string{"amd64", "arm64"} {
		folder := strings.TrimSuffix(getReleaseName(arch, version), ".zip")
		hashPath := path.Join(folder, binaryHashFileName)
		hashPaths = append(hashPaths, hashPath)
		require.NoError(t, local.Write(t.Context(), path.Join(folder, "databricks"), strings.NewReader("old"), filer.CreateParentDirectories))
		require.NoError(t, local.Write(t.Context(), hashPath, strings.NewReader(archiveSHA256([]byte("same"))+"\n"), filer.CreateParentDirectories))
	}
	recorder := &recordingFiler{Filer: local, hashReadErr: errors.New("temporarily unavailable")}
	getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("same")), nil
	}

	require.NoError(t, uploadReleases(t.Context(), recorder, getRelease, version, "", func() {}))

	assert.Equal(t, hashPaths, recorder.deletes)
	assert.Len(t, recorder.archiveWrites, 2)
	for _, arch := range []string{"amd64", "arm64"} {
		assert.Equal(t, archiveSHA256([]byte("same")), readHashFile(t, local, arch, version))
	}
}

// readHashFile returns the hash file's content, or "" when there is none.
func readHashFile(t *testing.T, workspaceFiler filer.Filer, arch, version string) string {
	t.Helper()
	remoteHashPath := path.Join(strings.TrimSuffix(getReleaseName(arch, version), ".zip"), binaryHashFileName)
	r, err := workspaceFiler.Read(t.Context(), remoteHashPath)
	if err != nil {
		return ""
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	require.NoError(t, err)
	return strings.TrimSpace(string(b))
}

func archiveSHA256(archive []byte) string {
	sum := sha256.Sum256(archive)
	return hex.EncodeToString(sum[:])
}

// TestUploadDevReleaseProgress checks the "Uploading binaries..." line through the real upload flow:
// it appears when an archive is uploaded and not when the upload is skipped.
func TestUploadDevReleaseProgress(t *testing.T) {
	const version = "1.12.1-dev+abcdef123456"
	archive := releaseArchive(t)
	getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(archive)), nil
	}

	run := func(t *testing.T, recordHash bool) string {
		local, err := filer.NewLocalClient(t.TempDir())
		require.NoError(t, err)
		for _, arch := range []string{"amd64", "arm64"} {
			folder := strings.TrimSuffix(getReleaseName(arch, version), ".zip")
			if recordHash {
				require.NoError(t, local.Write(t.Context(), path.Join(folder, "databricks"), strings.NewReader("old"), filer.CreateParentDirectories))
				require.NoError(t, local.Write(t.Context(), path.Join(folder, binaryHashFileName), strings.NewReader(archiveSHA256(archive)+"\n"), filer.CreateParentDirectories))
			}
		}

		var out bytes.Buffer
		ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), &out, &out, cmdio.TestOptions{}))
		startUpload, stop := uploadProgress(ctx)
		require.NoError(t, uploadReleases(ctx, local, getRelease, version, "", startUpload))
		stop()
		return out.String()
	}

	t.Run("skipped upload shows no progress", func(t *testing.T) {
		assert.NotContains(t, run(t, true), "Uploading binaries...")
	})
	t.Run("upload shows progress once", func(t *testing.T) {
		assert.Equal(t, 1, strings.Count(run(t, false), "Uploading binaries..."))
	})
}

// TestUploadDevReleaseRecordsHashOfUploadedBytes checks that the recorded hash describes the bytes
// that were uploaded, even when the archive changed between the hash read and the upload.
func TestUploadDevReleaseRecordsHashOfUploadedBytes(t *testing.T) {
	const version = "1.12.1-dev+abcdef123456"
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	reads := 0
	getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		reads++
		body := "first"
		if reads > 1 {
			body = "second"
		}
		return io.NopCloser(strings.NewReader(body)), nil
	}

	require.NoError(t, uploadReleases(t.Context(), local, getRelease, version, "", func() {}))
	assert.Equal(t, archiveSHA256([]byte("second")), readHashFile(t, local, "amd64", version))
}

func TestUploadDevReleaseHash(t *testing.T) {
	const version = "1.12.1-dev+abcdef123456"
	archive := releaseArchive(t)
	wantHash := archiveSHA256(archive)

	tests := []struct {
		name string
		// recordedHash is written beside each binary when non-empty.
		recordedHash  string
		binaryPresent bool
		failUpload    bool
		wantUploads   int
		// wantHash is the hash left beside each binary, "" for none.
		wantHash string
		wantErr  bool
	}{
		{
			name:          "matching hash skips the upload",
			recordedHash:  wantHash,
			binaryPresent: true,
			wantHash:      wantHash,
		},
		{
			name:          "different hash uploads and writes the new hash",
			recordedHash:  "stale",
			binaryPresent: true,
			wantUploads:   2,
			wantHash:      wantHash,
		},
		{
			name:          "missing hash uploads and writes the hash",
			binaryPresent: true,
			wantUploads:   2,
			wantHash:      wantHash,
		},
		{
			name:         "matching hash without the binary uploads",
			recordedHash: wantHash,
			wantUploads:  2,
			wantHash:     wantHash,
		},
		{
			name:          "failed upload leaves no hash",
			recordedHash:  "stale",
			binaryPresent: true,
			failUpload:    true,
			wantUploads:   1,
			wantErr:       true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local, err := filer.NewLocalClient(t.TempDir())
			require.NoError(t, err)
			for _, arch := range []string{"amd64", "arm64"} {
				folder := strings.TrimSuffix(getReleaseName(arch, version), ".zip")
				if tt.binaryPresent {
					require.NoError(t, local.Write(t.Context(), path.Join(folder, "databricks"), strings.NewReader("old"), filer.CreateParentDirectories))
				}
				if tt.recordedHash != "" {
					require.NoError(t, local.Write(t.Context(), path.Join(folder, binaryHashFileName), strings.NewReader(tt.recordedHash+"\n"), filer.CreateParentDirectories))
				}
			}

			workspaceFiler := &recordingFiler{Filer: local, failArchive: tt.failUpload}
			uploads := 0
			getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(string(archive))), nil
			}

			err = uploadReleases(t.Context(), workspaceFiler, getRelease, version, "", func() { uploads++ })
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantUploads, uploads, "uploads started")
			assert.Len(t, workspaceFiler.archiveWrites, uploads, "archives written")

			for _, arch := range []string{"amd64", "arm64"} {
				want := tt.wantHash
				if tt.wantErr && arch == "arm64" {
					// The failure stops the loop before arm64, so its hash is untouched.
					want = tt.recordedHash
				}
				assert.Equal(t, want, readHashFile(t, local, arch, version), arch)
			}
		})
	}
}

func TestUploadReleaseVersionIgnoresHash(t *testing.T) {
	const version = "1.12.0"
	local, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	// A hash beside a release binary is never read or rewritten for a release version.
	for _, arch := range []string{"amd64", "arm64"} {
		folder := strings.TrimSuffix(getReleaseName(arch, version), ".zip")
		require.NoError(t, local.Write(t.Context(), path.Join(folder, binaryHashFileName), strings.NewReader("stale\n"), filer.CreateParentDirectories))
	}

	uploads := 0
	getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("archive")), nil
	}
	require.NoError(t, uploadReleases(t.Context(), local, getRelease, version, "", func() { uploads++ }))
	assert.Equal(t, 2, uploads)
	for _, arch := range []string{"amd64", "arm64"} {
		assert.Equal(t, "stale", readHashFile(t, local, arch, version), arch)
	}
}

// The development path reports its failed step for telemetry: an archive that can't be read is a
// download failure, and a recorded hash that can't be cleared is an upload failure, since the
// proto has no step of its own for it.
func TestUploadDevReleaseReportsFailedStep(t *testing.T) {
	const version = "1.12.1-dev+abcdef123456"
	t.Run("archive unreadable", func(t *testing.T) {
		local, err := filer.NewLocalClient(t.TempDir())
		require.NoError(t, err)
		getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
			return nil, errors.New("no such file")
		}

		err = uploadReleases(t.Context(), local, getRelease, version, "", func() {})

		step, _ := binaryUploadFailure(err)
		assert.Equal(t, protos.SshTunnelBinaryUploadStepDownload, step)
	})
	t.Run("hash can't be cleared", func(t *testing.T) {
		local, err := filer.NewLocalClient(t.TempDir())
		require.NoError(t, err)
		for _, arch := range []string{"amd64", "arm64"} {
			folder := strings.TrimSuffix(getReleaseName(arch, version), ".zip")
			require.NoError(t, local.Write(t.Context(), path.Join(folder, binaryHashFileName), strings.NewReader("stale\n"), filer.CreateParentDirectories))
		}
		recorder := &recordingFiler{Filer: local, deleteErr: errors.New("permission denied")}
		getRelease := func(ctx context.Context, architecture, version, releasesDir string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("new")), nil
		}

		err = uploadReleases(t.Context(), recorder, getRelease, version, "", func() {})

		require.ErrorContains(t, err, "failed to clear")
		step, _ := binaryUploadFailure(err)
		assert.Equal(t, protos.SshTunnelBinaryUploadStepUpload, step)
		assert.Empty(t, recorder.archiveWrites)
	})
}
