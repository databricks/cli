package resourcemutator

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/validate"
	bundlesql "github.com/databricks/cli/bundle/sql"
	"github.com/databricks/cli/bundle/sql/metricview"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/sqlexec/sqltext"
	"github.com/databricks/cli/libs/yamlutil"
	"go.yaml.in/yaml/v4"
)

const (
	viewQueryFieldName      = "query"
	metricViewSpecFieldName = "spec"
	viewCommentFieldName    = "comment"
)

// viewDefinition describes the field that holds the definition of a view
// type, which is set either inline or loaded from file_path.
type viewDefinition struct {
	// group is the resource group, such as "views".
	group string
	// field holds the definition: "query" or "spec".
	field string
	// label names the definition in messages.
	label string
	// checkInline, if set, checks an inline definition at path p before
	// variable resolution.
	checkInline func(b *bundle.Bundle, p dyn.Path, v dyn.Value) diag.Diagnostics
}

var viewDefinitions = []viewDefinition{
	{
		group:       "views",
		field:       viewQueryFieldName,
		label:       "view query",
		checkInline: nil,
	},
	{
		group:       "metric_views",
		field:       metricViewSpecFieldName,
		label:       "metric view definition",
		checkInline: sensitiveVariableReferencesInKeys,
	},
}

// sensitiveVariableReferencesInKeys reports the references to sensitive
// variables in the keys of an inline mapping at path p. Variable resolution
// and validate.SensitiveVariableReferences look at values only, but a key of
// an inline metric view definition is written into the definition too.
func sensitiveVariableReferencesInKeys(b *bundle.Bundle, p dyn.Path, v dyn.Value) diag.Diagnostics {
	var diags diag.Diagnostics
	_ = dyn.WalkReadOnly(v, func(rel dyn.Path, v dyn.Value) error {
		m, ok := v.AsMap()
		if !ok {
			return nil
		}
		for _, pair := range m.Pairs() {
			key := pair.Key.MustString()
			at := slices.Concat(p, rel, dyn.NewPath(dyn.Key(key)))
			diags = diags.Extend(validate.SensitiveVariableReferencesIn(b, at, dyn.NewValue(key, pair.Key.Locations())))
		}
		return nil
	})
	return diags
}

// encodeMetricViewSpec encodes an inline metric view mapping as a YAML string,
// with every key, in order, and every scalar with its YAML type, so that both
// forms reach the backend as YAML text. It runs after variable resolution, so
// that a resolved value is quoted as YAML requires, and a complex variable
// that holds a mapping is encoded too.
func encodeMetricViewSpec(v dyn.Value) (dyn.Value, error) {
	node, err := dynToYAMLNode(v)
	if err != nil {
		return dyn.InvalidValue, err
	}
	var buf bytes.Buffer
	if err := yamlutil.Encode(&buf, node); err != nil {
		return dyn.InvalidValue, err
	}
	return dyn.NewValue(buf.String(), v.Locations()), nil
}

// dynToYAMLNode converts a value loaded from YAML back to a YAML node. Keys
// are written in the order of their locations in the configuration (see
// compareKeyLocations). Floats are written with a fraction so that a version
// such as 1.0 stays a float.
func dynToYAMLNode(v dyn.Value) (*yaml.Node, error) {
	scalar := func(tag, value string) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
	}
	switch v.Kind() {
	case dyn.KindMap:
		node := &yaml.Node{Kind: yaml.MappingNode}
		pairs := slices.Clone(v.MustMap().Pairs())
		slices.SortStableFunc(pairs, compareKeyLocations)
		for _, pair := range pairs {
			value, err := dynToYAMLNode(pair.Value)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, scalar("!!str", pair.Key.MustString()), value)
		}
		return node, nil
	case dyn.KindSequence:
		node := &yaml.Node{Kind: yaml.SequenceNode}
		for _, item := range v.MustSequence() {
			value, err := dynToYAMLNode(item)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, value)
		}
		return node, nil
	case dyn.KindString:
		s := v.MustString()
		node := scalar("!!str", s)
		// Quote scalars that still carry a deploy-time reference (e.g.
		// ${resources.*}) so a resolved value such as "Sales: Q1" or "true"
		// stays a valid YAML string rather than changing syntax or type.
		if dynvar.ContainsVariableReference(s) {
			node.Style = yaml.DoubleQuotedStyle
		}
		return node, nil
	case dyn.KindBool:
		return scalar("!!bool", strconv.FormatBool(v.MustBool())), nil
	case dyn.KindInt:
		return scalar("!!int", strconv.FormatInt(v.MustInt(), 10)), nil
	case dyn.KindFloat:
		return scalar("!!float", formatYAMLFloat(v.MustFloat())), nil
	case dyn.KindTime:
		return scalar("!!timestamp", v.MustTime().String()), nil
	case dyn.KindNil:
		return scalar("!!null", "null"), nil
	default:
		return nil, fmt.Errorf("unsupported value of kind %s", v.Kind())
	}
}

