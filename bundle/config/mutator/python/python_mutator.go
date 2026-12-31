package python

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/validate"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/logger"

	"github.com/databricks/cli/libs/python"

	"github.com/databricks/cli/bundle/env"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/telemetry/protos"
)

type phase string

const (
	// PythonMutatorPhaseLoadResources is the phase in which YAML configuration was loaded.
	//
	// At this stage, we execute Python code to load resources defined in Python.
	//
	// During this process, Python code can access:
	// - selected deployment target
	// - bundle variable values
	// - variables provided through CLI argument or environment variables
	//
	// The following is not available:
	// - variables referencing other variables are in unresolved format
	//
	// Python code can output YAML referencing variables, and CLI should resolve them.
	//
	// Existing resources can't be removed or modified, and CLI rejects such changes.
	// While it's called 'load_resources', this phase is executed in 'init' phase of mutator pipeline.
	PythonMutatorPhaseLoadResources phase = "load_resources"

	// PythonMutatorPhaseApplyMutators is the phase in which resources defined in YAML or Python
	// are already loaded.
	//
	// At this stage, we execute Python code to mutate resources defined in YAML or Python.
	//
	// During this process, Python code can access:
	// - selected deployment target
	// - bundle variable values
	// - variables provided through CLI argument or environment variables
	//
	// The following is not available:
	// - variables referencing other variables are in unresolved format
	//
	// Python code can output YAML referencing variables, and CLI should resolve them.
	//
	// Resources can't be added or removed, and CLI rejects such changes. Python code is
	// allowed to modify existing resources, but not other parts of bundle configuration.
	PythonMutatorPhaseApplyMutators phase = "apply_mutators"
)

type pythonMutator struct {
	phase phase
}

func PythonMutator(phase phase) bundle.Mutator {
	return &pythonMutator{
		phase: phase,
	}
}

func (m *pythonMutator) Name() string {
	return fmt.Sprintf("PythonMutator(%s)", m.phase)
}

// opts is a common structure for deprecated PyDABs and upcoming Python
// configuration sections
type opts struct {
	enabled bool

	venvPath string

	loadLocations bool
}

type runPythonMutatorOpts struct {
	cacheDir       string
	bundleRootPath string
	pythonPath     string
	loadLocations  bool
	authEnv        map[string]string
}

// addResourceCounts adds the number of resources in set to counts, per resource type.
func addResourceCounts(counts map[string]int64, set resourcemutator.ResourceKeySet) map[string]int64 {
	for resourceType, names := range set {
		if counts == nil {
			counts = make(map[string]int64)
		}
		counts[resourceType] += int64(len(names))
	}
	return counts
}

// getOpts adapts deprecated PyDABs and upcoming Python configuration
// into a common structure.
func getOpts(b *bundle.Bundle, phase phase) (opts, error) {
	experimental := b.Config.Experimental
	if experimental == nil {
		experimental = &config.Experimental{}
	}

	// using reflect.DeepEquals in case we add more fields
	pydabsEnabled := config.IsExplicitlyEnabled(experimental.PyDABs.Enabled)
	experimentalPythonEnabled := !reflect.DeepEqual(experimental.Python, config.Python{})
	pythonEnabled := !reflect.DeepEqual(b.Config.Python, config.Python{})

	if pydabsEnabled {
		return opts{}, errors.New("experimental/pydabs is deprecated, use python instead, see https://docs.databricks.com/dev-tools/bundles/python")
	}

	if experimentalPythonEnabled && pythonEnabled {
		if !reflect.DeepEqual(experimental.Python, b.Config.Python) {
			return opts{}, errors.New("'experimental/python' and 'python' configuration properties are mutually exclusive, use only 'python'")
		} else {
			return opts{
				enabled:       true,
				venvPath:      b.Config.Python.VEnvPath,
				loadLocations: true,
			}, nil
		}
	} else if pythonEnabled {
		return opts{
			enabled:       true,
			venvPath:      b.Config.Python.VEnvPath,
			loadLocations: true,
		}, nil
	} else if experimentalPythonEnabled {
		return opts{
			enabled:       true,
			venvPath:      experimental.Python.VEnvPath,
			loadLocations: true,
		}, nil
	} else {
		return opts{}, nil
	}
}

