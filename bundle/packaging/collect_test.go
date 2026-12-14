package packaging

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCollectDependencies(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "requirements.txt"), "# comment\ncertifi==1\n")
	writeFile(t, filepath.Join(dir, "databricks.yml"), `
bundle:
  name: pkg
resources:
  jobs:
    j:
      tasks:
        - task_key: t
          libraries:
            - pypi:
                package: requests==2
                repo: https://pypi.example.test/simple
            - whl: ./local.whl
            - requirements: ./requirements.txt
            - maven:
                coordinates: org.jsoup:jsoup:1.7.2
                repo: https://maven.example.test/repo
                exclusions:
                  - "slf4j:slf4j"
                  - "*:hadoop-client"
      environments:
        - environment_key: e
          spec:
            dependencies:
              - idna
              - ./already.whl
              - /Workspace/libs/a.whl
              - "pkg @ https://files.example.test/pkg.whl"
  pipelines:
    p:
      libraries:
        - maven:
            coordinates: com.example:lib:1.0
      environment:
        dependencies:
          - pandas
targets:
  prod:
    resources:
      jobs:
        extra:
          tasks:
            - task_key: t
              libraries:
                - pypi:
                    package: urllib3
`)
	b := loadBundle(t, dir)
	deps, err := collectDependencies(b.BundleRootPath, b.Config.Value())
	require.NoError(t, err)

	got := map[string]dependency{}
	for _, d := range deps {
		got[d.kind+" "+d.key] = d
	}
	assert.Equal(t, []string{"*:hadoop-client", "slf4j:slf4j"}, got["maven org.jsoup:jsoup:1.7.2"].exclusions)
	assert.Equal(t, "https://pypi.example.test/simple", got["pypi requests==2"].repo)
	assert.Equal(t, "https://maven.example.test/repo", got["maven org.jsoup:jsoup:1.7.2"].repo)
	assert.Equal(t, []string{"certifi==1"}, got["requirements ./requirements.txt"].lines)
	assert.Equal(t, "requirements.txt", got["requirements ./requirements.txt"].path)

	var keys []string
	for key := range got {
		keys = append(keys, key)
	}
	assert.ElementsMatch(t, []string{
		"pypi requests==2",
		"requirements ./requirements.txt",
		"maven org.jsoup:jsoup:1.7.2",
		"pypi idna",
		"pypi pkg @ https://files.example.test/pkg.whl",
		"maven com.example:lib:1.0",
		"pypi pandas",
		"pypi urllib3",
	}, keys)
}

func TestCollectRejectsVariableReferencesAndPipFlags(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		file string
		want string
	}{
		{
			name: "variable in package",
			yaml: `
bundle:
  name: pkg
resources:
  jobs:
    j:
      tasks:
        - task_key: t
          libraries:
            - pypi:
                package: ${var.pkg}
`,
			want: "variable reference",
		},
		{
			name: "pip flag in environment",
			yaml: `
bundle:
  name: pkg
resources:
  jobs:
    j:
      environments:
        - environment_key: e
          spec:
            dependencies:
              - "--extra-index-url https://pypi.example.test/simple requests"
`,
			want: "list the package on its own",
		},
		{
			name: "pip flag in requirements",
			yaml: `
bundle:
  name: pkg
resources:
  jobs:
    j:
      tasks:
        - task_key: t
          libraries:
            - requirements: ./requirements.txt
`,
			file: "-r other.txt\n",
			want: "cannot vendor",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if test.file != "" {
				writeFile(t, filepath.Join(dir, "requirements.txt"), test.file)
			}
			writeFile(t, filepath.Join(dir, "databricks.yml"), test.yaml)
			b := loadBundle(t, dir)
			_, err := collectDependencies(b.BundleRootPath, b.Config.Value())
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.want)
		})
	}
}