// compareKeyLocations orders the keys of a mapping as they are written in the
// configuration. The order of a mapping in the config is not kept once the
// config passes through its typed form, where spec is a Go map, but the
// locations of its keys are. Keys without a location, such as ones that
// Python code sets, follow in alphabetical order.
func compareKeyLocations(a, b dyn.Pair) int {
	al, bl := a.Key.Locations(), b.Key.Locations()
	switch {
	case len(al) > 0 && len(bl) > 0:
		return cmp.Or(
			cmp.Compare(al[0].File, bl[0].File),
			cmp.Compare(al[0].Line, bl[0].Line),
			cmp.Compare(al[0].Column, bl[0].Column),
			cmp.Compare(a.Key.MustString(), b.Key.MustString()),
		)
	case len(al) > 0:
		return -1
	case len(bl) > 0:
		return 1
	default:
		return cmp.Compare(a.Key.MustString(), b.Key.MustString())
	}
}

func formatYAMLFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return ".nan"
	case math.IsInf(f, 1):
		return ".inf"
	case math.IsInf(f, -1):
		return "-.inf"
	}
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

type configureViewDefinitions struct{}

// ConfigureViewDefinitions requires exactly one of the definition field
// (query for views, spec for metric views) and file_path, and loads the file at
// file_path into the definition field. It runs before variable resolution, so
// that references in a definition file are resolved too. An inline metric view
// mapping stays a mapping, so that variables resolve in its values;
// NormalizeViewDefinitions encodes it.
func ConfigureViewDefinitions() bundle.Mutator {
	return &configureViewDefinitions{}
}

func (configureViewDefinitions) Name() string {
	return "ConfigureViewDefinitions"
}

func (configureViewDefinitions) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	err := b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		lookup := bundleReferenceLookup(b, root)
		for _, d := range viewDefinitions {
			pattern := dyn.NewPattern(dyn.Key("resources"), dyn.Key(d.group), dyn.AnyKey())
			var err error
			root, err = dyn.MapByPattern(root, pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
				out, ds, err := configureViewDefinition(b, d, p, v, lookup)
				diags = diags.Extend(ds)
				return out, err
			})
			if err != nil {
				return dyn.InvalidValue, err
			}
		}
		return root, nil
	})
	return diags.Extend(diag.FromErr(err))
}

// bundleReferenceLookup returns a lookup for dynvar.Resolve that resolves the
// references to bundle variables and to the bundle and workspace sections in
// root, as ResolveVariableReferencesOnlyResources does, and skips any other.
// The values of variables are resolved by the time resources are normalized.
func bundleReferenceLookup(b *bundle.Bundle, root dyn.Value) dynvar.Lookup {
	var normalized dyn.Value
	return func(path dyn.Path) (dyn.Value, error) {
		if len(path) >= 2 && path[0].Key() == "var" {
			path = slices.Concat(dyn.NewPath(dyn.Key("variables"), path[1], dyn.Key("value")), path[2:])
		}
		if len(path) == 0 || !slices.Contains([]string{"bundle", "workspace", "variables"}, path[0].Key()) {
			return dyn.InvalidValue, dynvar.ErrSkipResolution
		}
		// Fields that are not set resolve to their empty value, such as
		// ${bundle.git.origin_url} outside a Git repository.
		if !normalized.IsValid() {
			normalized, _ = convert.Normalize(b.Config, root, convert.IncludeMissingFields)
		}
		return dyn.GetByPath(normalized, path)
	}
}