// pythonConfigSection reports which section the user declared Python support in.
func pythonConfigSection(b *bundle.Bundle) protos.PydabsConfigSection {
	pythonEnabled := !reflect.DeepEqual(b.Config.Python, config.Python{})
	experimentalPythonEnabled := b.Config.Experimental != nil && !reflect.DeepEqual(b.Config.Experimental.Python, config.Python{})

	switch {
	case pythonEnabled && experimentalPythonEnabled:
		return protos.PydabsConfigSectionBoth
	case pythonEnabled:
		return protos.PydabsConfigSectionPython
	case experimentalPythonEnabled:
		return protos.PydabsConfigSectionExperimentalPython
	default:
		return protos.PydabsConfigSectionUnspecified
	}
}

// applyBackwardsCompatibilityFixes applies fixes to bundle configuration
// so that older version of databricks-bundles Python library continue to see
// 'experimental.python' section even if bundle configuration uses 'python' section.
//
// This way upgrades are less risky if CLI version doesn't match Python package version.
//
// Later version of Python package should reject 'experimental.python' unless 'python' section
// is set to equivalent value, and after that reject 'experimental.python' altogether.
func applyBackwardsCompatibilityFixes(b *bundle.Bundle) {
	// if 'python' section doesn't exist, nothing to do
	if reflect.DeepEqual(b.Config.Python, config.Python{}) {
		return
	}

	// if 'experimental.python' section exists, nothing to do
	experimental := b.Config.Experimental
	if experimental != nil && !reflect.DeepEqual(experimental.Python, config.Python{}) {
		return
	}

	// copy 'python' section to 'experimental.python' (creating 'experimental' if needed)
	if experimental == nil {
		experimental = &config.Experimental{}
		b.Config.Experimental = experimental
	}
	experimental.Python = config.Python{
		Resources: slices.Clone(b.Config.Python.Resources),
		Mutators:  slices.Clone(b.Config.Python.Mutators),
		VEnvPath:  b.Config.Python.VEnvPath,
	}
	b.Config.CopyMetadataAt(structpath.NewStringKey(nil, "python"), structpath.NewPath(nil, "experimental", "python"))
}

func (m *pythonMutator) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Record before applyBackwardsCompatibilityFixes copies 'python' into 'experimental/python',
	// which makes the sections indistinguishable. The load_resources phase runs first.
	if m.phase == PythonMutatorPhaseLoadResources {
		b.Metrics.PythonConfigSection = pythonConfigSection(b)
	}

	applyBackwardsCompatibilityFixes(b)

	opts, err := getOpts(b, m.phase)
	if err != nil {
		return diag.Errorf("failed to apply python mutator: %s", err)
	}

	if !opts.enabled {
		return nil
	}

	// Don't run any arbitrary code when restricted execution is enabled.
	if _, ok := env.RestrictedExecution(ctx); ok {
		return diag.Errorf("Running Python code is not allowed when DATABRICKS_BUNDLE_RESTRICTED_CODE_EXECUTION is set")
	}

	// Propagate auth env so the Databricks SDK in the Python subprocess uses the
	// same credentials as the CLI. In particular this carries DATABRICKS_CONFIG_PROFILE,
	// which lets the CLI disambiguate profiles sharing the same host when the SDK
	// re-invokes `databricks auth token --host <host>`.
	authEnv, err := b.AuthEnv(ctx)
	if err != nil {
		return diag.FromErr(err)
	}

	// Snapshot the config Python receives, to record what Python wrote below.
	var before config.Root
	if b.Bitmap != nil {
		if err := before.Assign(nil, b.Config.View().Written()); err != nil {
			return diag.FromErr(err)
		}
	}

	result, diags := m.run(ctx, b, opts, authEnv)
	b.Telemetry.MarkYAMLDuplicateKeys(diags)
	// we can precisely track resources that are added/updated, so sum doesn't double-count
	b.Metrics.PythonUpdatedResources = addResourceCounts(b.Metrics.PythonUpdatedResources, result.UpdatedResources)
	b.Metrics.PythonAddedResources = addResourceCounts(b.Metrics.PythonAddedResources, result.AddedResources)

	if diags.HasError() {
		return diags
	}

	// Record what Python wrote, before the defaults of added resources are filled in
	// and before sensitive variables are inferred:
	// the resources it added, and the fields it set or changed on existing ones.
	// Comparing with the config Python received leaves out the defaults those
	// already had.
	b.Bitmap.MarkChanges(before.View(), b.Config.View())

	// Resources added or updated by Python were not loaded when the initialize phase
	// checked sensitive variable references. Check them on the full config: normalization
	// below only merges resources back, so a marker inferred inside it would be lost.
	bundle.ApplyContext(ctx, b, validate.SensitiveVariableReferences())
	if logdiag.HasError(ctx) {
		return diags
	}

	resourcemutator.NormalizeAndInitializeResources(ctx, b, result.AddedResources)
	if logdiag.HasError(ctx) {
		return diags
	}

	resourcemutator.NormalizeResources(ctx, b, result.UpdatedResources)
	return diags
}

