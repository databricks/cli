package template

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/jsonschema"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
)

const (
	libraryDirName  = "library"
	templateDirName = "template"
	schemaFileName  = "databricks_template_schema.json"
)

// InitResult describes what a template materialized. It is reported by
// `bundle init -o json`.
//
// The field names are part of the CLI's JSON output contract; renaming one is a
// breaking change for callers. New fields must be additive so that consumers
// tolerate older CLI versions that do not emit them.
type InitResult struct {
	// The files the template wrote, relative to the output directory,
	// slash-separated and sorted. Files removed by a {{skip}} directive are not
	// listed.
	//
	// The paths are relative rather than absolute, and slash-separated rather
	// than OS-specific, so that the contract is identical for the local and
	// workspace filers.
	Outputs []string `json:"outputs"`
}

type Writer interface {
	// Configure the writer with:
	// 1. The path to the config file (if any) that contains input values for the
	// template.
	// 2. The output directory where the template will be materialized.
	Configure(ctx context.Context, configPath, outputDir string) error

	// Materialize the template to the local file system.
	Materialize(ctx context.Context, r Reader) error

	// WriteLocalBundleMarkers writes an empty .databricks/.local_bundle next to
	// each databricks.yml that Materialize wrote to the workspace on DBR outside
	// a Git folder. It does nothing for plain Git copies or off DBR. It must be
	// called after a successful Materialize.
	WriteLocalBundleMarkers(ctx context.Context)

	// Log telemetry for the template initialization event.
	LogTelemetry(ctx context.Context)

	// InitResult returns what the template materialized. It must be called after
	// a successful Materialize.
	InitResult() *InitResult
}

type defaultWriter struct {
	name        TemplateName
	configPath  string
	outputDir   string
	outputFiler filer.Filer

	// Internal state
	config   *config
	renderer *renderer
}

func constructOutputFiler(ctx context.Context, outputDir string) (filer.Filer, error) {
	outputDir, err := filepath.Abs(outputDir)
	if err != nil {
		return nil, err
	}

	// If the CLI is running on DBR and we're writing to the workspace file system,
	// use the extension-aware workspace filesystem filer to instantiate the template.
	//
	// It is not possible to write notebooks through the workspace filesystem's FUSE mount.
	// Therefore this is the only way we can initialize templates that contain notebooks
	// when running the CLI on DBR and initializing a template to the workspace.
	//
	if strings.HasPrefix(outputDir, "/Workspace/") && dbr.RunsOnRuntime(ctx) {
		return filer.NewWorkspaceFilesExtensionsClient(cmdctx.WorkspaceClient(ctx), outputDir)
	}

	return filer.NewLocalClient(outputDir)
}

func (tmpl *defaultWriter) Configure(ctx context.Context, configPath, outputDir string) error {
	tmpl.configPath = configPath

	outputFiler, err := constructOutputFiler(ctx, outputDir)
	if err != nil {
		return err
	}

	tmpl.outputDir = outputDir
	tmpl.outputFiler = outputFiler
	return nil
}

func (tmpl *defaultWriter) promptForInput(ctx context.Context, reader Reader) error {
	schema, readerFs, err := reader.LoadSchemaAndTemplateFS(ctx)
	if err != nil {
		return err
	}

	tmpl.config, err = newConfigFromSchema(ctx, schema)
	if err != nil {
		return err
	}

	if plain, ok := readerFs.(plainGitFS); ok {
		tmpl.name = Custom
		if tmpl.configPath != "" {
			return errors.New("--config-file cannot be used with a plain Git directory: it has no template inputs")
		}
		var prefix string
		if tmpl.outputDir == "" {
			prefix, err = plainGitDirectoryName(plain.gitURL, plain.templateDir)
			if err != nil {
				return err
			}
		}
		tmpl.renderer, err = newRenderer(ctx, tmpl.config.values, nil, readerFs, templateDirName, libraryDirName)
		if err != nil {
			return err
		}
		tmpl.renderer.plainPrefix = prefix
		return nil
	}

	// Read and assign config values from file
	if tmpl.configPath != "" {
		err = tmpl.config.assignValuesFromFile(tmpl.configPath)
		if err != nil {
			return err
		}
	}

	helpers := loadHelpers(ctx)
	tmpl.renderer, err = newRenderer(ctx, tmpl.config.values, helpers, readerFs, templateDirName, libraryDirName)
	if err != nil {
		return err
	}
	tmpl.renderer.workspace, err = loadWorkspaceContext(ctx, tmpl.config.schema)
	if err != nil {
		return err
	}

	// Print welcome message
	welcome := tmpl.config.schema.WelcomeMessage
	if welcome != "" {
		welcome, err = tmpl.renderer.executeTemplate(welcome)
		if err != nil {
			return err
		}
		cmdio.LogString(ctx, welcome)
	}

	// Prompt user for any missing config values. Assign default values if
	// terminal is not TTY
	err = tmpl.config.promptOrAssignDefaultValues(tmpl.renderer)
	if err != nil {
		return err
	}
	return tmpl.config.validate()
}

