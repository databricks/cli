package packaging

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildVendorsDependencies(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "requirements.txt"), "certifi==1\n")
	writeFile(t, filepath.Join(dir, "local.whl"), "local")
	writeFile(t, filepath.Join(dir, "task.py"), "print('ok')\n")
	writeFile(t, filepath.Join(dir, "databricks.yml"), `
bundle:
  name: pkg
  version: "1.2.3"
resources:
  jobs:
    j:
      name: j
      tasks:
        - task_key: t
          spark_python_task:
            python_file: ./task.py
          libraries:
            - pypi:
                package: requests==2
                repo: https://pypi.example.test/simple
            - whl: ./local.whl
            - requirements: ./requirements.txt
            - maven:
                coordinates: org.jsoup:jsoup:1.7.2
                exclusions:
                  - "slf4j:slf4j"
      environments:
        - environment_key: e
          spec:
            dependencies:
              - idna
targets:
  prod:
    resources:
      jobs:
        extra:
          name: extra
          tasks:
            - task_key: t
              libraries:
                - pypi:
                    package: urllib3
`)

	var repos []string
	fetcher := Fetcher{
		PyPI: func(_ context.Context, requirement, repo, dest string) ([]string, error) {
			repos = append(repos, requirement+" "+repo)
			return []string{writeDownload(t, dest, requirement+".whl", "wheel "+requirement)}, nil
		},
		Maven: func(_ context.Context, coordinates, repo string, exclusions []string, dest string) ([]string, error) {
			assert.Equal(t, []string{"slf4j:slf4j"}, exclusions)
			assert.Empty(t, repo)
			return []string{writeDownload(t, dest, "jsoup-1.7.2.jar", "jar "+coordinates)}, nil
		},
	}

	t.Chdir(dir)
	ctx := testContext(t)
	b := loadBundle(t, dir)
	out, err := Build(ctx, b, Options{Fetcher: fetcher})
	require.False(t, logdiag.HasError(ctx))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "pkg-1.2.3.dab"), out)

	names := zipNames(t, out)
	assert.Equal(t, []string{
		".dab/manifest.json",
		"databricks.yml",
		"local.whl",
		"requirements.txt",
		"task.py",
		"vendor/maven/jsoup-1.7.2.jar",
		"vendor/pypi/certifi==1.whl",
		"vendor/pypi/idna.whl",
		"vendor/pypi/requests==2.whl",
		"vendor/pypi/urllib3.whl",
	}, names)
	assert.ElementsMatch(t, []string{
		"requests==2 https://pypi.example.test/simple",
		"certifi==1 ",
		"idna ",
		"urllib3 ",
	}, repos)

	manifest := readZipManifest(t, out)
	assert.Equal(t, "pkg", manifest.Name)
	assert.Equal(t, "1.2.3", manifest.Version)
	var requests Resolved
	for _, item := range manifest.PyPI {
		if item.Key == "requests==2" {
			requests = item
		}
	}
	assert.Equal(t, []string{"vendor/pypi/requests==2.whl"}, requests.Files)
	assert.Equal(t, "https://pypi.example.test/simple", requests.Repo)
}

func TestBuildRequiresAVersionAndASafeName(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "databricks.yml"), `
bundle:
  name: pkg
resources:
  jobs:
    j:
      name: j
`)
	ctx := testContext(t)
	_, err := Build(ctx, loadBundle(t, dir), Options{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "requires a version")

	_, err = Build(ctx, loadBundle(t, dir), Options{Version: "../1"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot be used in a package filename")
}

func TestBuildRejectsSyncOutsideTheBundle(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "databricks.yml"), `
bundle:
  name: pkg
  version: "1"
sync:
  paths:
    - ".."
`)
	ctx := testContext(t)
	_, err := Build(ctx, loadBundle(t, dir), Options{Fetcher: noopFetcher()})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sync root to be the bundle root")
}

func TestBuildRejectsDifferentFilesWithTheSameName(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "databricks.yml"), `
bundle:
  name: pkg
  version: "1"
resources:
  jobs:
    j:
      tasks:
        - task_key: t
          libraries:
            - pypi:
                package: left
            - pypi:
                package: right
`)
	fetcher := Fetcher{
		PyPI: func(_ context.Context, requirement, _, dest string) ([]string, error) {
			return []string{writeDownload(t, dest, "same.whl", requirement)}, nil
		},
		Maven: func(context.Context, string, string, []string, string) ([]string, error) {
			return nil, nil
		},
	}
	ctx := testContext(t)
	_, err := Build(ctx, loadBundle(t, dir), Options{Fetcher: fetcher})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "different files named same.whl")
}

func writeDownload(t *testing.T, dest, name, body string) string {
	t.Helper()
	path := filepath.Join(dest, name)
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	return path
}

func noopFetcher() Fetcher {
	return Fetcher{
		PyPI: func(context.Context, string, string, string) ([]string, error) {
			return nil, nil
		},
		Maven: func(context.Context, string, string, []string, string) ([]string, error) {
			return nil, nil
		},
	}
}

func zipNames(t *testing.T, path string) []string {
	t.Helper()
	r, err := zip.OpenReader(path)
	require.NoError(t, err)
	defer r.Close()
	names := make([]string, 0, len(r.File))
	for _, f := range r.File {
		names = append(names, f.Name)
	}
	return names
}

func readZipManifest(t *testing.T, path string) Manifest {
	t.Helper()
	r, err := zip.OpenReader(path)
	require.NoError(t, err)
	defer r.Close()
	dest := t.TempDir()
	require.NoError(t, Extract(path, dest))
	m, err := readManifest(dest)
	require.NoError(t, err)
	return m
}
