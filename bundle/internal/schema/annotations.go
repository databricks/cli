package main

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/internal/annotation"
	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/jsonschema"
)

type annotationHandler struct {
	// Annotations from cli.json merged with the annotations file.
	parsedAnnotations annotation.File
	// Annotations from the annotations file only: the content the CLI owns
	// and rewrites during sync.
	fileAnnotations annotation.File
	// Missing annotations for fields that are found in config that need to be added to the annotation file
	missingAnnotations annotation.File
}

// Adds annotations to the JSON schema reading from the annotation files.
// More details https://json-schema.org/understanding-json-schema/reference/annotations
func newAnnotationHandler(extracted, fromFile annotation.File) (*annotationHandler, error) {
	return &annotationHandler{
		parsedAnnotations:  mergeAnnotationFiles(extracted, fromFile),
		fileAnnotations:    fromFile,
		missingAnnotations: annotation.File{},
	}, nil
}

// dropShadowingPlaceholders removes PLACEHOLDER descriptions from fromFile for
// fields that cli.json documents. A PLACEHOLDER marks a field with no
// documentation anywhere, so once upstream gains a description the marker is
// stale and would otherwise shadow it in the merge, leaving the schema with no
// description at all. fromFile is mutated in place: the sync step then rewrites
// the annotations file without the stale markers. Entries that carry other
// hand-authored fields (e.g. deprecation_message) lose only the placeholder.
func dropShadowingPlaceholders(fromFile, extracted annotation.File) {
	for typePath, ta := range fromFile {
		for key, d := range ta.Fields {
			if d.Description != annotation.Placeholder {
				continue
			}
			if extracted[typePath].Fields[key].Description == "" {
				// Genuinely undocumented: keep the TODO marker.
				continue
			}
			d.Description = ""
			if isEmptyDescriptor(d) {
				delete(ta.Fields, key)
			} else {
				ta.Fields[key] = d
			}
		}
		if len(ta.Fields) == 0 && isEmptyDescriptor(ta.Self) {
			delete(fromFile, typePath)
		}
	}
}

// isEmptyDescriptor reports whether d carries no annotation data. It runs after
// a stale placeholder is cleared, to decide whether the whole entry can be
// dropped. Comparing against the zero value stays correct as new Descriptor
// fields are added.
func isEmptyDescriptor(d annotation.Descriptor) bool {
	return reflect.DeepEqual(d, annotation.Descriptor{})
}

// mergeAnnotationFiles merges later layers over earlier ones with the same
// semantics the on-disk annotation files used to be merged with: maps merge
// recursively, scalars take the later value, sequences concatenate.
func mergeAnnotationFiles(files ...annotation.File) annotation.File {
	merged := annotation.File{}
	for _, f := range files {
		for typeKey, ta := range f {
			merged.SetSelf(typeKey, mergeDescriptor(merged[typeKey].Self, ta.Self))
			for name, d := range ta.Fields {
				merged.SetField(typeKey, name, mergeDescriptor(merged[typeKey].Fields[name], d))
			}
		}
	}
	return merged
}

// mergeDescriptor merges the set fields of b over a: maps merge by key, sequences
// concatenate and other values are replaced.
func mergeDescriptor(a, b annotation.Descriptor) annotation.Descriptor {
	dst, src := reflect.ValueOf(&a).Elem(), reflect.ValueOf(b)
	for i := range dst.NumField() {
		f, g := dst.Field(i), src.Field(i)
		switch {
		case g.IsZero():
		case f.Kind() == reflect.Slice:
			f.Set(reflect.AppendSlice(reflect.AppendSlice(reflect.Zero(f.Type()), f), g))
		case f.Kind() == reflect.Interface:
			f.Set(reflect.ValueOf(mergeAny(f.Interface(), g.Interface())))
		case f.Kind() == reflect.Map:
			m := reflect.MakeMap(f.Type())
			for _, v := range []reflect.Value{f, g} {
				for iter := v.MapRange(); iter.Next(); {
					m.SetMapIndex(iter.Key(), iter.Value())
				}
			}
			f.Set(m)
		default:
			f.Set(g)
		}
	}
	return a
}

