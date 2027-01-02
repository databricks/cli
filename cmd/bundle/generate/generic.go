package generate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/cli/cmd/bundle/deployment"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"go.yaml.in/yaml/v4"
)

// idFlag is the lookup flag of the generic command. Registered generators that
// named theirs differently accept it as an alias (see generatorIDFlags).
const idFlag = "existing-id"

// generatorIDFlags names the lookup flag of the registered generators that do
// not call it idFlag.
var generatorIDFlags = map[string]string{
	"apps":      "existing-app-name",
	"jobs":      "existing-job-id",
	"pipelines": "existing-pipeline-id",
}

// notGenerated lists the resource keys without a generate command: job runs are
// triggered rather than imported, and snapshots are internal. Postgres catalogs and
// synced tables are read back without their spec, so there is no configuration to
// write. The others have engine state that does not map onto their configuration
// yet, so readResource would reject every one; a secret's read would also fetch its
// value. Every other type in dresources.SupportedResources without a registered
// generator gets the generic command, which does not download files or watch like
// the registered ones do.
var notGenerated = map[string]bool{
	"job_runs":                     true,
	"internal_immutable_snapshots": true,
	"postgres_catalogs":            true,
	"postgres_synced_tables":       true,
	"genie_agents":                 true,
	"secret_scopes":                true,
	"secrets":                      true,
	"vector_search_indexes":        true,
}

// quotedFields are the keys of the string maps in the generic types. Their values are
// written double-quoted, as the job and pipeline generators do, so a value such as
// True or NULL stays a string rather than loading as a bool or null.
var quotedFields = map[string]yaml.Style{
	"custom_tags":      yaml.DoubleQuotedStyle,
	"environment_vars": yaml.DoubleQuotedStyle,
	"options":          yaml.DoubleQuotedStyle,
	"pg_settings":      yaml.DoubleQuotedStyle,
	"properties":       yaml.DoubleQuotedStyle,
	"spark_conf":       yaml.DoubleQuotedStyle,
	"spark_env_vars":   yaml.DoubleQuotedStyle,
	"tags":             yaml.DoubleQuotedStyle,
}

// referenceableKey matches the resource keys a ${resources.<group>.<key>} reference can
// name. The CLI links permissions, grants and the resources in a bundle catalog or schema
// to theirs with such a reference (validate.ReferenceableResourceKeys).
var referenceableKey = regexp.MustCompile(`^` + dynvar.BaseVarDef + `$`)

// aliasFlag makes --alias parse as --name on cmd. pflag resolves names through the
// normalize function, so the flag keeps its own name in help and in the required
// flag check.
func aliasFlag(cmd *cobra.Command, alias, name string) {
	cmd.Flags().SetNormalizeFunc(func(f *pflag.FlagSet, n string) pflag.NormalizedName {
		if n == alias {
			return pflag.NormalizedName(name)
		}
		return pflag.NormalizedName(n)
	})
}

// resourceOptions carries the flag values of a generic generate subcommand.
type resourceOptions struct {
	id        string
	key       string
	configDir string
	force     bool
}

func newResourceCommand(group string, desc resources.ResourceDescription) *cobra.Command {
	var opts resourceOptions
	var bind bool

	use := strings.ReplaceAll(desc.SingularName, "_", "-")
	title := strings.ToLower(desc.SingularTitle)
	cmd := &cobra.Command{
		Use:   use,
		Short: "Generate bundle configuration for " + article(title) + " " + title,
		Long: fmt.Sprintf(`Generate bundle configuration for an existing %s.

The %s is read from the workspace and written as a bundle resource to
<config-dir>/<key>.%s.yml so that you can deploy it to other targets or manage
it as code. A relative <config-dir> starts at the bundle root. Its permissions
and grants are not included. --existing-id takes the identifier that
"databricks bundle deployment bind" uses for this resource type.

The key must not be used by another resource or script of the bundle. Only the
YAML configuration of the selected target is checked, so make sure no other
target and no Python code defines a resource with the same key.

Example:
  databricks bundle generate %s --existing-id ID --key my_%s`,
			title, title, desc.SingularName, use, desc.SingularName),
	}

	cmd.Flags().StringVar(&opts.id, idFlag, "", "ID of the "+title+" to generate configuration for")
	cmd.MarkFlagRequired(idFlag)
	cmd.Flags().StringVarP(&opts.configDir, "config-dir", "d", "resources", `directory to write the configuration to, relative to the bundle root`)
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, `force overwrite existing files in the output directory`)
	cmd.Flags().BoolVarP(&bind, "bind", "b", false, `automatically bind the generated resource to the existing resource`)
	cmd.Flags().MarkHidden("bind")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := logdiag.InitContext(cmd.Context())
		cmd.SetContext(ctx)

		b := root.MustConfigureBundle(cmd)
		if b == nil || logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		opts.key = cmd.Flag("key").Value.String()
		key, err := generateResource(ctx, b, group, desc, opts)
		if err != nil {
			return err
		}

		if bind {
			// checkResourceKey found no other YAML definition of the key, so bind would find
			// only one the generated file does not hold, such as one from Python code.
			filename := resourceFilename(b, desc, opts.configDir, key)
			abs, err := filepath.Abs(filename)
			if err != nil || !b.IsFileIncluded(abs) {
				return fmt.Errorf("cannot bind: %s is not included in the bundle; add it to the 'include' section and run \"databricks bundle deployment bind %s %s\"", filepath.ToSlash(filename), key, opts.id)
			}
			return deployment.BindResource(cmd, key, opts.id, true, false, true)
		}
		return nil
	}

	return cmd
}

