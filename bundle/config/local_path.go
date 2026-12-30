package config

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
// It differs from IsLibraryLocal for values pip reads as a requirement, which are not
// local files (see [isRequirement]), and for a Maven coordinate.
func IsEnvironmentDependencyLocal(dep string) bool {
	if !IsLibraryLocal(dep) {
		return false
	}

	dep = strings.TrimSpace(dep)
	return !isPackage(dep) && !isMavenCoordinate(dep) && !isRequirement(dep)
}

// NeedsLocalDependencyPrefix reports whether an expanded local dependency needs
// "./" to avoid being interpreted as a requirement under the newer rules.
func NeedsLocalDependencyPrefix(dep string) bool {
	return isRequirement(dep) && !isPackage(dep) && !isMavenCoordinate(dep)
}

// requirementNamePattern is a PEP 508 distribution name, such as ruamel.yaml.
const requirementNamePattern = `[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?`

// requirementExtrasPattern is a PEP 508 extras list, such as [security, socks].
const requirementExtrasPattern = `\[\s*(?:` + requirementNamePattern + `(?:\s*,\s*` + requirementNamePattern + `)*)?\s*\]`

// requirementRegex matches a PEP 508 requirement without a marker or URL: a name, optional
// extras and optional version specifiers separated by commas, such as
// zope.interface[test] >= 6.0, < 7 or pkg===2.0. Other versions follow PEP 440, with ".*"
// only after == or !=. A trailing comma is accepted, as packageRegex does.
var requirementRegex = sync.OnceValue(func() *regexp.Regexp {
	specifier := `(?:===\s*[^\s,;()]+|(?:==|!=)\s*` + pep440Regex + `(?:\.\*)?|(?:<=|>=|~=|<|>)\s*` + pep440Regex + `)`
	specifiers := specifier + `(?:\s*,\s*` + specifier + `)*\s*,?`
	return regexp.MustCompile(`^(` + requirementNamePattern + `)\s*(` + requirementExtrasPattern + `)?\s*(?:` + specifiers + `|\(\s*` + specifiers + `\s*\))?$`)
})

// directReferenceRegex matches a PEP 508 direct reference, name[extras] @ scheme:/...,
// such as ruamel.yaml @ https://host/ruamel.yaml-0.18.tar.gz, pkg@file:///opt/pkg.whl or
// pkg @ dbfs:/Volumes/pkg.whl.
var directReferenceRegex = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^` + requirementNamePattern + `\s*(?:` + requirementExtrasPattern + `)?\s*@\s*[A-Za-z][A-Za-z0-9+.-]*:/\S*$`)
})

// markerRegex matches the start of a PEP 508 environment marker: a parenthesis, a quoted
// string, or a marker variable (legacy dotted names included) followed by an operator, such
// as python_version >= '3.8', 'linux' == sys_platform or os.name == 'posix'.
var markerRegex = sync.OnceValue(func() *regexp.Regexp {
	variable := `(?:python_version|python_full_version|os_name|sys_platform|platform_release|platform_system|platform_version|platform_machine|platform_python_implementation|implementation_name|implementation_version|extra|os\.name|sys\.platform|platform\.version|platform\.machine|platform\.python_implementation|python_implementation)`
	operator := `(?:===|==|!=|<=|>=|~=|<|>|not\s+in\b|in\b)`
	return regexp.MustCompile(`^\s*(?:[('"]|` + variable + `\s*` + operator + `)`)
})

// quotedStringRegex matches a quoted string in a marker. Outside one, a marker never
// contains "/", "\", "*", "?" or "[", so a value such as dir;(old)/pkg-* is a path or glob.
var quotedStringRegex = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`'[^']*'|"[^"]*"`)
})

// trailingBracketsRegex matches a bracket group at the end of a value, such as the extras
// in pkg-1.0-py3-none-any.whl [train].
var trailingBracketsRegex = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`\s*\[[^\]]*\]$`)
})

// leadingNameRegex matches the distribution name at the start of a requirement.
var leadingNameRegex = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^` + requirementNamePattern)
})

// isRequirement reports whether pip reads dep as a requirement rather than a local file.
// A ";" starts an environment marker only when a marker follows, with no "/", "\", "*", "?" or "["
// outside its quoted strings and the whole value doesn't name a library or archive file;
// otherwise it is part of a path or glob (dir;x/pkg-*, dist;'v2'.tar.gz), and a requirement
// can't contain it. A value whose name is a library or archive file (pkg.whl [train],
// lib.jar==1.0) is a file. A direct reference ("name @ URL") is a requirement wherever the
// URL points. Anything else is a requirement if it parses as one; paths and globs with "/",
// "*" or a leading "." don't.
func isRequirement(dep string) bool {
	spec := dep
	if before, marker, ok := strings.Cut(dep, ";"); ok {
		if !markerRegex().MatchString(marker) || strings.ContainsAny(quotedStringRegex().ReplaceAllString(marker, ""), `/\*?[`) ||
			hasLibraryFileExtension(trailingBracketsRegex().ReplaceAllString(dep, "")) {
			return false
		}
		spec = strings.TrimSpace(before)
	}
	if hasLibraryFileExtension(leadingNameRegex().FindString(spec)) {
		return false
	}
	if directReferenceRegex().MatchString(spec) {
		return true
	}
	m := requirementRegex().FindStringSubmatch(spec)
	if m == nil {
		return false
	}
	return m[2] == "" || !endsInPartialLibraryExtension(m[1])
}

// endsInPartialLibraryExtension reports whether name ends in the first three or more
// characters of a library or archive extension, as a glob such as dist.tar.g[z] or
// my_lib.wh[l] does; its brackets are a glob class, not extras.
func endsInPartialLibraryExtension(name string) bool {
	lower := strings.ToLower(name)
	for _, ext := range libraryFileExtensions {
		for i := 3; i < len(ext); i++ {
			if strings.HasSuffix(lower, ext[:i]) {
				return true
			}
		}
	}
	return false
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
