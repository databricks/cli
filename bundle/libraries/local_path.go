package libraries

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/patchwheel"
)

// IsLocalPath returns true if the specified path indicates that
// it should be interpreted as a path on the local file system.
//
// The following paths are considered local:
//
// - myfile.txt
// - ./myfile.txt
// - ../myfile.txt
//
// The following paths are considered remote:
//
// - file:///opt/spark/jars/myfile.jar
// - dbfs:/mnt/myfile.txt
// - s3:/mybucket/myfile.txt
// - /Users/jane@doe.com/myfile.txt
func IsLocalPath(p string) bool {
	// Trim single or double quotes from the path
	p = strings.Trim(p, `"'`)

	// If the path has the file:// scheme, it's a runtime path (remote).
	// Users should use relative paths without scheme for local files to upload.
	if strings.HasPrefix(p, "file://") {
		return false
	}

	// If the path has another scheme, it's a remote path.
	if isRemoteStorageScheme(p) {
		return false
	}

	// If path starts with /, it's a remote absolute path
	return !path.IsAbs(p)
}

// IsLibraryLocal returns true if the specified library path
// should be interpreted as a local path.
func IsLibraryLocal(dep string) bool {
	if dep == "" {
		return false
	}

	possiblePrefixes := []string{
		".",
	}

	for _, prefix := range possiblePrefixes {
		if strings.HasPrefix(dep, prefix) {
			return true
		}
	}

	// If the dependency starts with - or --, it's a pip flag option which is a valid
	// entry for environment dependencies. Even though the path in the flag can be local we don't return true in this function anyway
	// and don't treat such path as a local library path.
	// Instead we handle translation of these paths in a separate code path in TranslatePath mutator.
	if containsPipFlag(dep) {
		return false
	}

	// If the dependency has no extension, it's a PyPi package name
	if isPackage(dep) {
		return false
	}

	return IsLocalPath(dep)
}

// IsEnvironmentDependencyLocal returns true if an environment spec dependency
// should be interpreted as a local file rather than a package requirement or remote URI.
// It differs from IsLibraryLocal only for values pip reads as a requirement, which are
// not local files: a package spec with surrounding whitespace, a dotted name, an
// environment marker or a space after a comma, and a Maven coordinate.
func IsEnvironmentDependencyLocal(dep string) bool {
	if !IsLibraryLocal(dep) {
		return false
	}

	dep = strings.TrimSpace(dep)
	return !isPackage(dep) && !isMavenCoordinate(dep) && !isDottedRequirement(dep)
}

// dottedRequirementRegex matches a requirement whose name has dots, such as ruamel.yaml or
// zope.interface==6.0, with optional version specifiers separated by commas. Brackets are
// left out: in a name with dots they are more likely a glob class (acme-1.0.tar.g[z]) than
// extras.
var dottedRequirementRegex = sync.OnceValue(func() *regexp.Regexp {
	specifier := fmt.Sprintf(`(==|!=|<=|>=|~=|>|<)\s*%s(\.\*)?`, pep440Regex)
	return regexp.MustCompile(fmt.Sprintf(`^[a-zA-Z0-9][a-zA-Z0-9._\-]*\s*(%s(\s*,\s*%s)*)?$`, specifier, specifier))
})

// isDottedRequirement reports whether pip reads dep as a requirement although packageRegex
// does not match it: a dotted name, also in a direct reference ("name @ URL"), an
// environment marker ("; python_version >= '3.8'") or a space after a comma between
// version specifiers. Like pip, it reads a name ending in a library or archive extension as
// a file.
func isDottedRequirement(dep string) bool {
	spec, marker, hasMarker := strings.Cut(dep, ";")
	if hasMarker && strings.TrimSpace(marker) == "" {
		return false
	}
	spec = strings.TrimSpace(spec)
	// A direct reference ("ruamel.yaml @ https://host/ruamel.yaml-0.18.tar.gz") is a
	// requirement whatever the URL ends in.
	if name, ref, ok := strings.Cut(spec, " @ "); ok {
		name = strings.TrimSpace(name)
		return (packageRegex.MatchString(name) || dottedRequirementRegex().MatchString(name)) && isRemoteStorageScheme(strings.TrimSpace(ref))
	}
	if hasLibraryFileExtension(spec) {
		return false
	}
	return packageRegex.MatchString(spec) || isUrlBasedLookup(spec) || dottedRequirementRegex().MatchString(spec)
}

