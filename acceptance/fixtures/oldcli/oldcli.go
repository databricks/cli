// Package oldcli downloads released versions of the CLI.
package oldcli

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/libs/atomicfile"
)

func init() {
	// CLI version whose deployment state the current CLI must deploy on top of. Used by
	// acceptance/bundle/invariant/continue_293
	internal.RegisterFixture("cli_293", Release("0.293.0", "CLI_293"))
	// Older CLI version that must ignore the feature flags in version 2 state and refuse
	// state that requires features it lacks. Used by acceptance/bundle/state/feature_flags
	internal.RegisterFixture("cli_1_8", Release("1.8.0", "CLI_1_8"))
	// CLI version that predates the hashed_fields feature. Used by acceptance/bundle/hashing
	internal.RegisterFixture("cli_1_16_1", Release("1.16.1", "CLI_1_16_1"))
	// CLI version that predates the warnings about "/Workspace${...}" in Python resources, whose
	// deployments must plan no change. Used by acceptance/bundle/python/workspace-prefix-upgrade
	internal.RegisterFixture("cli_1_34", Release("1.34.0", "CLI_1_34"))
}

// Release is a fixture that exports the released CLI version as envVar.
func Release(version, envVar string) internal.Fixture {
	return internal.Fixture{
		Uses:    regexp.MustCompile(`\b` + envVar + `\b`),
		Sources: []string{"acceptance/fixtures/oldcli/"},
		Run: func(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
			// Under the version, so that a fixture moved to another version doesn't reuse
			// the download of the old one.
			path, err := Download(ctx, version, filepath.Join(fx.CacheDir, version))
			if err != nil {
				return internal.FixtureExports{}, err
			}
			return internal.FixtureExports{Env: []string{envVar + "=" + path}}, nil
		},
	}
}

// Download downloads the CLI of a release into dir, unless it is there already, and
// returns the path of its executable.
func Download(ctx context.Context, version, dir string) (string, error) {
	execName := "databricks" + internal.ExeSuffix
	execPath := filepath.Join(dir, execName)
	if _, err := os.Stat(execPath); err == nil {
		return execPath, nil
	}

	archiveName := fmt.Sprintf("databricks_cli_%s_%s_%s.zip", version, runtime.GOOS, runtime.GOARCH)
	url := fmt.Sprintf("https://github.com/databricks/cli/releases/download/v%s/%s", version, archiveName)
	archive, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	data, err := extractFileFromZip(archive, execName)
	if err != nil {
		return "", fmt.Errorf("%s: %w", url, err)
	}
	// Published by a rename, so an interrupted download is never mistaken for a complete one.
	return execPath, atomicfile.Write(execPath, data, 0o755, atomicfile.MkDir(0o755))
}

func get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to download %s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func extractFileFromZip(archive []byte, fileName string) ([]byte, error) {
	r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	for _, f := range r.File {
		if filepath.Base(f.Name) != fileName {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}
	return nil, fmt.Errorf("file %s not found in the archive", fileName)
}
