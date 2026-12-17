package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/jsonschema"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// interpolationPattern builds a JSON Schema regex for ${prefix.path...} references.
// Path segments use [dynvar.BaseVarDef]; unlike the runtime matcher in ref.go, this
// requires a fixed prefix (var, resources, ...) and at least one ".segment" after it.
func interpolationPattern(s string) string {
	return fmt.Sprintf(`\$\{(%s(\.%s(\[[0-9]+\])*)+)\}`, s, dynvar.BaseVarDef)
}

func addInterpolationPatterns(typ reflect.Type, s jsonschema.Schema) jsonschema.Schema {
	if typ == reflect.TypeFor[config.Root]() || typ == reflect.TypeFor[variable.Variable]() {
		return s
	}

	// The variables block in a target override allows for directly specifying
	// the value of the variable.
	if typ == reflect.TypeFor[variable.TargetVariable]() {
		return jsonschema.Schema{
			AnyOf: []jsonschema.Schema{
				// We keep the original schema so that autocomplete suggestions
				// continue to work.
				s,
				// All values are valid for a variable value, be it primitive types
				// like string/bool or complex ones like objects/arrays. Thus we override
				// the schema to allow all valid JSON values.
				{},
			},
		}
	}

	// Allows using variables in enum fields
	if s.Type == jsonschema.StringType && s.Enum != nil {
		return jsonschema.Schema{
			OneOf: []jsonschema.Schema{
				s,
				{
					Type:    jsonschema.StringType,
					Pattern: interpolationPattern("var"),
				},
			},
		}
	}

	switch s.Type {
	case jsonschema.ArrayType, jsonschema.ObjectType:
		// arrays and objects can have complex variable values specified.
		return jsonschema.Schema{
			// OneOf is used because we don't expect more than 1 match and schema-based auto-complete works better with OneOf
			OneOf: []jsonschema.Schema{
				s,
				{
					Type:    jsonschema.StringType,
					Pattern: interpolationPattern("var"),
				},
			},
		}
	case jsonschema.IntegerType, jsonschema.NumberType, jsonschema.BooleanType:
		// primitives can have variable values, or references like ${bundle.xyz}
		// or ${workspace.xyz}
		return jsonschema.Schema{
			OneOf: []jsonschema.Schema{
				s,
				{Type: jsonschema.StringType, Pattern: interpolationPattern("resources")},
				{Type: jsonschema.StringType, Pattern: interpolationPattern("bundle")},
				{Type: jsonschema.StringType, Pattern: interpolationPattern("workspace")},
				{Type: jsonschema.StringType, Pattern: interpolationPattern("artifacts")},
				{Type: jsonschema.StringType, Pattern: interpolationPattern("var")},
			},
		}
	default:
		return s
	}
}

func removeJobsFields(typ reflect.Type, s jsonschema.Schema) jsonschema.Schema {
	switch typ {
	case reflect.TypeFor[resources.Job]():
		// This field has been deprecated in jobs API v2.1 and is always set to
		// "MULTI_TASK" in the backend. We should not expose it to the user.
		delete(s.Properties, "format")

		// These fields are only meant to be set by the DABs client (ie the CLI)
		// and thus should not be exposed to the user. These are used to annotate
		// jobs that were created by DABs.
		delete(s.Properties, "deployment")
		delete(s.Properties, "edit_mode")

	case reflect.TypeFor[resources.JobRun]():
		// CLI-managed; not user-configurable.
		delete(s.Properties, "idempotency_token")

	case reflect.TypeFor[jobs.GitSource]():
		// These fields are readonly and are not meant to be set by the user.
		delete(s.Properties, "job_source")
		delete(s.Properties, "git_snapshot")

	default:
		// Do nothing
	}

	return s
}

func removePipelineFields(typ reflect.Type, s jsonschema.Schema) jsonschema.Schema {
	switch typ {
	case reflect.TypeFor[resources.Pipeline]():
		// Even though DABs supports this field, TF provider does not. Thus, we
		// should not expose it to the user.
		delete(s.Properties, "dry_run")

		// These fields are only meant to be set by the DABs client (ie the CLI)
		// and thus should not be exposed to the user. These are used to annotate
		// pipelines that were created by DABs.
		delete(s.Properties, "deployment")
	default:
		// Do nothing
	}

	return s
}