// mergeAny merges b over a like mergeDescriptor merges fields: maps merge by key
// (recursively), sequences concatenate and other values are replaced.
func mergeAny(a, b any) any {
	switch bv := b.(type) {
	case map[string]any:
		av, ok := a.(map[string]any)
		if !ok {
			return b
		}
		out := maps.Clone(av)
		for k, v := range bv {
			out[k] = mergeAny(av[k], v)
		}
		return out
	case []any:
		if av, ok := a.([]any); ok {
			return slices.Concat(av, bv)
		}
	}
	return b
}

func (d *annotationHandler) addAnnotations(typ reflect.Type, s jsonschema.Schema) jsonschema.Schema {
	refPath := getPath(typ)
	shouldHandle := strings.HasPrefix(refPath, "github.com")
	if !shouldHandle {
		return s
	}

	ta := d.parsedAnnotations[refPath]
	assignAnnotation(&s, ta.Self)

	for k, v := range s.Properties {
		item := ta.Fields[k]
		if item.Description == "" || item.Description == annotation.Placeholder {
			if text := boilerplateDescription(typ, k); text != "" {
				item.Description = text
				d.missingAnnotations.SetField(refPath, k, annotation.Descriptor{Description: text})
			} else if item.Description == "" {
				item.Description = annotation.Placeholder
				d.missingAnnotations.SetField(refPath, k, annotation.Descriptor{Description: annotation.Placeholder})
			}
		}
		assignAnnotation(v, item)
	}
	return s
}

const resourceLifecycleDescription = "Settings that control the deployment lifecycle of the resource, such as preventing it from being destroyed."

// boilerplateDescription returns the description that reads the same for every
// resource type: that of its entry under "resources" and that of its
// "lifecycle" field. It returns "" for every other field.
//
// The generator writes the text to the annotations file where the field has no
// description or a placeholder. From then on it is an entry like any other:
// hand edits are kept, and changing the text here does not update it. The entry
// under "resources" spells the resource name in lower case, so an acronym or
// product name ("MCP", "Genie") needs such an edit.
func boilerplateDescription(typ reflect.Type, k string) string {
	switch {
	case typ == reflect.TypeFor[config.Resources]():
		desc, ok := config.SupportedResources()[k]
		if !ok {
			// Not in SupportedResources yet: the field gets a placeholder, which
			// a run after the type is added there replaces.
			return ""
		}
		name := strings.ReplaceAll(desc.SingularName, "_", " ")
		return fmt.Sprintf("The %s definitions for the bundle, where each key is the name of the %s.", name, name)
	// In the resources package only resource types have a lifecycle field.
	case k == "lifecycle" && typ.PkgPath() == reflect.TypeFor[resources.Job]().PkgPath():
		return resourceLifecycleDescription
	default:
		return ""
	}
}

// Writes the annotations file back in canonical form, adding a description for
// fields that have no documentation anywhere: the boilerplate text where there
// is one (see boilerplateDescription), a placeholder otherwise. Entries for
// fields that no longer exist in the config are dropped with a warning.
func (d *annotationHandler) syncWithMissingAnnotations(outputPath string, g *typeGraph) error {
	updated := mergeAnnotationFiles(d.fileAnnotations, d.missingAnnotations)

	detached, err := saveAnnotationsFile(outputPath, updated, g)
	if err != nil {
		return err
	}
	for _, k := range detached {
		fmt.Printf("Dropping annotation for `%s`: no matching field in the bundle configuration\n", k)
	}
	return nil
}

func getPath(typ reflect.Type) string {
	return typ.PkgPath() + "." + typ.Name()
}