// run runs the Python mutator and replaces the configuration with its output.
// The configuration is left unchanged if there are errors.
func (m *pythonMutator) run(ctx context.Context, b *bundle.Bundle, opts opts, authEnv map[string]string) (applyPythonOutputResult, diag.Diagnostics) {
	var result applyPythonOutputResult

	pythonPath, err := detectExecutable(ctx, b.BundleRootPath, opts.venvPath)
	if err != nil {
		return result, diag.FromErr(fmt.Errorf("failed to get Python interpreter path: %w", err))
	}

	cacheDir, cleanup, err := createCacheDir(ctx)
	if err != nil {
		return result, diag.FromErr(fmt.Errorf("failed to create cache dir: %w", err))
	}
	defer cleanup()

	leftRoot := b.Config.View()
	rightRoot, diags := m.runPythonMutator(ctx, leftRoot, runPythonMutatorOpts{
		cacheDir:       cacheDir,
		bundleRootPath: b.BundleRootPath,
		pythonPath:     pythonPath,
		loadLocations:  opts.loadLocations,
		authEnv:        authEnv,
	})
	if diags.HasError() {
		return result, diags
	}

	if emptyKeyDiags := checkEmptyResourceKeys(rightRoot); emptyKeyDiags.HasError() {
		return result, diags.Extend(emptyKeyDiags)
	}

	plan, result, err := applyPythonOutput(&b.Config, rightRoot)
	if err != nil {
		return result, diags.Extend(diag.FromErr(fmt.Errorf("internal error when merging output of Python mutator: %w", err)))
	}

	for _, resourceKey := range result.AddedResources.ToArray() {
		log.Debugf(ctx, "added resource at 'resources.%s.%s'", resourceKey.Type, resourceKey.Name)
	}

	for _, resourceKey := range result.UpdatedResources.ToArray() {
		log.Debugf(ctx, "updated resource at 'resources.%s.%s'", resourceKey.Type, resourceKey.Name)
	}

	for _, resourceKey := range result.DeletedResources.ToArray() {
		log.Debugf(ctx, "deleted resource at 'resources.%s.%s'", resourceKey.Type, resourceKey.Name)
	}

	if !result.DeletedResources.IsEmpty() {
		return result, diags.Extend(diag.Errorf("unexpected deleted resources: %s", result.DeletedResources.ToArray()))
	}

	if !result.AddedResources.IsEmpty() && m.phase == PythonMutatorPhaseApplyMutators {
		return result, diags.Extend(diag.Errorf("unexpected added resources: %s", result.AddedResources.ToArray()))
	}

	if !result.UpdatedResources.IsEmpty() && m.phase == PythonMutatorPhaseLoadResources {
		return result, diags.Extend(diag.Errorf("unexpected updated resources: %s", result.UpdatedResources.ToArray()))
	}

	return result, diags.Extend(diag.FromErr(b.Config.Override(plan)))
}

