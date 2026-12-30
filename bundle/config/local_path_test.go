package config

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
			path:     " /Volumes/catalog/schema/volume/path.whl",
			expected: true,
		},
		{
			path:     " ./dist/pkg.whl --no-deps",
			expected: false,
		},
		{
			path:     " ./local/test.whl",
			expected: true,
		},

		// Maven coordinates.
		{
			path:     "com.databricks:spark-xml_2.12:0.17.0",
			expected: false,
		},
		{
			path:     "org.apache.spark:spark-avro_2.12:jar:3.5.0",
			expected: false,
		},
		{
			path:     "com.example:my-lib:jar:tests:1.0.0-SNAPSHOT",
			expected: false,
		},
		{
			path:     "org.example:lib:[1.0,2.0)",
			expected: false,
		},
		{
			path:     "org.example:lib:(,1.0]",
			expected: false,
		},
		{
			path:     "C:\\path\\to\\package.jar",
			expected: true,
		},
		{
			path:     "pkg_2024-01-01T12:17:43.tar.gz",
			expected: true,
		},
		{
			path:     "pkg_2024-01-01T12:17:43.whl[train]",
			expected: true,
		},

		// Requirements pip reads as such: dotted names, environment markers and
		// a space after a comma. pip can't install a non-archive file anyway.
		{
			path:     "ruamel.yaml",
			expected: false,
		},
		{
			path:     "zope.interface==6.0",
			expected: false,
		},
		{
			path:     "internal.utils",
			expected: false,
		},
		{
			path:     "requests>=2.0; python_version >= '3.8'",
			expected: false,
		},
		{
			path:     "requests>=2.0, <3.0",
			expected: false,
		},
		{
			path:     "pip @ https://github.com/pypa/pip/archive/22.0.2.zip ; python_version >= '3.8'",
			expected: false,
		},

		// A dotted name with a library or archive extension, a bracket or an
		// empty marker stays a local file.
		{
			path:     "my.lib-0.1-py3-none-any.whl",
			expected: true,
		},
		{
			path:     "my.pkg-1.0.tar.gz",
			expected: true,
		},
		{
			path:     "acme.lib-*.whl",
			expected: true,
		},
		{
			path:     "my.lib[!a]*",
			expected: true,
		},
		{
			path:     "dist/my.lib-0.1-py3-none-any.whl; python_version >= '3.8'",
			expected: true,
		},
		{
			path:     "ruamel.yaml;",
			expected: true,
		},
		{
			path:     "my.lib-0.1-py3-none-any.whl; python_version >= '3.8'",
			expected: true,
		},
		{
			path:     "my.lib-0.1.tar.gz ; python_version >= '3.8'",
			expected: true,
		},
		{
			path:     "ruamel.yaml>=1 <2",
			expected: true,
		},
		{
			path:     "zope.interface @ https://example.com/zope.interface-6.0-py3-none-any.whl",
			expected: false,
		},
		{
			path:     "ruamel.yaml @ git+https://example.com/ruamel.yaml ; python_version >= '3.8'",
			expected: false,
		},
		{
			path:     "my.lib @ ./dist/my.lib-0.1-py3-none-any.whl",
			expected: true,
		},
		{
			path:     "dir;x/my.lib-0.1-py3-none-any.whl",
			expected: true,
		},
		{
			path:     "dir;x/*.whl",
			expected: true,
		},
		{
			path:     "a;b-0.1.tar.gz",
			expected: true,
		},
		{
			path:     "pkg[a] >= 1, < 2",
			expected: false,
		},
		{
			path:     "zope.interface[test]",
			expected: false,
		},
		{
			path:     "zope.interface[test]==6.0",
			expected: false,
		},
		{
			path:     "ruamel.yaml===0.17.21",
			expected: false,
		},
		{
			path:     "pkg (>=1.0, <2.0)",
			expected: false,
		},
		{
			path:     "ruamel.yaml@https://example.com/ruamel.yaml-0.18.tar.gz",
			expected: false,
		},
		{
			path:     "ruamel.yaml @ HTTPS://example.com/ruamel.yaml-0.18.tar.gz",
			expected: false,
		},
		{
			path:     "pkg @ file:///opt/wheels/pkg-1.0-py3-none-any.whl",
			expected: false,
		},
		{
			path:     "my.lib @ dbfs:/Volumes/main/default/wheels/my.lib-1.0-py3-none-any.whl",
			expected: false,
		},
		{
			path:     "dist.tar.g[z]",
			expected: true,
		},
		{
			path:     "my_lib.wh[l]",
			expected: true,
		},
		{
			path:     "acme.x-3d[full]",
			expected: false,
		},
		{
			path:     "acme.x-3d[a] >= 1, < 2",
			expected: false,
		},
		{
			path:     "ruamel.yaml>=1.0,",
			expected: false,
		},
		{
			path:     "requests>=2; platform_version == '10.0/abc'",
			expected: false,
		},
		{
			path:     "dir;python_version/x.whl",
			expected: true,
		},
		{
			path:     "dir;x/pkg-*",
			expected: true,
		},
		{
			path:     "dir;python_version/*",
			expected: true,
		},
		{
			path:     "dir;cpu-*",
			expected: true,
		},
		{
			path:     "dir;(old)/pkg-1.0-py3-none-any.whl",
			expected: true,
		},
		{
			path:     "dir;(old)/pkg-*",
			expected: true,
		},
		{
			path:     `dir;(old)\pkg-1.0-py3-none-any.whl`,
			expected: true,
		},
		{
			path:     "build;(old)-pkg-1.0-py3-none-any.whl",
			expected: true,
		},
		{
			path:     "dist;'v2'.tar.gz",
			expected: true,
		},
		{
			path:     "dir;python_version==?.whl",
			expected: true,
		},
		{
			path:     "dir;(x).wh?",
			expected: true,
		},
		{
			path:     "dist;'v2'.wh?",
			expected: true,
		},
		{
			path:     "pkg==latest",
			expected: true,
		},
		{
			path:     "pkg==*",
			expected: true,
		},
		{
			path:     "pkg~=*",
			expected: true,
		},
		{
			path:     "pkg==1.*",
			expected: false,
		},
		{
			path:     "pkg-1.0-py3-none-any.whl [train]",
			expected: true,
		},
		{
			path:     "lib.jar==1.0",
			expected: true,
		},
		{
			path:     "pkg-1.0.tar.gz @ https://host/x.tar.gz",
			expected: true,
		},
		{
			path:     "dir;'x'[ab].whl",
			expected: true,
		},
		{
			path:     "pkg-1.0.tar.gz[extra]",
			expected: true,
		},
		{
			path:     "pkg-1.0-py3-none-any.whl[train]",
			expected: true,
		},
		{
			path:     "zope.z[a,b]==1.0",
			expected: false,
		},
		{
			path:     "zope.z[a]==1.0",
			expected: false,
		},
		{
			path:     "pkg===1.0:local",
			expected: false,
		},
		{
			path:     "pkg; os.name == 'posix/x'",
			expected: false,
		},

		// Anything else is classified as IsLibraryLocal does.
		{
			path:     "./local/*.whl",
			expected: true,
		},
		{
			path:     "test.whl",
			expected: true,
		},
		{
			path:     "acme-1.0.tar.g[z]",
			expected: true,
		},
		{
			path:     "my_pkg-[!a]*",
			expected: true,
		},
		{
			path:     "beautifulsoup4",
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
	}

	for i, tc := range testCases {
		require.Equalf(t, tc.expected, IsEnvironmentDependencyLocal(tc.path), "failed case: %d, path: %s", i, tc.path)
	}
}

func TestNeedsLocalDependencyPrefix(t *testing.T) {
	tests := []struct {
		dep  string
		want bool
	}{
		{
			dep:  "my.pkg",
			want: true,
		},
		{
			dep:  "pkg; python_version >= '3.8'",
			want: true,
		},
		{
			dep: "mypkg",
		},
		{
			dep: "my.whl",
		},
		{
			dep: "org.example:lib:1.0",
		},
		{
			dep: "dir/my.pkg",
		},
	}
	for _, tt := range tests {
		t.Run(tt.dep, func(t *testing.T) {
			assert.Equal(t, tt.want, NeedsLocalDependencyPrefix(tt.dep))
		})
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