func configureViewDefinition(b *bundle.Bundle, d viewDefinition, p dyn.Path, v dyn.Value, lookup dynvar.Lookup) (dyn.Value, diag.Diagnostics, error) {
	errorAt := func(summary string, at dyn.Path, locations []diag.Location) (dyn.Value, diag.Diagnostics, error) {
		return v, diag.Diagnostics{{
			Severity:  diag.Error,
			Summary:   summary,
			Locations: locations,
			Paths:     dyn.ToStructPaths(at),
		}}, nil
	}

	definition := v.Get(d.field)
	hasDefinition := definition.Kind() != dyn.KindInvalid && definition.Kind() != dyn.KindNil
	filePathValue := v.Get(filePathFieldName)
	filePath, _ := filePathValue.AsString()
	filePathPath := p.Append(dyn.Key(filePathFieldName))
	definitionPath := p.Append(dyn.Key(d.field))

	switch {
	case hasDefinition && filePath != "":
		return errorAt(d.field+" and file_path are mutually exclusive; set only one", p, filePathValue.Locations())
	case hasDefinition:
		if d.checkInline != nil {
			if ds := d.checkInline(b, definitionPath, definition); ds.HasError() {
				return v, ds, nil
			}
		}
		return v, nil, nil
	case filePath == "":
		return errorAt(fmt.Sprintf("one of %s or file_path is required", d.field), p, v.Locations())
	}

	// Variables in the file_path of a resource from YAML were resolved before
	// its path was translated. Python adds resources after that, so resolve
	// them here. A reference that remains, such as one to another resource,
	// resolves only at deploy time, after the file is read.
	if dynvar.ContainsVariableReference(filePath) {
		resolved, err := dynvar.Resolve(filePathValue, lookup)
		if err != nil {
			return errorAt(fmt.Sprintf("failed to resolve file_path %s: %s", filePath, err), filePathPath, filePathValue.Locations())
		}
		filePath, _ = resolved.AsString()
	}
	if dynvar.ContainsVariableReference(filePath) {
		return errorAt(fmt.Sprintf("file_path %s must not contain a resource reference", filePath), filePathPath, filePathValue.Locations())
	}

	// TranslatePathsDashboards made file_path relative to the sync root.
	contents, err := b.SyncRoot.ReadFile(filePath)
	if err != nil {
		return errorAt(fmt.Sprintf("failed to read %s from file_path %s: %s", d.label, filePath, err), filePathPath, filePathValue.Locations())
	}
	if !utf8.Valid(contents) {
		return errorAt(fmt.Sprintf("failed to read %s from file_path %s: the file is not valid UTF-8", d.label, filePath), filePathPath, filePathValue.Locations())
	}

	location := diag.Location{
		File:   filepath.Join(b.SyncRootPath, filepath.FromSlash(filePath)),
		Line:   1,
		Column: 1,
	}
	// Normalize CRLF so files checked out on Windows match inline YAML block
	// scalars and Linux/macOS checkouts.
	loaded := dyn.NewValue(strings.ReplaceAll(string(contents), "\r\n", "\n"), []diag.Location{location})

	// Sensitive variable references in the config were checked before this
	// file was loaded.
	if sensitiveDiags := validate.SensitiveVariableReferencesIn(b, definitionPath, loaded); sensitiveDiags.HasError() {
		return v, sensitiveDiags, nil
	}

	v, err = dyn.DropKeys(v, []string{filePathFieldName})
	if err != nil {
		return dyn.InvalidValue, nil, err
	}
	out, err := dyn.Set(v, d.field, loaded)
	return out, nil, err
}

type normalizeViewDefinitions struct{}

// NormalizeViewDefinitions validates the definitions of views and metric
// views once variables are resolved, encodes an inline metric view mapping as
// a YAML string, and moves the top-level comment of a metric view definition
// into the comment of the resource, where it is set in the view header.
// Resource references remain and are resolved at deploy time.
func NormalizeViewDefinitions() bundle.Mutator {
	return &normalizeViewDefinitions{}
}

func (*normalizeViewDefinitions) Name() string {
	return "NormalizeViewDefinitions"
}

// schemaBindingModes are the WITH SCHEMA modes that bundle/sql accepts, in
// the form that bundlesql.NormalizeSchemaBinding returns.
var schemaBindingModes = []string{"BINDING", "COMPENSATION", "EVOLUTION", "TYPE EVOLUTION"}

func (*normalizeViewDefinitions) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	err := b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		views := dyn.NewPattern(dyn.Key("resources"), dyn.Key("views"), dyn.AnyKey())
		root, err := dyn.MapByPattern(root, views, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			diags = diags.Extend(validateView(p, v))
			diags = diags.Extend(validateViewProperties(p, v))
			return v, nil
		})
		if err != nil {
			return dyn.InvalidValue, err
		}
		metricViews := dyn.NewPattern(dyn.Key("resources"), dyn.Key("metric_views"), dyn.AnyKey())
		return dyn.MapByPattern(root, metricViews, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			diags = diags.Extend(validateViewProperties(p, v))
			out, ds, err := normalizeMetricView(p, v)
			diags = diags.Extend(ds)
			return out, err
		})
	})
	return diags.Extend(diag.FromErr(err))
}

func viewError(summary string, p dyn.Path, v dyn.Value) diag.Diagnostic {
	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   summary,
		Locations: v.Locations(),
		Paths:     dyn.ToStructPaths(p),
	}
}

