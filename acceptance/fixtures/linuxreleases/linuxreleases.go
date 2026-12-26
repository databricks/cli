// Package linuxreleases provides Linux release archives of the CLI, which the cloud ssh tunnel
// tests install on a cluster. Locally, and for a released CLI (-useversion), there is
// nothing to build.
package linuxreleases

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/libs/atomicfile"
)

var Fixture = internal.Fixture{
	Run:     run,
	Uses:    regexp.MustCompile(`\bCLI_RELEASES_DIR\b`),
	Sources: []string{"acceptance/fixtures/linuxreleases/"},
}

func init() {
	internal.RegisterFixture("linuxreleases", Fixture)
}

func run(ctx context.Context, fx *internal.FixtureContext) (internal.FixtureExports, error) {
	if fx.Getenv("CLOUD_ENV") == "" || fx.Getenv("ACC_USEVERSION") != "" {
		return internal.FixtureExports{}, nil
	}
	var flags []string
	if fx.Getenv("CLI_GOCOVERDIR") != "" {
		flags = append(flags, "-cover")
	}
	// arm64 first: by the time amd64 builds, the cli fixture has compiled its objects on a linux/amd64 host.
	for _, arch := range []string{"arm64", "amd64"} {
		execPath := filepath.Join(fx.CacheDir, arch, "databricks")
		env := []string{"GOOS=linux", "GOARCH=" + arch}
		if err := fx.GoBuild(ctx, filepath.Dir(fx.TestRoot), execPath, env, flags, "."); err != nil {
			return internal.FixtureExports{}, err
		}
		archive, err := zipFile(execPath, "databricks")
		if err != nil {
			return internal.FixtureExports{}, err
		}
		zipPath := filepath.Join(fx.CacheDir, fmt.Sprintf("databricks_cli_linux_%s.zip", arch))
		if err := atomicfile.Write(zipPath, archive, 0o644); err != nil {
			return internal.FixtureExports{}, err
		}
	}
	return internal.FixtureExports{Env: []string{"CLI_RELEASES_DIR=" + fx.CacheDir}}, nil
}

// zipFile returns a zip archive with the file at path, as name, keeping its permissions.
func zipFile(path, name string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return nil, err
	}
	header.Name = name
	header.Method = zip.Deflate

	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.CreateHeader(header)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