// generateResource reads the resource, writes it as <configDir>/<key>.<type>.yml under
// the bundle root, and returns the resource key it used.
func generateResource(ctx context.Context, b *bundle.Bundle, group string, desc resources.ResourceDescription, opts resourceOptions) (string, error) {
	resource, err := readResource(ctx, b.WorkspaceClient(ctx), group, opts.id)
	if err != nil {
		return "", err
	}

	key := opts.key
	if key == "" {
		// Types named by their ID (postgres branches, materialization sets) have no
		// name in config; their ID names them instead.
		name := resource.GetName()
		if name == "" {
			name = opts.id
		}
		key, err = resourceKeyFromName(name)
		if err != nil {
			return "", err
		}
	}

	filename := resourceFilename(b, desc, opts.configDir, key)
	err = checkResourceKey(b, group, key, filename)
	if err != nil {
		return "", err
	}

	v, err := generate.ConvertResourceToValue(group, resource)
	if err != nil {
		return "", err
	}

	result := map[string]dyn.Value{
		"resources": dyn.V(map[string]dyn.Value{
			group: dyn.V(map[string]dyn.Value{
				key: v,
			}),
		}),
	}
	err = yamlsaver.NewSaverWithStyle(quotedFields).SaveAsYAML(result, filename, opts.force)
	if err != nil {
		return "", err
	}

	cmdio.LogString(ctx, desc.SingularTitle+" configuration successfully saved to "+filepath.ToSlash(filename))
	if missing := generate.MissingInputOnlyFields(group, v); len(missing) > 0 {
		logdiag.LogDiag(ctx, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Generated configuration leaves out fields the workspace does not return",
			Detail: fmt.Sprintf("The workspace accepts these fields but never returns them, so %s does not set them:\n  %s\n"+
				"Add the ones the %s uses before deploying it to another target.",
				filepath.ToSlash(filename), strings.Join(missing, "\n  "), strings.ToLower(desc.SingularTitle)),
		})
	}
	if c, ok := resource.(*resources.Cluster); ok && len(c.Libraries) > 0 {
		libraries := make([]string, 0, len(c.Libraries))
		for _, l := range c.Libraries {
			data, err := json.Marshal(l)
			if err != nil {
				return "", err
			}
			libraries = append(libraries, string(data))
		}
		logdiag.LogDiag(ctx, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Generated configuration leaves out the cluster's libraries",
			Detail: fmt.Sprintf("The cluster also reports the libraries job runs installed on it, so %s sets none. It reports:\n  %s\n"+
				"Add the ones the cluster needs before deploying it to another target.",
				filepath.ToSlash(filename), strings.Join(libraries, "\n  ")),
		})
	}
	if loadsPythonResources(b) {
		logdiag.LogDiag(ctx, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Resource keys defined in Python code are not checked",
			Detail: fmt.Sprintf("The bundle loads resources from Python code, which generate does not run. If one of them also uses the key %q, "+
				"loading the bundle fails once %s is included, or \"databricks bundle deployment bind\" binds that resource instead. "+
				"Run generate again with --key to choose another key.",
				key, filepath.ToSlash(filename)),
		})
	}
	warnIfNotIncluded(ctx, b, filename)
	return key, nil
}

// resourceFilename is where the generated configuration of key goes: <configDir>/<key>.<type>.yml,
// with a relative configDir under the bundle root.
func resourceFilename(b *bundle.Bundle, desc resources.ResourceDescription, configDir, key string) string {
	if !filepath.IsAbs(configDir) {
		configDir = filepath.Join(b.BundleRootPath, configDir)
	}
	return filepath.Join(configDir, key+"."+desc.SingularName+".yml")
}

