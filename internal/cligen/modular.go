package main

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/sdkgo"
)

// modularGroups lists the command groups whose commands get a constructor on the modular
// Go SDK (github.com/databricks/sdk-go), which sdkgo.NewCommand picks when
// DATABRICKS_CLI_GO_SDK selects it. A command of such a group without a plan keeps only
// its legacy constructor.
var modularGroups = map[string]bool{
	"cluster-policies": true,
}

// ModularJSON is the render context of a command's modular constructor: its plan, with
// the Go expressions that service.go.tmpl writes.
type ModularJSON struct {
	*ModularPlan

	// Client is the variable that holds the command's classic client, whose config the
	// sdk-go client authenticates with, and New is the sdk-go client's constructor.
	Client string
	New    string

	// Request is the sdk-go request type, Req the variable that holds it, and Body the
	// message that the request body fields set.
	Request string
	Req     string
	Body    string

	// BodySetup allocates the body's message, and JSONTarget is the message that --json
	// decodes into.
	BodySetup  string
	JSONTarget string

	Flags    []ModularFlagJSON
	Args     []ModularFieldJSON
	Required []ModularFieldJSON

	// List is how a paginated command iterates over its items, and Prompt how its name
	// prompt lists names.
	List   *ModularListJSON
	Prompt *ModularPromptJSON
}

// ModularFieldJSON is a request field that an input sets.
type ModularFieldJSON struct {
	Field *FieldJSON

	// Target is the field as a Go expression, such as "createReq.Name".
	Target string

	// Pointer reports that the Go field is a pointer, and GoType is its Go type, a scalar
	// type or a qualified enum type.
	Pointer bool
	GoType  string
}

// ModularFlagJSON is a request field that a flag sets.
type ModularFlagJSON struct {
	ModularFieldJSON

	Name string

	// Kind is "ptr", "value" or "enum", as FlagKind, and ArgType is the FlagSet method of
	// a value flag.
	Kind    string
	ArgType string

	EnumType   string
	EnumValues []string

	Hidden bool
	Usage  string
}

// ModularListJSON is how a command iterates over the items of a list method.
type ModularListJSON struct {
	// Method calls the list method, and Iterator is its iterator method, or "" when Items
	// is the response's field that holds all items.
	Method   string
	Iterator string
	Items    string

	// Response and Item are the qualified types of the response and of an item.
	Response string
	Item     string
}

// ModularPromptJSON is how a name prompt lists names.
type ModularPromptJSON struct {
	ModularListJSON

	// Request is the list method's request type, Name is the Go field of an item that the
	// prompt shows, and NameValue and IDValue are the *string values of the name and the id
	// of an item named item.
	Request   string
	Name      string
	NameValue string
	IDValue   string
}

// planModularGroups sets the modular constructors of the commands of the groups in
// modularGroups, the request types of their modular override hooks, and their imports,
// and returns the climod mapping files to write, keyed by their paths.
func planModularGroups(
	batch *CommandsBlock, planner *modularPlanner,
) (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, s := range batch.Services {
		if !modularGroups[s.commandGroup()] {
			continue
		}
		imports := newServiceImports(s)
		for _, m := range s.Methods {
			cm, reason := planner.join(m)
			if reason != "" {
				continue
			}
			m.ModularRequest = imports.qualify(cm.Request)
			plan, reason := planner.plan(s, m)
			if reason != "" {
				continue
			}
			m.Modular = newModularJSON(s, m, plan, planner, imports)
		}
		s.ModularImports = imports.list()
		mapping, err := renderMapping(s, planner.climod)
		if err != nil {
			return nil, fmt.Errorf("render the climod mapping of %s: %w", s.Name, err)
		}
		if mapping != nil {
			files[mappingFilename(s)] = mapping
		}
	}
	return files, nil
}