func validateView(p dyn.Path, v dyn.Value) diag.Diagnostics {
	var diags diag.Diagnostics

	query := v.Get(viewQueryFieldName)
	if s, ok := query.AsString(); ok && !dynvar.ContainsVariableReference(s) && sqltext.TrimQuery(s) == "" {
		diags = diags.Append(viewError("view query must not be empty", p.Append(dyn.Key(viewQueryFieldName)), query))
	}

	binding := v.Get("schema_binding")
	if s, ok := binding.AsString(); ok && s != "" && !dynvar.ContainsVariableReference(s) {
		if !slices.Contains(schemaBindingModes, bundlesql.NormalizeSchemaBinding(s)) {
			summary := fmt.Sprintf("unknown schema_binding %q, expected one of %s", s, strings.Join(schemaBindingModes, ", "))
			diags = diags.Append(viewError(summary, p.Append(dyn.Key("schema_binding")), binding))
		}
	}

	columns, _ := v.Get("columns").AsSequence()
	for i, column := range columns {
		name := column.Get("name")
		s, ok := name.AsString()
		if ok && dynvar.ContainsVariableReference(s) {
			continue
		}
		if strings.TrimSpace(s) == "" {
			at := p.Append(dyn.Key("columns"), dyn.Index(i), dyn.Key("name"))
			locations := name
			if !ok {
				locations = column
			}
			diags = diags.Append(viewError("view column name must not be empty", at, locations))
		}
	}
	return diags
}

// validateViewProperties rejects a properties key of a view or metric view
// that is empty or that the backend sets or reserves, which a statement would
// set without an error. A key with a reference is not checked.
func validateViewProperties(p dyn.Path, v dyn.Value) diag.Diagnostics {
	var diags diag.Diagnostics
	properties, _ := v.Get("properties").AsMap()
	// The keys of a map converted from the typed config are in no fixed order.
	pairs := slices.Clone(properties.Pairs())
	slices.SortFunc(pairs, func(a, b dyn.Pair) int {
		ak, _ := a.Key.AsString()
		bk, _ := b.Key.AsString()
		return strings.Compare(ak, bk)
	})
	for _, pair := range pairs {
		key, _ := pair.Key.AsString()
		if dynvar.ContainsVariableReference(key) {
			continue
		}
		if err := bundlesql.ValidateProperties(map[string]string{key: ""}); err != nil {
			at := p.Append(dyn.Key("properties"))
			// A path cannot name an empty key.
			if key != "" {
				at = at.Append(dyn.Key(key))
			}
			diags = diags.Append(viewError(err.Error(), at, pair.Key))
		}
	}
	return diags
}

func normalizeMetricView(p dyn.Path, v dyn.Value) (dyn.Value, diag.Diagnostics, error) {
	specPath := p.Append(dyn.Key(metricViewSpecFieldName))
	spec := v.Get(metricViewSpecFieldName)
	switch spec.Kind() {
	case dyn.KindString:
	case dyn.KindMap:
		var err error
		spec, err = encodeMetricViewSpec(spec)
		if err != nil {
			return v, diag.Diagnostics{viewError(fmt.Sprintf("failed to encode metric view definition: %s", err), specPath, v.Get(metricViewSpecFieldName))}, nil
		}
		v, err = dyn.Set(v, metricViewSpecFieldName, spec)
		if err != nil {
			return dyn.InvalidValue, nil, err
		}
	case dyn.KindInvalid, dyn.KindNil:
		return v, diag.Diagnostics{viewError(fmt.Sprintf("one of %s or file_path is required", metricViewSpecFieldName), p, v)}, nil
	default:
		summary := fmt.Sprintf("spec must be a YAML string or mapping, found %s", spec.Kind())
		return v, diag.Diagnostics{viewError(summary, specPath, spec)}, nil
	}
	raw := spec.MustString()

	// A resource reference is text inside a YAML scalar, so the definition is
	// validated even before it is resolved.
	if err := metricview.Validate(raw); err != nil {
		return v, diag.Diagnostics{viewError(fmt.Sprintf("invalid metric view definition: %s", err), specPath, spec)}, nil
	}

	comment, hasComment, stripped, err := metricview.ExtractTopLevelComment(raw)
	if err != nil {
		return v, diag.Diagnostics{viewError(fmt.Sprintf("invalid metric view definition: %s", err), specPath, spec)}, nil
	}
	if !hasComment {
		return v, nil, nil
	}
	// A comment set on the resource, even an empty one, conflicts with a
	// comment in the definition.
	header := v.Get(viewCommentFieldName)
	headerComment, _ := header.AsString()
	headerSet := header.IsValid() && header.Kind() != dyn.KindNil
	if headerSet && (headerComment != "" || comment != "") {
		summary := "comment is set both on the metric_views resource and inside spec; set it in only one place"
		return v, diag.Diagnostics{viewError(summary, p.Append(dyn.Key(viewCommentFieldName)), header)}, nil
	}

	v, err = dyn.Set(v, metricViewSpecFieldName, dyn.NewValue(stripped, spec.Locations()))
	if err != nil {
		return dyn.InvalidValue, nil, err
	}
	if comment == "" {
		return v, nil, nil
	}
	v, err = dyn.Set(v, viewCommentFieldName, dyn.NewValue(comment, spec.Locations()))
	return v, nil, err
}
