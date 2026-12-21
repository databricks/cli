package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spf13/cobra"
)

// inputsFile is the file a test bundle declares its inputs in, next to the bundle.
const inputsFile = "inputs.json"

// bundleInputs are the inputs of a test bundle besides its files: what the command line and the
// environment give a run. Both sides of the comparison get the same ones.
type bundleInputs struct {
	// Target is --target on the command line. When it is given the bundle is one pair, run with this
	// flag ("" is a run without the flag: the environment or the default target decides).
	Target *string `json:"target"`
	// Environment is --environment on the command line, the deprecated name of --target.
	Environment string `json:"environment"`
	// OwnFlags are the flags the command defines itself, by name. A command's own --target (the schema
	// of "pipelines update", the instance of "experimental postgres query") takes the value from the
	// command line, and the bundle target flag is then not given (targetFlag).
	OwnFlags []string `json:"own_flags"`
	// Env is the environment of the run. "$DIR" in a value is the folder of the test bundle.
	Env map[string]string `json:"env"`
	// Vars are the --var k=v flags.
	Vars []string `json:"vars"`
	// Flags are other flags by name: cluster-id, compute-id.
	Flags map[string]string `json:"flags"`
	// Command is the CLI command (validate when not given).
	Command string `json:"command"`
	// Overrides is the content of .databricks/bundle/<target>/variable-overrides.json by target (a JSON
	// string is the text of the file as it is). The harness writes the files into the copy of the
	// bundle: that folder is git-ignored in the repository.
	Overrides map[string]json.RawMessage `json:"overrides"`
	// Root is the folder of the bundle root file, relative to the test bundle ("." when not given).
	Root string `json:"root"`
	// StartDir is the working directory of the run, relative to the test bundle: the bundle root is
	// discovered from it. Not given: the run starts in Root.
	StartDir string `json:"start_dir"`
	// ScriptExit says that the hooks of the bundle (experimental.scripts) may run, and what each
	// exits with: the old pipeline runs the command of the bundle, the spec side is given the status.
	// A bundle with a scripts section runs only when this is given (an empty object is enough).
	ScriptExit map[string]int `json:"script_exit"`
	// CLIVersion is the version of the CLI of the run; not given, it is the build's, a dev build.
	CLIVersion string `json:"cli_version"`
	// UserName is the name of the current user the workspace reports; not given, it is testUser's.
	UserName *string `json:"user_name"`
	// Lets gives lets of the spec their value for the interpreter (a bool or a string each), where the
	// rule under test reads a state of the machine the test cannot make: in_workspace, a run inside a
	// Databricks workspace. The old pipeline cannot be driven there, so such a pair is of the
	// interpreter only: its output is compared with expected.<target>.json next to the root file.
	Lets map[string]any `json:"lets"`
}

// readInputs reads the inputs file of a test bundle; a bundle without one has no inputs.
func readInputs(dir string) (*bundleInputs, error) {
	data, err := os.ReadFile(filepath.Join(dir, inputsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var in bundleInputs
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, inputsFile), err)
	}
	return &in, nil
}

// targetFlag is the bundle target the command line gives: the value of the root command's persistent
// --target flag, else of its deprecated --environment flag, as cmd/root/bundle.go targetFlagValue
// reads them. The command line is parsed by a command tree of the same shape as the CLI's: the two
// persistent flags of the root, and a command with the flags it defines itself, which shadow them.
func (in *bundleInputs) targetFlag() (string, error) {
	root := &cobra.Command{Use: "databricks", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP("target", "t", "", "")
	root.PersistentFlags().StringP("environment", "e", "", "")
	sub := &cobra.Command{Use: "command", Run: func(*cobra.Command, []string) {}}
	for _, name := range in.OwnFlags {
		sub.Flags().String(name, "", "")
	}
	root.AddCommand(sub)
	args := []string{"command"}
	if in.Target != nil && *in.Target != "" {
		args = append(args, "--target", *in.Target)
	}
	if in.Environment != "" {
		args = append(args, "--environment", in.Environment)
	}
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		return "", err
	}
	flags := sub.Root().PersistentFlags()
	for _, name := range []string{"target", "environment"} {
		if v := flags.Lookup(name).Value.String(); v != "" {
			return v, nil
		}
	}
	return "", nil
}

// discovers reports whether the run finds its bundle root itself (from the working directory or the
// environment), as a command does, instead of being given the folder.
func (in *bundleInputs) discovers() bool {
	if in == nil {
		return false
	}
	_, env := in.Env["DATABRICKS_BUNDLE_ROOT"]
	_, old := in.Env["BUNDLE_ROOT"]
	return in.StartDir != "" || env || old
}

// env is the environment of the run with "$DIR" replaced by dir, the copy of the test bundle.
func (in *bundleInputs) env(dir string) map[string]string {
	if in == nil || len(in.Env) == 0 {
		return nil
	}
	out := make(map[string]string, len(in.Env))
	for k, v := range in.Env {
		out[k] = strings.ReplaceAll(v, "$DIR", dir)
	}
	return out
}

// writeOverrides writes the variable overrides files into the copy of the bundle at root.
func (in *bundleInputs) writeOverrides(root string) error {
	if in == nil {
		return nil
	}
	for target, content := range in.Overrides {
		dir := filepath.Join(root, ".databricks", "bundle", target)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		// A JSON string is the text of the file itself: a file that is not JSON is written that way.
		var text string
		if json.Unmarshal(content, &text) == nil {
			content = []byte(text)
		}
		if err := os.WriteFile(filepath.Join(dir, "variable-overrides.json"), content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// buildMu guards the version of the build, which is one for the process: a pair that sets it
// (cli_version) runs alone.
var buildMu sync.RWMutex

// cwdMu guards the working directory of the process: a run that discovers its bundle root changes
// it for the old pipeline (bundle.MustLoad reads os.Getwd), so it runs alone.
var cwdMu sync.RWMutex