func assignAnnotation(s *jsonschema.Schema, a annotation.Descriptor) {
	if a.Description != annotation.Placeholder {
		s.Description = a.Description
	}

	if a.Default != nil {
		s.Default = a.Default
	}

	if a.DeprecationMessage != "" {
		s.Deprecated = true
		s.DeprecationMessage = a.DeprecationMessage
	}

	// Private-preview fields are hidden from completions.
	if a.LaunchStage == clijson.LaunchStagePrivatePreview {
		s.DoNotSuggest = true
	}

	// Emit the launch stage for every field the contract stamps (GA included) so
	// downstream codegen can read each field's stability, not just private
	// preview. Fields the contract leaves unstamped stay empty. pydabs reads
	// x-databricks-launch-stage from jsonschema.json.
	if a.LaunchStage != "" {
		s.LaunchStage = string(a.LaunchStage)
	}

	if a.OutputOnly != nil && *a.OutputOnly {
		s.FieldBehaviors = []string{"OUTPUT_ONLY"}
	}

	s.MarkdownDescription = convertLinksToAbsoluteUrl(a.MarkdownDescription)
	s.Title = a.Title
	s.Enum = a.Enum
	s.EnumDescriptions = buildEnumDescriptions(a.Enum, a.EnumLaunchStages, a.EnumDescriptions)

	// Surface launch stage in hover tooltips. Editors only render the standard
	// description field, so the tag is baked into the text.
	if tag := annotation.PreviewTag(a.LaunchStage); tag != "" {
		s.Description = prefixWithPreviewTag(s.Description, tag)
	}
}

// buildEnumDescriptions produces the parallel enumDescriptions array VSCode
// renders next to each enum value. Each entry combines the launch-stage tag
// and the per-value description text. Returns nil when every entry would be
// empty so the field is omitted from the schema. The enum slice is the same
// one assigned to s.Enum, so the arrays stay index-aligned.
func buildEnumDescriptions(enum []any, launchStages map[string]clijson.LaunchStage, descriptions map[string]string) []string {
	if len(enum) == 0 || (len(launchStages) == 0 && len(descriptions) == 0) {
		return nil
	}
	result := make([]string, len(enum))
	hasContent := false
	for i, v := range enum {
		key, ok := v.(string)
		if !ok {
			continue
		}
		result[i] = prefixWithPreviewTag(descriptions[key], annotation.PreviewTag(launchStages[key]))
		if result[i] != "" {
			hasContent = true
		}
	}
	if !hasContent {
		return nil
	}
	return result
}

// prefixWithPreviewTag prepends the launch-stage tag to a description while
// guarding against double-tagging — if the description already starts with
// the tag, it is returned unchanged. An empty tag (GA) also takes the
// HasPrefix path, returning the description as-is.
func prefixWithPreviewTag(description, tag string) string {
	if description == "" {
		return tag
	}
	if strings.HasPrefix(description, tag) {
		return description
	}
	return tag + " " + description
}

func convertLinksToAbsoluteUrl(s string) string {
	if s == "" {
		return s
	}
	base := "https://docs.databricks.com"
	referencePage := "/dev-tools/bundles/reference.html"

	// Regular expression to match Markdown-style links like [_](link)
	re := regexp.MustCompile(`\[\\?(.*?)\]\((.*?)\)`)
	result := re.ReplaceAllStringFunc(s, func(match string) string {
		matches := re.FindStringSubmatch(match)
		if len(matches) < 2 {
			return match
		}

		originalText := matches[1]
		link := matches[2]

		var text, absoluteURL string
		if after, ok := strings.CutPrefix(link, "#"); ok {
			text = after
			absoluteURL = fmt.Sprintf("%s%s%s", base, referencePage, link)

			// Handle relative paths like /dev-tools/bundles/resources.html#dashboard
		} else if strings.HasPrefix(link, "/") {
			absoluteURL = strings.ReplaceAll(fmt.Sprintf("%s%s", base, link), ".md", ".html")
			if strings.Contains(link, "#") {
				parts := strings.Split(link, "#")
				text = parts[1]
			} else {
				text = "link"
			}
		} else {
			return match
		}

		if originalText != "_" {
			text = originalText
		}

		return fmt.Sprintf("[%s](%s)", text, absoluteURL)
	})

	return result
}
