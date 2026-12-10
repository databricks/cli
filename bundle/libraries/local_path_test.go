package libraries

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsLocalPath(t *testing.T) {
	// Relative paths and Windows paths (local files to upload).
	assert.True(t, IsLocalPath("some/local/path"))
	assert.True(t, IsLocalPath("./some/local/path"))
	assert.True(t, IsLocalPath("C:\\path\\to\\package"))
	assert.True(t, IsLocalPath("myfile.txt"))
	assert.True(t, IsLocalPath("./myfile.txt"))
	assert.True(t, IsLocalPath("../myfile.txt"))
	assert.True(t, IsLocalPath("'some/local/path'"))
	assert.True(t, IsLocalPath("\"some/local/path\""))

	// Absolute paths without scheme (remote).
	assert.False(t, IsLocalPath("/some/full/path"))
	assert.False(t, IsLocalPath("/Workspace/path/to/package"))
	assert.False(t, IsLocalPath("/Users/path/to/package"))

	// file:// URIs are runtime paths (remote - not uploaded).
	assert.False(t, IsLocalPath("file:///foo/bar/myfile.txt"))
	assert.False(t, IsLocalPath("file:///opt/spark/jars/driver.jar"))
	assert.False(t, IsLocalPath("file:///"))
	assert.False(t, IsLocalPath("file:///absolute/path"))
	assert.False(t, IsLocalPath("file://path/to/package"))
	assert.False(t, IsLocalPath("file://foo/bar/myfile.txt"))
	assert.False(t, IsLocalPath("file://./relative.jar"))
	assert.False(t, IsLocalPath("file://../lib/package.whl"))

	// Paths with other schemes (remote).
	assert.False(t, IsLocalPath("dbfs://path/to/package"))
	assert.False(t, IsLocalPath("dbfs:/path/to/package"))
	assert.False(t, IsLocalPath("s3://path/to/package"))
	assert.False(t, IsLocalPath("abfss://path/to/package"))
}

func TestIsLibraryLocal(t *testing.T) {
	testCases := [](struct {
		path     string
		expected bool
	}){
		{path: "local/*.whl", expected: true},
		{path: "local/test.whl", expected: true},
		{path: "./local/*.whl", expected: true},
		{path: ".\\local\\*.whl", expected: true},
		{path: "./local/mypath.whl", expected: true},
		{path: ".\\local\\mypath.whl", expected: true},
		{path: "../local/*.whl", expected: true},
		{path: "..\\local\\*.whl", expected: true},
		{path: "./../local/*.whl", expected: true},
		{path: ".\\..\\local\\*.whl", expected: true},
		{path: "../../local/*.whl", expected: true},
		{path: "..\\..\\local\\*.whl", expected: true},
		{path: "local/foo-bar.whl", expected: true},

		{path: "", expected: false},
		{path: "pypipackage", expected: false},
		{path: "foo-bar", expected: false},
		{path: "/Volumes/catalog/schema/volume/path.whl", expected: false},
		{path: "/Workspace/my_project/dist.whl", expected: false},
		{path: "-r ../requirements.txt", expected: false},
		{path: "-r /Workspace/my_project/requirements.txt", expected: false},
		{path: "s3://mybucket/path/to/package", expected: false},
		{path: "dbfs:/mnt/path/to/package", expected: false},
		{path: "beautifulsoup4", expected: false},
		{path: "-e some/local/path", expected: false},
		{path: "-i http://myindexurl.com", expected: false},
		{path: "--index-url http://myindexurl.com", expected: false},
		{path: "--index-url      http://myindexurl.com", expected: false},
		{path: "-i", expected: false},
		{path: "--index-url", expected: false},
		{path: "-i -e", expected: false},
		{path: "--find-links=/Workspace/Users/test", expected: false},
		{path: "--find-links = /Workspace/Users/test.whl", expected: false},
		{path: "--find-links =/Workspace/Users/test.whl", expected: false},
		{path: "--find-links    =    /Workspace/Users/test.whl", expected: false},
		{path: "--find-links /Workspace/Users/test", expected: false},

		// Check the possible version specifiers as in PEP 440
		// https://peps.python.org/pep-0440/#public-version-identifiers
		{path: "beautifulsoup4==4", expected: false},
		{path: "beautifulsoup4==4.12", expected: false},
		{path: "beautifulsoup4==4.12.3", expected: false},
		{path: "beautifulsoup4==4.12.3.dev1", expected: false},
		{path: "beautifulsoup4==4.12.3.a1", expected: false},
		{path: "beautifulsoup4==4.12.3.rc2", expected: false},
		{path: "beautifulsoup4==4.12.3.rc2.dev1", expected: false},
		{path: "beautifulsoup4==4.12.3+abc.5", expected: false},
		{path: "beautifulsoup4==1!4.12.3", expected: false},

		// Trailing ".*" wildcard for prefix matching (valid with == and != per PEP 440).
		{path: "numpy==2.5.*", expected: false},
		{path: "numpy!=2.5.*", expected: false},
		{path: "numpy==2.*", expected: false},

		{path: "beautifulsoup4 >= 4.12.3", expected: false},
		{path: "beautifulsoup4 < 4.12.3", expected: false},
		{path: "beautifulsoup4 ~= 4.12.3", expected: false},
		{path: "beautifulsoup4[security, tests]", expected: false},
		{path: "beautifulsoup4[security, tests] ~= 4.12.3", expected: false},
		{path: "beautifulsoup4>=1.0.0,<2.0.0", expected: false},
		{path: "beautifulsoup4>=1.0.0,~=1.2.0,<2.0.0", expected: false},
		{path: "beautifulsoup4>=1.0.0+abc.5,~=1.2.0.rc2.dev1,<2.0.0.a1", expected: false},
		{path: "https://github.com/pypa/pip/archive/22.0.2.zip", expected: false},
		{path: "pip @ https://github.com/pypa/pip/archive/22.0.2.zip", expected: false},
		{path: "requests [security] @ https://github.com/psf/requests/archive/refs/heads/main.zip", expected: false},

		// Path-only fields keep extensionless globs and non-pip archive extensions local.
		{
			path:     "my_pkg-*",
			expected: true,
		},
		{
			path:     "snapshot.gz",
			expected: true,
		},
	}

	for i, tc := range testCases {
		require.Equalf(t, tc.expected, IsLibraryLocal(tc.path), "failed case: %d, path: %s", i, tc.path)
	}
}