// removeDeploymentFields strips deployment_id and version_id from the job and
// pipeline deployment blocks. The CLI sets these to track the bundle
// deployment in the Deployment Metadata Service; they are not user-configurable,
// so they must not appear in the JSON schema or the generated annotation files.
// The parent "deployment" block is already removed from the Job and Pipeline
// schemas (see removeJobsFields / removePipelineFields); this removes the fields
// from the JobDeployment / PipelineDeployment type definitions themselves.
func removeDeploymentFields(typ reflect.Type, s jsonschema.Schema) jsonschema.Schema {
	switch typ {
	case reflect.TypeFor[jobs.JobDeployment](), reflect.TypeFor[pipelines.PipelineDeployment]():
		delete(s.Properties, "deployment_id")
		delete(s.Properties, "version_id")
	default:
		// Do nothing
	}

	return s
}

// While volume_type is required in the volume create API, DABs automatically sets
// it's value to "MANAGED" if it's not provided. Thus, we make it optional
// in the bundle schema.
func makeVolumeTypeOptional(typ reflect.Type, s jsonschema.Schema) jsonschema.Schema {
	if typ != reflect.TypeFor[resources.Volume]() {
		return s
	}

	var res []string
	for _, r := range s.Required {
		if r != "volume_type" {
			res = append(res, r)
		}
	}
	s.Required = res
	return s
}

// viewConstraints rejects a view or metric view that sets both its inline
// definition and file_path, which ConfigureViewDefinitions rejects too, and a
// metric view definition that is neither a string nor a mapping, and suggests
// the schema binding modes of a view. A schema binding is matched as
// NormalizeSchemaBinding in bundle/sql reads it: in any case, with
// underscores or runs of whitespace between and around words. The binding and
// the definition are constrained in "allOf" rather than in their properties,
// which the Python code generator requires to be references to their types.
func viewConstraints(typ reflect.Type, s jsonschema.Schema) jsonschema.Schema {
	switch typ {
	case reflect.TypeFor[resources.View]():
		s.Not = &jsonschema.Schema{Required: []string{"query", "file_path"}}
		modes := []string{"BINDING", "COMPENSATION", "EVOLUTION", "TYPE EVOLUTION"}
		s.AllOf = append(s.AllOf, jsonschema.Schema{
			Properties: map[string]*jsonschema.Schema{
				"schema_binding": {
					AnyOf: []jsonschema.Schema{
						{Type: jsonschema.StringType, Enum: toAnySlice(modes)},
						{Type: jsonschema.StringType, Pattern: schemaBindingPattern(modes)},
						{Type: jsonschema.StringType, Pattern: `\$\{`},
					},
				},
			},
		})
	case reflect.TypeFor[resources.MetricView]():
		s.Not = &jsonschema.Schema{Required: []string{"spec", "file_path"}}
		// The definition is not modeled, so a mapping is open, but it must be a
		// YAML string or a mapping.
		s.AllOf = append(s.AllOf, jsonschema.Schema{
			Properties: map[string]*jsonschema.Schema{
				"spec": {
					AnyOf: []jsonschema.Schema{
						{Type: jsonschema.StringType},
						{Type: jsonschema.ObjectType},
					},
				},
			},
		})
	}
	return s
}

// schemaBindingPattern matches every string that NormalizeSchemaBinding in
// bundle/sql maps to one of modes.
func schemaBindingPattern(modes []string) string {
	const separator = `[\s_]`
	alternatives := make([]string, len(modes))
	for i, mode := range modes {
		words := strings.Fields(mode)
		for j, word := range words {
			words[j] = foldUpperCase(word)
		}
		alternatives[i] = strings.Join(words, separator+"+")
	}
	return "^" + separator + "*(?:" + strings.Join(alternatives, "|") + ")" + separator + "*$"
}

// upperPreimages maps each ASCII letter to the runes that unicode.ToUpper
// maps to it, such as 'S', 's', and U+017F for 'S'.
var upperPreimages = sync.OnceValue(func() map[rune][]rune {
	m := make(map[rune][]rune)
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if u := unicode.ToUpper(r); u < utf8.RuneSelf {
			m[u] = append(m[u], r)
		}
	}
	return m
})

// foldUpperCase returns a regular expression that matches every string that
// strings.ToUpper maps to the uppercase ASCII string s.
func foldUpperCase(s string) string {
	var b strings.Builder
	for _, c := range s {
		runes := upperPreimages()[c]
		if len(runes) <= 1 {
			b.WriteString(regexp.QuoteMeta(string(c)))
			continue
		}
		b.WriteString("[" + string(runes) + "]")
	}
	return b.String()
}

func toAnySlice[T any](values []T) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}

func removeOutputOnlyFields(typ reflect.Type, s jsonschema.Schema) jsonschema.Schema {
	// Only process object types with properties
	if s.Type != jsonschema.ObjectType || s.Properties == nil {
		return s
	}

	// Collect property names to remove
	var toRemove []string
	for name, prop := range s.Properties {
		// Check if this property is marked as output-only via FieldBehaviors
		if prop.FieldBehaviors != nil {
			if slices.Contains(prop.FieldBehaviors, "OUTPUT_ONLY") {
				toRemove = append(toRemove, name)
			}
		}
	}

	// Remove output-only properties
	for _, name := range toRemove {
		delete(s.Properties, name)

		// Also remove from required list if present
		var newRequired []string
		for _, r := range s.Required {
			if r != name {
				newRequired = append(newRequired, r)
			}
		}
		s.Required = newRequired
	}

	return s
}

