package client

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/filer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingFiler counts the archive writes and can refuse them, so the upload path runs
// against a local folder.
type recordingFiler struct {
	filer.Filer
	failArchive   bool
	archiveWrites []string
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
			wantUploads:   0,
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
			wantHash:      "",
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
