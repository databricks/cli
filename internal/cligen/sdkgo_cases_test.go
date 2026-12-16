package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/databricks/cli/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestModularCommandsHaveSDKGoCases checks that each command which a group of
// modularGroups runs on sdk-go has a case of its own under acceptance/sdkgo that runs it
// on both SDKs. Without it, the next ./task generate-cligen switches a command to sdk-go
// as soon as the planner can plan it, with no check that both SDKs send and print the
// same.
func TestModularCommandsHaveSDKGoCases(t *testing.T) {
	for _, command := range commandsWithoutSDKGoCase(t, filepath.Join("..", ".."), modularGroups) {
		t.Errorf("%s runs on sdk-go under DATABRICKS_CLI_GO_SDK=modular, but no case in %s "+
			"runs it on both SDKs", command, sdkGoCaseDir(command))
	}
}

func TestCommandsWithoutSDKGoCase(t *testing.T) {
	root := t.TempDir()
	both := `EnvMatrix.DATABRICKS_CLI_GO_SDK = ["legacy", "modular"]`
	files := map[string]string{
		// A checkout on Windows can end the lines with CRLF, and a command of no group, such
		// as version, is in no group of modularGroups.
		coverageFile: "version: modular\r\n" +
			"account widgets create: modular\r\n" +
			"gadgets list: modular\r\n" +
			"widgets create: modular\r\n" +
			"widgets delete: modular\r\n" +
			"widgets get-permissions: classic-only: no sdk-go method\r\n" +
			"widgets get: modular\r\n" +
			"widgets list: modular\r\n" +
			"widgets reset: modular\r\n" +
			"widgets set: modular\r\n" +
			"widgets start: modular\r\n" +
			"widgets update: modular\r\n",
		"acceptance/sdkgo/widgets/create/out.test.toml": both,
		"acceptance/sdkgo/widgets/create/script":        `trace "$CLI" widgets create --name a` + "\n",
		"acceptance/sdkgo/widgets/delete/out.test.toml": `EnvMatrix.DATABRICKS_CLI_GO_SDK = ["legacy"]`,
		"acceptance/sdkgo/widgets/delete/script":        "trace $CLI widgets delete 1\n",
		// None of these lines runs get on the SDK of the matrix.
		"acceptance/sdkgo/widgets/get/out.test.toml": both,
		"acceptance/sdkgo/widgets/get/script": "# trace $CLI widgets get 1\n" +
			"trace $CLI widgets get --help\n" +
			"trace $CLI widgets get --help=true\n" +
			"trace $CLI widgets get 1 \\\n  --help\n" +
			"trace DATABRICKS_CLI_GO_SDK=legacy $CLI widgets get 1\n" +
			"trace env -u DATABRICKS_CLI_GO_SDK $CLI widgets get 1\n" +
			"trace $CLI widgets get-permissions 1\n",
		// A case of another command that also runs list is not list's case, and the runner
		// takes no folder named script for a case.
		"acceptance/sdkgo/widgets/errors/out.test.toml": both,
		"acceptance/sdkgo/widgets/errors/script":        "trace $CLI widgets list\n",
		"acceptance/sdkgo/widgets/list/script/notes":    "trace $CLI widgets list\n",
		// A script.prepare that sets the SDK for the script runs set on one SDK only, even
		// when it doesn't end with a newline.
		"acceptance/sdkgo/widgets/set/script.prepare": "DATABRICKS_CLI_GO_SDK=legacy",
		"acceptance/sdkgo/widgets/set/out.test.toml":  both,
		"acceptance/sdkgo/widgets/set/script":         "trace $CLI widgets set 1\n",
		// An assignment before a separator holds for the rest of the script, and so does an
		// unset.
		"acceptance/sdkgo/widgets/reset/out.test.toml": both,
		"acceptance/sdkgo/widgets/reset/script": "DATABRICKS_CLI_GO_SDK=legacy; trace $CLI widgets create\n" +
			"trace $CLI widgets reset 1\n",
		"acceptance/sdkgo/widgets/start/out.test.toml": both,
		"acceptance/sdkgo/widgets/start/script":        "unset DATABRICKS_CLI_GO_SDK\ntrace $CLI widgets start 1\n",
		// A case in a folder below the command's counts. An SDK set for one setup command
		// only keeps it, and global flags can come before the group.
		"acceptance/sdkgo/widgets/update/no-wait/out.test.toml": both,
		"acceptance/sdkgo/widgets/update/no-wait/script": "ID=$(DATABRICKS_CLI_GO_SDK=legacy $CLI widgets create)\n" +
			"DATABRICKS_CLI_GO_SDK=legacy trace $CLI widgets create\n" +
			"trace $CLI --debug -o json widgets update 1 --no-wait\n",
		// The cases of an account group sit under acceptance/sdkgo/account.
		"acceptance/sdkgo/account/widgets/create/out.test.toml": both,
		"acceptance/sdkgo/account/widgets/create/script":        "trace ${CLI} account widgets create\n",
	}
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(root, name), content)
	}

	groups := map[string]bool{"widgets": true, "account widgets": true}
	assert.Equal(t, []string{
		"widgets delete",
		"widgets get",
		"widgets list",
		"widgets reset",
		"widgets set",
		"widgets start",
	}, commandsWithoutSDKGoCase(t, root, groups))
}

