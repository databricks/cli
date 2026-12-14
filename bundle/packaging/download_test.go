package packaging

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMavenCoordinates(t *testing.T) {
	tests := []struct {
		name       string
		in         string
		group      string
		artifact   string
		packaging  string
		classifier string
		version    string
	}{
		{
			name:      "three parts",
			in:        "org.jsoup:jsoup:1.7.2",
			group:     "org.jsoup",
			artifact:  "jsoup",
			packaging: "jar",
			version:   "1.7.2",
		},
		{
			name:      "packaging",
			in:        "g:a:pom:1",
			group:     "g",
			artifact:  "a",
			packaging: "pom",
			version:   "1",
		},
		{
			name:       "classifier",
			in:         "g:a:jar:tests:1",
			group:      "g",
			artifact:   "a",
			packaging:  "jar",
			classifier: "tests",
			version:    "1",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			group, artifact, packaging, classifier, version, err := parseMavenCoordinates(test.in)
			require.NoError(t, err)
			assert.Equal(t, test.group, group)
			assert.Equal(t, test.artifact, artifact)
			assert.Equal(t, test.packaging, packaging)
			assert.Equal(t, test.classifier, classifier)
			assert.Equal(t, test.version, version)
		})
	}

	_, _, _, _, _, err := parseMavenCoordinates("not-coordinates")
	require.Error(t, err)
}

func TestParseMavenExclusion(t *testing.T) {
	group, artifact, err := parseMavenExclusion("*:hadoop-client")
	require.NoError(t, err)
	assert.Equal(t, "*", group)
	assert.Equal(t, "hadoop-client", artifact)

	_, _, err = parseMavenExclusion("nosep")
	require.Error(t, err)
}

func TestMavenPOM(t *testing.T) {
	withRepo, err := mavenPOM("g:a:1", "https://maven.example.test/repo?x=1&y=2", []string{"slf4j:slf4j"})
	require.NoError(t, err)
	assert.Contains(t, withRepo, "<url>https://maven.example.test/repo?x=1&amp;y=2</url>")
	assert.Contains(t, withRepo, "<groupId>slf4j</groupId>")
	assert.NotContains(t, withRepo, "repo1.maven.org")

	noRepo, err := mavenPOM("g:a:1", "", nil)
	require.NoError(t, err)
	assert.NotContains(t, noRepo, "<repositories>")
}
