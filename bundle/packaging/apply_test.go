package packaging

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyRewritesVendoredLibraries(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "databricks.yml"), `
bundle:
  name: pkg
resources:
  jobs:
    j:
      name: j
      tasks:
        - task_key: t
          libraries:
            - pypi:
                package: requests==2
                repo: https://pypi.example.test/simple
            - whl: ./local.whl
            - maven:
                coordinates: org.jsoup:jsoup:1.7.2
            - requirements: /Workspace/Users/a@b.test/.bundle/pkg/default/files/requirements.txt
            - pypi:
                package: not-vendored
      environments:
        - environment_key: e
          spec:
            dependencies:
              - idna
              - ./already.whl
  pipelines:
    p:
      name: p
      libraries:
        - maven:
            coordinates: com.example:lib:1.0
      environment:
        dependencies:
          - pandas
`)
	require.NoError(t, writeManifest(dir, Manifest{
		PyPI: []Resolved{
			{Key: "requests==2", Repo: "https://pypi.example.test/simple", Files: []string{"vendor/pypi/requests-2.whl"}},
			{Key: "idna", Files: []string{"vendor/pypi/idna.whl"}},
			{Key: "pandas", Files: []string{"vendor/pypi/pandas.whl"}},
		},
		Maven: []Resolved{
			{Key: "org.jsoup:jsoup:1.7.2", Files: []string{"vendor/maven/jsoup-1.7.2.jar"}},
			{Key: "com.example:lib:1.0", Files: []string{"vendor/maven/lib-1.0.jar"}},
		},
		Requirements: []Resolved{
			{Key: "./requirements.txt", Path: "requirements.txt", Files: []string{"vendor/pypi/certifi.whl"}},
		},
	}))

	b := loadBundle(t, dir)
	b.Config.Workspace.FilePath = "/Workspace/Users/a@b.test/.bundle/pkg/default/files"
	require.NoError(t, Apply(b))

	libs := b.Config.Resources.Jobs["j"].Tasks[0].Libraries
	require.Len(t, libs, 5)
	assert.Equal(t, "./vendor/pypi/requests-2.whl", libs[0].Whl)
	assert.Nil(t, libs[0].Pypi)
	assert.Equal(t, "./local.whl", libs[1].Whl)
	assert.Equal(t, "./vendor/maven/jsoup-1.7.2.jar", libs[2].Jar)
	assert.Nil(t, libs[2].Maven)
	assert.Equal(t, "./vendor/pypi/certifi.whl", libs[3].Whl)
	assert.Equal(t, "not-vendored", libs[4].Pypi.Package)

	deps := b.Config.Resources.Jobs["j"].Environments[0].Spec.Dependencies
	assert.Equal(t, []string{"./vendor/pypi/idna.whl", "./already.whl"}, deps)

	plibs := b.Config.Resources.Pipelines["p"].Libraries
	require.Len(t, plibs, 1)
	assert.Equal(t, "/Workspace/Users/a@b.test/.bundle/pkg/default/files/vendor/maven/lib-1.0.jar", plibs[0].Jar)
	assert.Nil(t, plibs[0].Maven)
	assert.Equal(t, []string{"./vendor/pypi/pandas.whl"}, b.Config.Resources.Pipelines["p"].Environment.Dependencies)

	assert.Equal(t, []string{"vendor/maven/**"}, b.Config.Sync.Include)
	assert.Equal(t, []string{".dab/**"}, b.Config.Sync.Exclude)
}

func TestApplyRejectsAPipelineJarWithoutAConcreteFilePath(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "databricks.yml"), `
bundle:
  name: pkg
resources:
  pipelines:
    p:
      name: p
      libraries:
        - maven:
            coordinates: com.example:lib:1.0
`)
	require.NoError(t, writeManifest(dir, Manifest{
		Maven: []Resolved{{Key: "com.example:lib:1.0", Files: []string{"vendor/maven/lib-1.0.jar"}}},
	}))
	b := loadBundle(t, dir)
	b.Config.Workspace.FilePath = "/Workspace/${workspace.root_path}/files"
	err := Apply(b)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "workspace.file_path")
}