// commandsWithoutSDKGoCase returns the commands of groups that coverageFile under root
// marks modular and that no case in their sdkGoCaseDir runs on both SDKs.
func commandsWithoutSDKGoCase(t *testing.T, root string, groups map[string]bool) []string {
	b, err := os.ReadFile(filepath.Join(root, coverageFile))
	require.NoError(t, err)
	var missing []string
	for line := range strings.Lines(string(b)) {
		command, status, _ := strings.Cut(strings.TrimRight(line, "\r\n"), ": ")
		i := strings.LastIndex(command, " ")
		if status != "modular" || i < 0 || !groups[command[:i]] {
			continue
		}
		if !hasSDKGoCase(t, root, command) {
			missing = append(missing, command)
		}
	}
	return missing
}

// sdkGoCaseDir returns the folder, from the repository root, that holds the cases of
// command, such as acceptance/sdkgo/account/<group>/<name> for the account command
// "account <group> <name>".
func sdkGoCaseDir(command string) string {
	return "acceptance/sdkgo/" + strings.ReplaceAll(command, " ", "/")
}

// hasSDKGoCase reports whether a case in or below sdkGoCaseDir(command) runs command on
// both SDKs.
func hasSDKGoCase(t *testing.T, root, command string) bool {
	acceptance := filepath.Join(root, "acceptance")
	dir := filepath.Join(root, filepath.FromSlash(sdkGoCaseDir(command)))
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	found := false
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || found || d.IsDir() || d.Name() != "script" {
			return err
		}
		sdks := caseSDKs(t, filepath.Dir(path))
		if !slices.Contains(sdks, "legacy") || !slices.Contains(sdks, "modular") {
			return nil
		}
		script := readScript(t, path)
		// The runner runs the script.prepare files of the case's folders before its script.
		var prepares strings.Builder
		for _, d := range caseChain(acceptance, filepath.Dir(path)) {
			// A file can end without a newline, which would join its last line to the next.
			prepares.WriteString(readScript(t, filepath.Join(d, "script.prepare")) + "\n")
		}
		found = !overridesSDK(prepares.String()+script) && runsCommand(script, command)
		return nil
	})
	require.NoError(t, err)
	return found
}

// caseSDKs returns EnvMatrix.DATABRICKS_CLI_GO_SDK of the case in dir from its
// out.test.toml, which the acceptance runner writes from the case's test.toml files and
// their single-condition exclusions, and which CI fails on when it is out of date.
func caseSDKs(t *testing.T, dir string) []string {
	var config struct {
		EnvMatrix map[string][]string
	}
	_, err := toml.DecodeFile(filepath.Join(dir, "out.test.toml"), &config)
	require.NoError(t, err)
	return config.EnvMatrix["DATABRICKS_CLI_GO_SDK"]
}

// readScript returns the script at path with each line that ends in a backslash joined to
// the next, so that a command is on one line, or "" when there is no script.
func readScript(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	require.NoError(t, err)
	return regexp.MustCompile(`\\\r?\n`).ReplaceAllString(string(b), " ")
}

// overridesSDK reports whether a line of script sets or unsets DATABRICKS_CLI_GO_SDK for
// the lines after it. An assignment that a command word follows, as in
// `DATABRICKS_CLI_GO_SDK=legacy trace $CLI ...`, holds for that command only.
func overridesSDK(script string) bool {
	exports := regexp.MustCompile(`\b(export|unset)\s.*\bDATABRICKS_CLI_GO_SDK\b`)
	// Only other assignments, a separator, a comment or the line's end follow an
	// assignment that holds for the shell.
	assigns := regexp.MustCompile(`(^|[\s;&|(])DATABRICKS_CLI_GO_SDK=[^\s;&|)]*` +
		`(\s+\w+=[^\s;&|)]*)*\s*($|[;&|)#])`)
	for line := range strings.Lines(script) {
		if exports.MatchString(line) || assigns.MatchString(line) {
			return true
		}
	}
	return false
}

// runsCommand reports whether a line of script runs command on the SDK that the matrix
// selects: not in a comment, not for its help, and not with an SDK of its own, as an
// assignment or `env -u` gives it.
func runsCommand(script, command string) bool {
	// Global flags, such as -o json, can come before the command. The next character keeps
	// a command, such as get, from matching another that starts with its name, such as
	// get-permissions.
	invocation := regexp.MustCompile(`^[^#]*"?\$(CLI|\{CLI\})"?(\s+-[\w-]+(=\S*|\s+[^-\s]\S*)?)*\s+` +
		strings.ReplaceAll(regexp.QuoteMeta(command), " ", `\s+`) + `([^\w-]|$)`)
	help := regexp.MustCompile(`\s(--help|-h)(=\S*)?(\s|$)`)
	ownSDK := regexp.MustCompile(`DATABRICKS_CLI_GO_SDK=|(-u\s*|--unset[=\s]+)DATABRICKS_CLI_GO_SDK\b`)
	for line := range strings.Lines(script) {
		if invocation.MatchString(line) && !help.MatchString(line) && !ownSDK.MatchString(line) {
			return true
		}
	}
	return false
}

// caseChain returns acceptance and each folder below it down to dir, the folders whose
// script.prepare files the runner runs before the script of the case in dir.
func caseChain(acceptance, dir string) []string {
	var dirs []string
	for d := dir; ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if d == acceptance {
			break
		}
	}
	slices.Reverse(dirs)
	return dirs
}