func (tmpl *defaultWriter) printSuccessMessage(ctx context.Context) error {
	success := tmpl.config.schema.SuccessMessage
	if success == "" {
		cmdio.LogString(ctx, "✨ Successfully initialized template")
		return nil
	}

	success, err := tmpl.renderer.executeTemplate(success)
	if err != nil {
		return err
	}
	cmdio.LogString(ctx, success)
	return nil
}

func (tmpl *defaultWriter) Materialize(ctx context.Context, reader Reader) error {
	err := tmpl.promptForInput(ctx, reader)
	if err != nil {
		return err
	}

	// Walk the template file tree and compute in-memory representations of the
	// output files.
	err = tmpl.renderer.walk()
	if err != nil {
		return err
	}

	// Flush the output files to disk.
	err = tmpl.renderer.persistToDisk(ctx, tmpl.outputFiler)
	if err != nil {
		return err
	}

	return tmpl.printSuccessMessage(ctx)
}

// Deploys never sync .databricks, so outside a Git folder this marker tells a
// bundle the user authors from a deployed copy of its databricks.yml.
const localBundleMarker = ".databricks/.local_bundle"

// The marker is not a template file, so it is not listed in the InitResult
// outputs. It is only a hint for the workspace, so failing to write it does not
// fail the init.
func (tmpl *defaultWriter) WriteLocalBundleMarkers(ctx context.Context) {
	if !dbr.RunsOnRuntime(ctx) || tmpl.renderer.plain {
		return
	}

	outputDir, err := filepath.Abs(tmpl.outputDir)
	if err != nil || !strings.HasPrefix(outputDir, "/Workspace/") {
		return
	}

	for _, relPath := range tmpl.renderer.persistedPaths {
		if path.Base(relPath) != "databricks.yml" {
			continue
		}

		// Only the workspace's own Git folders count, not a .git checkout in a
		// plain folder, so this skips the .git fallback of FetchRepositoryInfo.
		bundleRoot := path.Dir(relPath)
		info, err := git.FetchRepositoryInfoAPI(ctx, path.Join(outputDir, bundleRoot), cmdctx.WorkspaceClient(ctx))
		if err != nil {
			log.Warnf(ctx, "failed to check whether %s is in a Git folder: %s", bundleRoot, err)
			continue
		}
		if info.WorktreeRoot != "" {
			continue
		}

		markerPath := path.Join(bundleRoot, localBundleMarker)
		err = tmpl.outputFiler.Write(ctx, markerPath, strings.NewReader(""), filer.OverwriteIfExists, filer.CreateParentDirectories)
		if err != nil {
			log.Warnf(ctx, "failed to write %s: %s", markerPath, err)
		}
	}
}

func (tmpl *defaultWriter) InitResult() *InitResult {
	outputs := slices.Clone(tmpl.renderer.persistedPaths)
	slices.Sort(outputs)

	return &InitResult{Outputs: outputs}
}

func (tmpl *defaultWriter) LogTelemetry(ctx context.Context) {
	telemetry.Log(ctx, protos.DatabricksCliLog{
		BundleInitEvent: &protos.BundleInitEvent{
			BundleUuid:   bundleUuid,
			TemplateName: string(tmpl.name),
		},
	})
}

type writerWithFullTelemetry struct {
	defaultWriter
}

func (tmpl *writerWithFullTelemetry) LogTelemetry(ctx context.Context) {
	telemetry.Log(ctx, protos.DatabricksCliLog{
		BundleInitEvent: &protos.BundleInitEvent{
			BundleUuid:       bundleUuid,
			TemplateName:     string(tmpl.name),
			TemplateEnumArgs: tmpl.templateEnumArgs(),
		},
	})
}

// templateEnumArgs returns the enum and boolean input values to report in
// telemetry, sorted by key for deterministic output.
func (tmpl *writerWithFullTelemetry) templateEnumArgs() []protos.BundleInitTemplateEnumArg {
	var args []protos.BundleInitTemplateEnumArg
	for k, v := range tmpl.config.values {
		s := tmpl.config.schema.Properties[k]

		switch {
		case s.Type == jsonschema.BooleanType:
			args = append(args, protos.BundleInitTemplateEnumArg{
				Key:   k,
				Value: strconv.FormatBool(v.(bool)),
			})

		case len(s.Enum) > 0:
			// Enum values may be strings, integers or numbers depending on the
			// schema, so format by value rather than asserting a string type.
			args = append(args, protos.BundleInitTemplateEnumArg{
				Key:   k,
				Value: fmt.Sprint(v),
			})

		default:
			// Do nothing
			// We only log enum or boolean values

		}
	}

	// Sort the arguments by key for deterministic telemetry logging
	slices.SortFunc(args, func(a, b protos.BundleInitTemplateEnumArg) int {
		return cmp.Compare(a.Key, b.Key)
	})

	return args
}