// createCacheDir returns the directory for input/output files of the Python subprocess, and a cleanup function.
func createCacheDir(ctx context.Context) (string, func(), error) {
	// b.LocalStateDir doesn't work because target isn't yet selected

	// support the same env variable as in b.LocalStateDir
	if tempDir, exists := env.TempDir(ctx); exists {
		// use 'default' as target name
		cacheDir := filepath.Join(tempDir, "default", "python")

		err := os.MkdirAll(cacheDir, 0o700)
		if err != nil {
			return "", nil, err
		}

		// the user picked this location explicitly, keep the files for inspection
		return cacheDir, func() {}, nil
	}

	cacheDir, err := os.MkdirTemp("", "-python")
	if err != nil {
		return "", nil, err
	}

	// input.json contains the full serialized bundle configuration; don't leave it behind in the system temp dir
	return cacheDir, func() { _ = os.RemoveAll(cacheDir) }, nil
}

func (m *pythonMutator) runPythonMutator(ctx context.Context, root structvar.View, opts runPythonMutatorOpts) (*config.Root, diag.Diagnostics) {
	inputPath := filepath.Join(opts.cacheDir, "input.json")
	outputPath := filepath.Join(opts.cacheDir, "output.json")
	diagnosticsPath := filepath.Join(opts.cacheDir, "diagnostics.json")
	locationsPath := filepath.Join(opts.cacheDir, "locations.json")

	args := []string{
		opts.pythonPath,
		"-m",
		"databricks.bundles.build",
		"--phase",
		string(m.phase),
		"--input",
		inputPath,
		"--output",
		outputPath,
		"--diagnostics",
		diagnosticsPath,
	}

	if opts.loadLocations {
		args = append(args, "--locations", locationsPath)
	}

	if err := writeInputFile(inputPath, root); err != nil {
		return nil, diag.Errorf("failed to write input file: %s", err)
	}

	stderrBuf := bytes.Buffer{}
	stderrWriter := io.MultiWriter(
		newLogWriter(ctx, "stderr: "),
		&stderrBuf,
	)
	stdoutWriter := newLogWriter(ctx, "stdout: ")

	_, processErr := process.Background(
		ctx,
		args,
		process.WithDir(opts.bundleRootPath),
		process.WithStderrWriter(stderrWriter),
		process.WithStdoutWriter(stdoutWriter),
		process.WithEnvs(opts.authEnv),
	)
	if processErr != nil {
		logger.Debugf(ctx, "python mutator process failed: %s", processErr)
	}

	pythonDiagnostics, pythonDiagnosticsErr := loadDiagnosticsFile(diagnosticsPath)
	if pythonDiagnosticsErr != nil {
		logger.Debugf(ctx, "failed to load diagnostics: %s", pythonDiagnosticsErr)
	}

	// if diagnostics file exists, it gives the most descriptive errors
	// if there is any error, we treat it as fatal error, and stop processing
	if pythonDiagnostics.HasError() {
		return nil, pythonDiagnostics
	}

	// process can fail without reporting errors in diagnostics file or creating it, for instance,
	// venv doesn't have 'databricks-bundles' library installed
	if processErr != nil {
		diagnostic := diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("python mutator process failed: %q, use --debug to enable logging", processErr),
			Detail:   explainProcessErr(ctx, stderrBuf.String()),
		}

		return nil, diag.Diagnostics{diagnostic}
	}

	// or we can fail to read diagnostics file, that should always be created
	if pythonDiagnosticsErr != nil {
		return nil, diag.Errorf("failed to load diagnostics: %s", pythonDiagnosticsErr)
	}

	locations, err := loadLocationsFile(opts.bundleRootPath, locationsPath)
	if err != nil {
		return nil, diag.Errorf("failed to load locations: %s", err)
	}

	output, outputDiags := loadOutputFile(opts.bundleRootPath, outputPath, locations)
	pythonDiagnostics = pythonDiagnostics.Extend(outputDiags)
	if pythonDiagnostics.HasError() {
		return nil, pythonDiagnostics
	}

	// we pass through pythonDiagnostic because it contains warnings
	return output, pythonDiagnostics
}

