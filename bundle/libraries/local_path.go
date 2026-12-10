package libraries

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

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
func IsEnvironmentDependencyLocal(dep string) bool {
	dep = strings.TrimSpace(dep)
	if !IsLibraryLocal(dep) {
		return false
	}

	return strings.HasPrefix(dep, ".") || looksLikePath(dep)
}

// The library files and the archives pip installs from a local file.
var libraryFileExtensions = []string{
	".whl", ".jar", ".egg", ".txt", ".zip",
	".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz", ".tar.xz", ".txz", ".tar.lz", ".tar.lzma", ".tlz",
}

// hasPipExtrasSuffix reports whether dep ends with pip extras, such as "[jinja2]" in
// "ruamel.yaml[jinja2]". A bracket class at the end of a bare name reads as extras too.
func hasPipExtrasSuffix(dep string) bool {
	i := strings.LastIndex(dep, "[")
	return i >= 0 && strings.HasSuffix(dep, "]") && !strings.Contains(dep[i+1:len(dep)-1], "]")
}

// looksLikePath reports whether a dependency names a local file: it contains a path
// separator, is a glob with no version operator, or ends with an extension in
// libraryFileExtensions. A Maven coordinate such as com.databricks:spark-xml_2.12:0.17.0
// or a dotted package name is not one.
func looksLikePath(dep string) bool {
	dep = strings.Trim(dep, `"'`)
	if strings.ContainsAny(dep, `/\`) {
		return true
	}

	isGlob := strings.ContainsAny(dep, "*?") || (strings.Contains(dep, "[") && !hasPipExtrasSuffix(dep))
	if isGlob && !strings.ContainsAny(dep, "=<>~!:;") {
		return true
	}

	name, _ := patchwheel.SplitWheelExtras(dep)
	name = strings.ToLower(name)
	for _, ext := range libraryFileExtensions {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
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