func newModularJSON(
	s *ServiceJSON, m *MethodJSON, plan *ModularPlan, p *modularPlanner, imports *serviceImports,
) *ModularJSON {
	cm := plan.Method
	mod := &ModularJSON{
		ModularPlan: plan,
		Client:      "w",
		New:         imports.alias(strings.TrimPrefix(cm.Package, sdkGoImportPrefix)) + "." + cm.Constructor,
		Request:     imports.qualify(cm.Request),
		Req:         m.CamelName() + "Req",
	}
	if s.IsAccounts {
		mod.Client = "a"
	}
	mod.Body = mod.Req
	mod.JSONTarget = "&" + mod.Req
	if b := plan.Body; b != nil {
		mod.Body = mod.Req + "." + b.Climod.Go
		mod.JSONTarget = "&" + mod.Body
		if b.Climod.Pointer {
			mod.BodySetup = mod.Body + " = &" + imports.qualify(b.Climod.Ref) + "{}"
			mod.JSONTarget = mod.Body
		}
	}
	field := func(fp FieldPlan) ModularFieldJSON {
		holder := mod.Req
		if fp.InBody {
			holder = mod.Body
		}
		f := ModularFieldJSON{
			Field:   fp.Field,
			Target:  holder + "." + fp.Climod.Go,
			Pointer: fp.Climod.Pointer,
			GoType:  fp.GoType,
		}
		if e := p.climod.Enums[fp.Climod.Enum]; e != nil {
			f.GoType = imports.alias(schemaPackage(fp.Climod.Enum)) + "." + e.Go
		}
		return f
	}
	for _, f := range plan.Flags {
		flag := ModularFlagJSON{
			ModularFieldJSON: field(f.FieldPlan),
			Name:             f.Name,
			EnumType:         f.EnumType,
			EnumValues:       f.EnumValues,
			Hidden:           f.Hidden,
			Usage:            f.Usage,
		}
		switch f.Kind {
		case FlagPtr:
			flag.Kind = "ptr"
		case FlagValue:
			flag.Kind = "value"
			flag.ArgType = flagMethods[f.GoType]
		case FlagEnum:
			flag.Kind = "enum"
		case FlagParam:
			// plan leaves a command with such a flag classic-only.
		}
		mod.Flags = append(mod.Flags, flag)
	}
	for _, a := range plan.Args {
		mod.Args = append(mod.Args, field(a))
	}
	for _, r := range plan.Required {
		// The plan keeps only the scalar required fields, without their Go types.
		r.GoType = goType(r.Climod)
		mod.Required = append(mod.Required, field(r))
	}
	if plan.List != nil {
		mod.List = listJSON(cm, *plan.List, imports)
	}
	if pr := plan.Prompt; pr != nil {
		mod.Prompt = &ModularPromptJSON{
			ModularListJSON: *listJSON(pr.Method, pr.List, imports),
			Request:         imports.qualify(pr.Method.Request),
			Name:            pr.Name.Go,
			NameValue:       stringPointer("item", pr.Name),
			IDValue:         stringPointer("item", pr.ID),
		}
	}
	return mod
}

func listJSON(cm *climodMethod, list ListPlan, imports *serviceImports) *ModularListJSON {
	return &ModularListJSON{
		Method:   cm.Method,
		Iterator: list.Iterator,
		Items:    list.ItemsField,
		Response: imports.qualify(cm.Response),
		Item:     imports.qualify(list.Item),
	}
}

// flagMethods are the FlagSet methods that define a flag of a Go type.
var flagMethods = map[string]string{
	"string":  "StringVar",
	"bool":    "BoolVar",
	"int":     "IntVar",
	"int64":   "Int64Var",
	"float64": "Float64Var",
}

// stringPointer returns the *string value of string field f of the message named v.
func stringPointer(v string, f *sdkgo.Field) string {
	if f.Pointer {
		return v + "." + f.Go
	}
	return "&" + v + "." + f.Go
}

// sdkGoImportPrefix is the part of an sdk-go import path that climod's keys, such as
// "clusterpolicies/v2.Policy", leave out.
const sdkGoImportPrefix = "github.com/databricks/sdk-go/"

// schemaPackage returns the package path of a climod key, such as "clusterpolicies/v2".
func schemaPackage(key string) string {
	return key[:strings.LastIndex(key, ".")]
}

// serviceImports names the sdk-go packages that one service's modular constructors use.
type serviceImports struct {
	// reserved are the names that the generated file already uses for its imports.
	reserved map[string]bool
	byPath   map[string]string
}

// ModularImport is one import of an sdk-go package.
type ModularImport struct {
	Alias string
	Path  string
}

// versionRE matches the version element of a package path, such as v2.
var versionRE = regexp.MustCompile(`^v[0-9]+$`)

// templateImports are the package names that service.go.tmpl imports.
var templateImports = []string{
	"context", "json", "errors", "fmt", "iter", "strings", "time", "cmdio", "cmdctx",
	"flags", "root", "sdkgo", "api", "duration", "fieldmask", "sdktime", "cobra",
}

func newServiceImports(s *ServiceJSON) *serviceImports {
	reserved := map[string]bool{s.Package.Name: true}
	for _, name := range templateImports {
		reserved[name] = true
	}
	for _, sub := range s.Subservices {
		reserved[sub.SnakeName()] = true
	}
	return &serviceImports{reserved: reserved, byPath: map[string]string{}}
}

// qualify returns the Go name of the type that a climod key names, such as
// "clusterpolicies.Policy" for "clusterpolicies/v2.Policy", and imports its package.
func (i *serviceImports) qualify(key string) string {
	dot := strings.LastIndex(key, ".")
	return i.alias(key[:dot]) + "." + key[dot+1:]
}