const pythonInstallExplanation = `Ensure that 'databricks-bundles' is installed in Python environment:

  $ .venv/bin/pip install databricks-bundles

If using a virtual environment, ensure it is specified as the venv_path property in databricks.yml,
or activate the environment before running CLI commands:

  experimental:
    python:
      venv_path: .venv
`

// explainProcessErr provides additional explanation for common errors.
// It's meant to be the best effort, and not all errors are covered.
// Output should be used only used for error reporting.
func explainProcessErr(ctx context.Context, stderr string) string {
	// implemented in cpython/Lib/runpy.py and portable across Python 3.x, including pypy
	if strings.Contains(stderr, "Error while finding module specification for 'databricks.bundles.build'") {
		summary := cmdio.Cyan(ctx, "Explanation: ") + "'databricks-bundles' library is not installed in the Python environment.\n"

		return stderr + "\n" + summary + "\n" + pythonInstallExplanation
	}

	return stderr
}

func writeInputFile(inputPath string, input structvar.View) error {
	// we need to marshal the configuration tree instead of bundle.Config to JSON to
	// support non-string fields assigned with bundle variables
	rootConfigJson, err := json.Marshal(input.AsAny())
	if err != nil {
		return fmt.Errorf("failed to marshal input: %w", err)
	}

	return os.WriteFile(inputPath, rootConfigJson, 0o600)
}

// loadLocationsFile loads locations.json containing source locations for generated YAML.
func loadLocationsFile(bundleRoot, locationsPath string) (*pythonLocations, error) {
	locationsFile, err := os.Open(locationsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return newPythonLocations(), nil
	} else if err != nil {
		return nil, fmt.Errorf("failed to open locations file: %w", err)
	}

	defer locationsFile.Close()

	return parsePythonLocations(bundleRoot, locationsFile)
}

func loadOutputFile(rootPath, outputPath string, locations *pythonLocations) (*config.Root, diag.Diagnostics) {
	outputFile, err := os.Open(outputPath)
	if err != nil {
		return nil, diag.FromErr(fmt.Errorf("failed to open output file: %w", err))
	}

	defer outputFile.Close()

	return loadOutput(rootPath, outputFile, locations)
}

func loadOutput(rootPath string, outputFile io.Reader, locations *pythonLocations) (*config.Root, diag.Diagnostics) {
	// we need absolute path because later parts of pipeline assume all paths are absolute
	// and this file will be used as location to resolve relative paths.
	//
	// virtualPath has to stay in bundleRootPath, because locations outside root path are not allowed:
	//
	//   Error: path /var/folders/.../python/dist/*.whl is not contained in bundle root path
	//
	// for that, we pass virtualPath instead of outputPath as file location
	virtualPath, err := filepath.Abs(filepath.Join(rootPath, generatedFileName))
	if err != nil {
		return nil, diag.FromErr(fmt.Errorf("failed to get absolute path: %w", err))
	}

	node, err := structvar.ParseYAML(outputFile)
	if err != nil {
		return nil, diag.FromErr(fmt.Errorf("failed to parse output file: %w", err))
	}

	// Python code can produce a duplicate key: json.dump writes the keys 1 and "1"
	// of one dict as the same string.
	dupDiags := pythonDuplicateKeyWarnings(structvar.DuplicateKeyWarnings(virtualPath, node), locations)

	// The output has locations as if it comes from the generated YAML file; earlier we
	// loaded locations.json with source locations in Python code.
	root, diags, err := config.LoadFromNode(virtualPath, node, mergePythonLocations(locations))
	if err != nil {
		return nil, dupDiags.Extend(diag.FromErr(fmt.Errorf("failed to parse output file: %w", err)))
	}

	// warnings shouldn't happen because output should be already normalized
	// when it happens, it's a bug in the mutator, and should be treated as an error
	strictDiags := diag.Diagnostics{}
	for _, d := range diags {
		if d.Severity == diag.Warning {
			d.Severity = diag.Error
		}
		strictDiags = strictDiags.Append(d)
	}
	// json.dump writes float("inf") and float("nan") as Infinity and NaN, which decode to
	// non-finite numbers in numeric fields.
	strictDiags = strictDiags.Extend(config.NonFiniteFloatErrors(root.View(), nil))

	return root, strictDiags.Extend(dupDiags)
}