// mavenCoordinateRegex matches groupId:artifactId[:packaging[:classifier]]:version,
// e.g. com.databricks:spark-xml_2.12:0.17.0 or a version range such as org.example:lib:[1.0,2.0).
var mavenCoordinateRegex = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[\w.\-]+:[\w.\-]+(:[\w.\-+\[\](),]+){1,3}$`)
})

// A Maven version never ends with a library or archive extension, so a name that does is a file.
var libraryFileExtensions = []string{
	".whl", ".jar", ".egg", ".zip", ".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz",
	".tar.xz", ".txz", ".tar.lz", ".tar.lzma", ".tlz",
}

func isMavenCoordinate(dep string) bool {
	if !mavenCoordinateRegex().MatchString(dep) {
		return false
	}

	name, _ := patchwheel.SplitWheelExtras(dep)
	return !hasLibraryFileExtension(name)
}

func hasLibraryFileExtension(name string) bool {
	lower := strings.ToLower(name)
	return slices.ContainsFunc(libraryFileExtensions, func(ext string) bool {
		return strings.HasSuffix(lower, ext)
	})
}

var PipFlagsWithLocalPaths = []string{
	"-r",
	"-e",
	"--editable",
}

func IsLocalPathInPipFlag(dep string) (string, string, bool) {
	for _, flag := range PipFlagsWithLocalPaths {
		depWithoutFlag, ok := strings.CutPrefix(dep, flag+" ")
		if ok {
			depWithoutFlag = strings.TrimSpace(depWithoutFlag)
			return depWithoutFlag, flag, IsLocalPath(depWithoutFlag)
		}
	}

	return "", "", false
}

func containsPipFlag(input string) bool {
	// Trailing space means the flag takes an argument or there's multiple arguments in input
	// Alternatively it could be a flag with no argument and no space after it
	// For example: -r myfile.txt or --index-url http://myindexurl.com or -i
	re := regexp.MustCompile(`(^|\s+)--?[a-zA-Z0-9-]+(([\s|=]+)|$)`)
	return re.MatchString(input)
}

// pep440Regex is a regular expression that matches PEP 440 version specifiers.
// https://peps.python.org/pep-0440/#public-version-identifiers
const pep440Regex = `(?P<epoch>\d+!)?(?P<release>\d+(\.\d+)*)(?P<pre>[-_.]?(a|b|rc)\d+)?(?P<post>[-_.]?post\d+)?(?P<dev>[-_.]?dev\d+)?(?P<local>\+[a-zA-Z0-9]+([-_.][a-zA-Z0-9]+)*)?`

// ^[a-zA-Z0-9\-_]+: Matches the package name, allowing alphanumeric characters, dashes (-), and underscores (_).
// \[.*\])?: Optionally matches any extras specified in square brackets, e.g., [security].
// ((==|!=|<=|>=|~=|>|<)\s?pep440Regex): Optionally matches version specifiers, supporting various operators (==, !=, etc.) followed by a version number as per PEP440 spec.
// (\.\*)?: Optionally matches a trailing ".*" wildcard for prefix matching, e.g. "numpy==2.5.*" (valid with == and != per PEP 440).
// ,?: Optionally matches a comma (,) at the end of the specifier which is used to separate multiple specifiers.
// There can be multiple version specifiers separated by commas or no specifiers.
// Spec for package name and version specifier: https://pip.pypa.io/en/stable/reference/requirement-specifiers/
var packageRegex = regexp.MustCompile(fmt.Sprintf(`^[a-zA-Z0-9\-_]+\s?(\[.*\])?\s?((==|!=|<=|>=|~=|==|>|<)\s?%s(\.\*)?,?)*$`, pep440Regex))

func isPackage(name string) bool {
	if packageRegex.MatchString(name) {
		return true
	}

	return isUrlBasedLookup(name)
}

func isUrlBasedLookup(name string) bool {
	parts := strings.Split(name, " @ ")
	if len(parts) != 2 {
		return false
	}

	return packageRegex.MatchString(parts[0]) && isRemoteStorageScheme(parts[1])
}

func isRemoteStorageScheme(path string) bool {
	url, err := url.Parse(path)
	if err != nil {
		return false
	}

	if url.Scheme == "" {
		return false
	}

	// If the path starts with scheme:/ format (not file), it's a correct remote storage scheme
	return strings.HasPrefix(path, url.Scheme+":/") && url.Scheme != "file"
}