// loadsPythonResources reports whether the bundle names Python functions that load
// resources, which only the initialize phase runs.
func loadsPythonResources(b *bundle.Bundle) bool {
	if len(b.Config.Python.Resources) > 0 {
		return true
	}
	return b.Config.Experimental != nil && len(b.Config.Experimental.Python.Resources) > 0
}

// checkResourceKey rejects a key the generated file cannot use: one a ${resources...}
// reference cannot name (a path separator would write outside the config directory, a "."
// makes a different resource path, and a key such as cat_ fails to deploy once grants or
// resources in the catalog link to it), or one another resource or script of the bundle
// already has. That definition would fail validation once the file is included, and
// --bind would bind it instead of the generated one until then. Generating into the file
// that already defines the key replaces it. Only the YAML configuration of the selected
// target is loaded here, so keys of other targets and of Python code are not checked.
func checkResourceKey(b *bundle.Bundle, group, key, filename string) error {
	if !referenceableKey.MatchString(key) {
		return fmt.Errorf("resource key %q can only contain letters, digits, \"_\" and \"-\", starting with a letter, digit or \"_\" and ending with a letter or digit; use --key to set another", key)
	}

	abs, err := filepath.Abs(filename)
	if err != nil {
		return err
	}
	root := b.Config.Value()
	paths := []dyn.Path{dyn.NewPath(dyn.Key("scripts"), dyn.Key(key))}
	if m, ok := root.Get("resources").AsMap(); ok {
		for _, pair := range m.Pairs() {
			paths = append(paths, dyn.NewPath(dyn.Key("resources"), dyn.Key(pair.Key.MustString()), dyn.Key(key)))
		}
	}
	for _, p := range paths {
		v, err := dyn.GetByPath(root, p)
		if err != nil || !v.IsValid() {
			continue
		}
		// A relative bundle root (DATABRICKS_BUNDLE_ROOT=..) loads files at relative locations.
		if p[0].Key() == "resources" && p[1].Key() == group {
			defined, err := filepath.Abs(v.Location().File)
			if err == nil && defined == abs {
				continue
			}
		}
		return fmt.Errorf("resource key %q is already used by %s at %s; use --key to set another", key, p, v.Location())
	}
	return nil
}

// readResource reads a resource through its deployment-engine adapter and maps the
// engine state onto the bundle resource type via JSON. The mapping is only trusted
// when feeding the result back through PrepareState reproduces the state; a type
// whose state is shaped differently from its configuration (secret scopes, for
// example) is rejected instead of being written as YAML that would not deploy.
func readResource(ctx context.Context, w *databricks.WorkspaceClient, group, id string) (config.ConfigResource, error) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources[group], group, w)
	if err != nil {
		return nil, err
	}
	remote, err := adapter.DoRead(ctx, id)
	if err != nil {
		return nil, err
	}
	state, err := adapter.RemapState(remote)
	if err != nil {
		return nil, err
	}

	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	resource := reflect.New(adapter.InputConfigType().Elem()).Interface().(config.ConfigResource)
	err = json.Unmarshal(data, resource)
	if err != nil {
		return nil, err
	}

	again, err := adapter.PrepareState(resource)
	if err != nil {
		return nil, err
	}
	// Config never sets the internal ID (schema_id, volume_id); a deploy records it
	// from the remote object the same way.
	err = adapter.RecordInternalID(again, remote)
	if err != nil {
		return nil, err
	}
	check, err := json.Marshal(again)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(data, check) {
		return nil, fmt.Errorf("generating %s is not supported yet: the deployment engine state does not map onto bundle configuration", group)
	}

	// A single-user cluster created without a user reads back its creator, which a deploy
	// to another target would pin the cluster to. Any other user, group or service
	// principal was chosen, and leaving it out would change who the cluster runs as.
	if c, ok := resource.(*resources.Cluster); ok {
		if r, ok := remote.(*dresources.ClusterRemote); ok && c.SingleUserName == r.CreatorUserName {
			c.SingleUserName = ""
			c.ForceSendFields = slices.DeleteFunc(c.ForceSendFields, func(f string) bool { return f == "SingleUserName" })
		}
	}
	return resource, nil
}

// article picks the indefinite article for a lowercase title such as "experiment".
func article(title string) string {
	switch title[0] {
	case 'a', 'e', 'i', 'o', 'u':
		return "an"
	}
	return "a"
}