// pythonDuplicateKeyWarnings points duplicate key warnings at the Python code
// that defined the value, instead of the generated output, which is deleted.
func pythonDuplicateKeyWarnings(diags diag.Diagnostics, locations *pythonLocations) diag.Diagnostics {
	for i, d := range diags {
		d.Detail = "Python code wrote the key twice to one mapping, for example as the keys 1 and \"1\" of a dict. A future release will reject duplicate keys."
		d.Locations = removeVirtualLocations(d.Locations)
		if len(d.Paths) == 1 && d.Paths[0] != nil {
			if key, ok := d.Paths[0].StringKey(); ok {
				// The position of the first key is in the generated output too.
				d.Summary = fmt.Sprintf("duplicate key %q; the last value is used", key)
				if loc, ok := findPythonLocation(locations, d.Paths[0]); ok {
					d.Locations = []diag.Location{loc}
				}
			}
		}
		diags[i] = d
	}
	return diags
}

// loadDiagnosticsFile loads diagnostics from a file.
//
// It contains a list of warnings and errors that we should print to users.
//
// If the file doesn't exist, we return an error. We expect the file to always be
// created by the Python mutator, and it's absence means there are integration problems,
// and the diagnostics file was lost. If we treat non-existence as an empty diag.Diagnostics
// we risk loosing errors and warnings.
func loadDiagnosticsFile(path string) (diag.Diagnostics, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open diagnostics file: %w", err)
	}

	defer file.Close()

	return parsePythonDiagnostics(file)
}

// detectExecutable lookups Python interpreter in virtual environment, or if not set, in PATH.
// A relative venvPath is relative to the bundle root, not to the current directory,
// because bundle commands can run from any directory inside the bundle.
// The returned path is absolute: the interpreter runs with the bundle root as its working
// directory, where a path relative to the current directory would not resolve.
func detectExecutable(ctx context.Context, bundleRootPath, venvPath string) (string, error) {
	if venvPath == "" {
		interpreter, err := python.DetectExecutable(ctx)
		if err != nil {
			return "", err
		}

		return interpreter, nil
	}

	if isRelativeToBundleRoot(venvPath) {
		venvPath = filepath.Join(bundleRootPath, venvPath)
	}

	interpreter, err := python.DetectVEnvExecutable(venvPath)
	if err != nil {
		return "", err
	}

	return filepath.Abs(interpreter)
}

// isRelativeToBundleRoot reports whether path can be joined with the bundle root.
// Windows paths that are not absolute but still name a drive (C:venv) or the root
// of the current drive (\venv) keep their meaning.
func isRelativeToBundleRoot(path string) bool {
	return !filepath.IsAbs(path) && filepath.VolumeName(path) == "" && !strings.HasPrefix(filepath.ToSlash(path), "/")
}

// checkEmptyResourceKeys rejects resources that Python code added under an empty
// key. YAML keys are rejected for it in ProcessStaticResources, which runs before
// Python; without this check such a key passes validate and fails in plan. Unlike "."
// or "[", it is an error even with b.AllowStarInResourceKey: plan never accepted such a
// key, so no deployed resource has one. Only resource keys are checked: an empty key
// deeper down, such as a tag name, is valid configuration.
func checkEmptyResourceKeys(root *config.Root) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, group := range root.Resources.AllResources() {
		if _, ok := group.Resources[""]; !ok {
			continue
		}
		p := structpath.NewPath(nil, "resources", group.Description.PluralName, "")
		diags = diags.Append(diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   "resource key must not be empty",
			Detail:    validate.RenameResourceKeyDetail,
			Locations: root.GetLocationsOfExact(p),
			Paths:     []*structpath.PathNode{p},
		})
	}
	return diags
}