// alias imports the sdk-go package at the climod package path pkg. It always names the
// import, since the last element of the path, such as v2, is not the package's name.
func (i *serviceImports) alias(pkg string) string {
	if a, ok := i.byPath[pkg]; ok {
		return a
	}
	elems := strings.Split(pkg, "/")
	name := elems[len(elems)-1]
	if versionRE.MatchString(name) && len(elems) > 1 {
		name = elems[len(elems)-2]
	}
	name = strings.ReplaceAll(name, "-", "")
	if i.reserved[name] {
		name += path.Base(pkg)
	}
	base := name
	for n := 2; i.reserved[name]; n++ {
		name = fmt.Sprintf("%s%d", base, n)
	}
	i.reserved[name] = true
	i.byPath[pkg] = name
	return name
}

func (i *serviceImports) list() []ModularImport {
	var out []ModularImport
	for _, p := range slices.Sorted(maps.Keys(i.byPath)) {
		out = append(out, ModularImport{Alias: i.byPath[p], Path: sdkGoImportPrefix + p})
	}
	return out
}

// mappingFilename returns the file that holds the climod schemas of a service's modular
// constructors, next to its commands.
func mappingFilename(s *ServiceJSON) string {
	return filepath.ToSlash(filepath.Join(filepath.Dir(serviceFilename(s)), "climod.go"))
}

// renderMapping returns the Go source of the climod schemas and enums that the --json
// flags of s's modular constructors decode, or nil when none has --json. The binary
// carries them as Go literals because go:embed can't reach climod's cli.json from an
// importable package, and the commands need only these schemas of it.
func renderMapping(s *ServiceJSON, doc *climodDoc) ([]byte, error) {
	schemas := map[string]bool{}
	enums := map[string]bool{}
	var visit func(key string)
	visit = func(key string) {
		if schemas[key] {
			return
		}
		schemas[key] = true
		for _, f := range doc.Schemas[key].Fields {
			if f.Ref != "" {
				visit(f.Ref)
			}
			if f.Enum != "" {
				enums[f.Enum] = true
			}
		}
	}
	for _, m := range s.Methods {
		if m.Modular != nil && m.Modular.JSONSchema != "" {
			visit(m.Modular.JSONSchema)
		}
	}
	if len(schemas) == 0 {
		return nil, nil
	}

	var sb strings.Builder
	sb.WriteString("// Code generated by internal/cligen from .codegen/climod/.codegen/cli.json.\n")
	sb.WriteString("// DO NOT EDIT.\n\n")
	fmt.Fprintf(&sb, "package %s\n\n", s.TrimPrefix("account").SnakeName)
	sb.WriteString("import \"github.com/databricks/cli/libs/sdkgo\"\n\n")
	sb.WriteString("// climodMapping holds the messages of the modular Go SDK that\n")
	sb.WriteString("// the --json flags of this group's commands decode, and the\n")
	sb.WriteString("// enums of their fields.\n")
	sb.WriteString("var climodMapping = sdkgo.Mapping{\n")
	sb.WriteString("Schemas: map[string]*sdkgo.Schema{\n")
	for _, key := range slices.Sorted(maps.Keys(schemas)) {
		fmt.Fprintf(&sb, "%q: {Fields: map[string]*sdkgo.Field{\n", key)
		fields := doc.Schemas[key].Fields
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			fmt.Fprintf(&sb, "%q: {%s},\n", name, fieldLiteral(fields[name]))
		}
		sb.WriteString("}},\n")
	}
	sb.WriteString("},\n")
	if len(enums) > 0 {
		sb.WriteString("Enums: map[string]*sdkgo.Enum{\n")
		for _, key := range slices.Sorted(maps.Keys(enums)) {
			e := doc.Enums[key]
			fmt.Fprintf(&sb, "%q: {Go: %q, Values: []sdkgo.EnumValue{\n", key, e.Go)
			for _, v := range e.Values {
				fmt.Fprintf(&sb, "{Wire: %q, Go: %q},\n", v.Wire, v.Go)
			}
			sb.WriteString("}},\n")
		}
		sb.WriteString("},\n")
	}
	sb.WriteString("}\n")
	return formatSource([]byte(sb.String()))
}

// fieldLiteral returns the keyed elements of an sdkgo.Field literal with f's non-zero
// fields.
func fieldLiteral(f *sdkgo.Field) string {
	parts := []string{fmt.Sprintf("Go: %q", f.Go)}
	if f.Pointer {
		parts = append(parts, "Pointer: true")
	}
	if f.OneofVariant != "" {
		parts = append(parts, fmt.Sprintf("OneofVariant: %q", f.OneofVariant))
	}
	parts = append(parts, fmt.Sprintf("Type: %q", f.Type))
	if f.Items != "" {
		parts = append(parts, fmt.Sprintf("Items: %q", f.Items))
	}
	if f.Int64 {
		parts = append(parts, "Int64: true")
	}
	if f.Float32 {
		parts = append(parts, "Float32: true")
	}
	if f.Ref != "" {
		parts = append(parts, fmt.Sprintf("Ref: %q", f.Ref))
	}
	if f.Enum != "" {
		parts = append(parts, fmt.Sprintf("Enum: %q", f.Enum))
	}
	return strings.Join(parts, ", ")
}