func TestIsEnvironmentDependencyLocal(t *testing.T) {
	testCases := []struct {
		path     string
		expected bool
	}{
		{
			path:     "local/*.whl",
			expected: true,
		},
		{
			path:     "./acme-*",
			expected: true,
		},
		{
			path:     "acme-*",
			expected: true,
		},
		{
			path:     "acme-?",
			expected: true,
		},
		{
			path:     "acme-[12]-pkg",
			expected: true,
		},
		{
			path:     "acme-1.0.tar.[gx]z",
			expected: true,
		},
		{
			path:     "ruamel.yaml[jinja2]",
			expected: false,
		},
		{
			path:     "acme-1.0.tar.g[z]",
			expected: false,
		},
		{
			path:     "./acme-1.0.tar.g[z]",
			expected: true,
		},
		{
			path:     "../local/*.whl",
			expected: true,
		},
		{
			path:     "test.whl",
			expected: true,
		},
		{
			path:     "test.whl[train]",
			expected: true,
		},
		{
			path:     "Test.JAR",
			expected: true,
		},
		{
			path:     "requirements.txt",
			expected: true,
		},
		{
			path:     "package-1.0.tar.bz2",
			expected: true,
		},
		{
			path:     "local/a:b:1.0.jar",
			expected: true,
		},

		// Surrounding whitespace.
		{
			path:     " azure-communication-email==1.0.0b1",
			expected: false,
		},
		{
			path:     "beautifulsoup4==4.12.3 ",
			expected: false,
		},
		{
			path:     " pip @ https://github.com/pypa/pip/archive/22.0.2.zip",
			expected: false,
		},
		{
			path:     "  ",
			expected: false,
		},

		// Without a path separator, only a library file is local.
		{
			path:     "com.databricks:spark-xml_2.12:0.17.0",
			expected: false,
		},
		{
			path:     "com.example:my-lib:jar:tests:1.0.0-SNAPSHOT",
			expected: false,
		},
		{
			path:     "org.example:lib:[1.0, 2.0)",
			expected: false,
		},
		{
			path:     "ruamel.yaml",
			expected: false,
		},
		{
			path:     "ruamel.yaml==0.18.*",
			expected: false,
		},
		{
			path:     "-r ../requirements.txt",
			expected: false,
		},
		{
			path:     "/Workspace/my_project/dist.whl",
			expected: false,
		},
		{
			path:     "s3://mybucket/path/to/package",
			expected: false,
		},
	}

	for i, tc := range testCases {
		require.Equalf(t, tc.expected, IsEnvironmentDependencyLocal(tc.path), "failed case: %d, path: %s", i, tc.path)
	}
}

func TestIsLocalRequirementsFile(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
		isLocal  bool
	}{
		{
			name:     "valid requirements file with space",
			input:    "-r requirements.txt",
			expected: "requirements.txt",
			isLocal:  true,
		},
		{
			name:     "remote requirements file",
			input:    "-r /Workspace/Users/requirements.txt",
			expected: "/Workspace/Users/requirements.txt",
			isLocal:  false,
		},
		{
			name:     "not a requirements file",
			input:    "some.txt",
			expected: "",
			isLocal:  false,
		},
		{
			name:     "-r with no space",
			input:    "-rrequirements.txt",
			expected: "",
			isLocal:  false,
		},
		{
			name:     "empty string",
			input:    "",
			expected: "",
			isLocal:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, isLocal := IsLocalPathInPipFlag(tt.input)
			require.Equal(t, tt.expected, got)
			require.Equal(t, tt.isLocal, isLocal)
		})
	}
}