func main() {
	if len(os.Args) < 4 {
		fmt.Println("Usage: go run main.go <work-dir> <output-file> <cli-json> [--docs]")
		os.Exit(1)
	}

	// Directory with the annotations file
	workdir := os.Args[1]
	// Output file, where the generated JSON schema will be written to.
	outputFile := os.Args[2]
	// The .codegen/cli.json spec. Its schema graph carries the descriptions,
	// enums and field behaviors the CLI reflects onto its config types.
	cliJSONFile := os.Args[3]

	// When --docs is passed, skip interpolation patterns and add sinceVersion annotations.
	// This generates a schema optimized for documentation.
	docsMode := len(os.Args) >= 5 && os.Args[4] == "--docs"

	generateSchema(workdir, outputFile, cliJSONFile, docsMode)
}

// configTypeGraph builds the type graph for the bundle config root with the
// schema generator's structural field prunes applied, so the annotations file
// only documents fields the generated schema actually contains. Both the
// generator and the detached-annotation test use it to stay in lockstep.
func configTypeGraph() (*typeGraph, error) {
	return newTypeGraph(reflect.TypeFor[config.Root](), removeJobsFields, removePipelineFields)
}

func generateSchema(workdir, outputFile, cliJSONFile string, docsMode bool) {
	annotationsPath := filepath.Join(workdir, "annotations.yml")

	// The cli.json schema graph is keyed by SDK type name (e.g.
	// "jobs.JobSettings"); the annotation parser matches Go SDK types against
	// those keys directly.
	doc, err := clijson.Parse(cliJSONFile)
	if err != nil {
		log.Fatal(err)
	}
	if len(doc.Schemas) == 0 {
		log.Fatalf("no schemas found in %s", cliJSONFile)
	}

	extracted, err := newParser(doc.Schemas).extractAnnotations(reflect.TypeFor[config.Root]())
	if err != nil {
		log.Fatal(err)
	}

	graph, err := configTypeGraph()
	if err != nil {
		log.Fatal(err)
	}

	fromFile, unknown, err := loadAnnotationsFile(annotationsPath, graph)
	if err != nil {
		log.Fatal(err)
	}
	for _, k := range unknown {
		fmt.Printf("Dropping annotation at `%s`: no matching field in the bundle configuration\n", k)
	}

	// fromFile feeds both the merge in newAnnotationHandler and the
	// annotations-file rewrite in syncWithMissingAnnotations, so drop stale
	// placeholders first: a marker upstream now documents would otherwise
	// shadow the real description.
	dropShadowingPlaceholders(fromFile, extracted)

	a, err := newAnnotationHandler(extracted, fromFile)
	if err != nil {
		log.Fatal(err)
	}

	transforms := []func(reflect.Type, jsonschema.Schema) jsonschema.Schema{
		removeJobsFields,
		removePipelineFields,
		removeDeploymentFields,
		makeVolumeTypeOptional,
		viewConstraints,
		a.addAnnotations,
		removeOutputOnlyFields,
	}
	if !docsMode {
		transforms = append(transforms, addInterpolationPatterns)
	}

	// Generate the JSON schema from the bundle Go struct.
	s, err := jsonschema.FromType(reflect.TypeFor[config.Root](), transforms)

	// AdditionalProperties is set to an empty schema to allow non-typed keys used as yaml-anchors
	// Example:
	// some_anchor: &some_anchor
	//   file_path: /some/path/
	// workspace:
	//   <<: *some_anchor
	s.AdditionalProperties = jsonschema.Schema{}

	if err != nil {
		log.Fatal(err)
	}

	// Overwrite the input annotation file, adding missing annotations
	err = a.syncWithMissingAnnotations(annotationsPath, graph)
	if err != nil {
		log.Fatal(err)
	}

	// In docs mode, add sinceVersion annotations by analyzing git history.
	if docsMode {
		sinceVersions, err := computeSinceVersions()
		if err != nil {
			fmt.Printf("Warning: could not compute sinceVersion annotations: %v\n", err)
		} else {
			addSinceVersionToSchema(&s, sinceVersions)
		}
	}

	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		log.Fatal(err)
	}

	// Write the schema descriptions to the output file.
	err = os.WriteFile(outputFile, b, 0o644)
	if err != nil {
		log.Fatal(err)
	}
}
