package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/sdkgo"
)

// This file joins each cli_v1 method to the method of the modular Go SDK
// (github.com/databricks/sdk-go) that climod's cli.json describes, and plans the
// branch that calls it. The plan of a command is also its line in
// .codegen/sdk-go-coverage.txt.

// modularGroups lists the command groups whose commands get a branch that calls the
// modular Go SDK when the selector in libs/sdkgo picks it. A command of such a group
// whose plan fails keeps only the classic path.
var modularGroups = map[string]bool{
	"cluster-policies": true,
}

// sdkGoImportPrefix is the part of an sdk-go import path that climod's keys, such as
// "clusterpolicies/v2.Policy", leave out.
const sdkGoImportPrefix = "github.com/databricks/sdk-go/"

// climodDoc is climod's cli.json. Only cligen reads its methods block, so the types
// for it are here; their JSON tags follow deco/genkit/rendering/climod/types.go in
// Universe.
type climodDoc struct {
	sdkgo.Mapping

	Methods map[string]*climodMethod `json:"methods"`
}

type climodMethod struct {
	JoinKey     string `json:"join_key"`
	Package     string `json:"package"`
	Constructor string `json:"constructor"`
	Method      string `json:"method"`
	Request     string `json:"request"`
	Response    string `json:"response,omitempty"`

	RequestJSON  bool `json:"request_json,omitempty"`
	ResponseJSON bool `json:"response_json,omitempty"`

	Pagination           *climodPagination `json:"pagination,omitempty"`
	LongRunningOperation json.RawMessage   `json:"long_running_operation,omitempty"`
	Wait                 json.RawMessage   `json:"wait,omitempty"`
}

type climodPagination struct {
	Iterator string `json:"iterator"`
	Item     string `json:"item"`
}

func parseClimod(path string) (*climodDoc, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc climodDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &doc, nil
}

// pathParamRE matches one path parameter of a path template, with its segment
// pattern if it has one, as in "{name}" or "{name=projects/*}".
var pathParamRE = regexp.MustCompile(`\{[^}=]*(=[^}]*)?\}`)

// joinKey is climod's join key of an operation: the verb and the path, with the name
// of each path parameter left out but its segment pattern kept.
func joinKey(verb, path string) string {
	return verb + " " + pathParamRE.ReplaceAllString(path, "{${1}}")
}

// ModularJSON is the render context of a command's modular branch. The statements
// are Go source that service.go.tmpl places in the branch.
type ModularJSON struct {
	// Group is the name that sdkgo.UseModular selects the SDK of.
	Group string

	// Constructor creates the sdk-go client, and Method is the method it calls.
	Constructor string
	Method      string

	// Request is the Go type of the request, and Var the variable that holds it.
	Request string
	Var     string

	// Setup allocates the message that the request body field of cli_v1 names, which
	// the classic path allocates too.
	Setup string

	// JSONTarget is the message that --json decodes into, and JSONSchema its key in
	// climodMapping.
	JSONTarget string
	JSONSchema string

	// Flags copy the values of the flags into the request, before --json is decoded,
	// as the classic flags write the classic request before it.
	Flags []string

	// Args set the request fields of the positional arguments, one per argument.
	Args []string

	// Params parse the flags that hold a timestamp, a duration or a field mask, after
	// --json, as the classic path does.
	Params []string

	// Required sends the zero value of a required field that nothing set, which the
	// classic SDK sends because its JSON tag has no omitempty.
	Required []string

	// HasResponse reports that the method returns a response, which an empty classic
	// response leaves unrendered.
	HasResponse bool

	// Iterator is the method that iterates over a paginated method's items, of type
	// Item. Items is the field of the response that holds the items when the method
	// has no iterator.
	Iterator string
	Items    string
	Item     string
}

// modularPlanner plans the modular branches of one batch.
type modularPlanner struct {
	climod  *climodDoc
	classic map[string]*clijson.SchemaJSON
	byKey   map[string]*climodMethod
}

func newModularPlanner(
	doc *climodDoc,
	classic map[string]*clijson.SchemaJSON,
) *modularPlanner {
	byKey := make(map[string]*climodMethod, len(doc.Methods))
	for _, m := range doc.Methods {
		byKey[m.JoinKey] = m
	}
	return &modularPlanner{climod: doc, classic: classic, byKey: byKey}
}

// serviceImports names the sdk-go packages that one service's modular branches use.
type serviceImports struct {
	// reserved are the names the generated file already uses for its imports.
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

// templateImports are the package names service.go.tmpl imports.
var templateImports = []string{
	"context", "json", "errors", "fmt", "strings", "time", "cmdio", "cmdctx", "flags",
	"root", "sdkgo", "api", "duration", "fieldmask", "sdktime", "listing", "cobra",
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

// alias imports the sdk-go package at the climod package path pkg. It always names
// the import, since the last element of the path, such as v2, is not its name.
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

// classicOnly is the reason that a command can't use the modular Go SDK.
type classicOnly string

func classicOnlyf(format string, args ...any) classicOnly {
	return classicOnly(fmt.Sprintf(format, args...))
}

// plan returns the modular branch of method m of service s, or why it can't have one.
func (p *modularPlanner) plan(
	s *ServiceJSON, m *MethodJSON, imports *serviceImports,
) (*ModularJSON, classicOnly) {
	if m.Verb == "" {
		return nil, classicOnlyf("cli.json gives no HTTP verb for %s", m.Path)
	}
	key := joinKey(m.Verb, m.Path)
	cm := p.byKey[key]
	switch {
	case cm == nil:
		return nil, classicOnlyf("no sdk-go method for %s", key)
	case m.Wait != nil || cm.Wait != nil:
		return nil, "the command waits for a state, which the modular path doesn't do yet"
	case m.LongRunningOperation != nil || cm.LongRunningOperation != nil:
		return nil, "the command waits for a long-running operation, " +
			"which the modular path doesn't do yet"
	case m.IsResponseByteStream:
		return nil, "the response is a byte stream"
	case !cm.RequestJSON:
		return nil, classicOnlyf("sdk-go's %s has no JSON methods", cm.Request)
	}

	pkg := s.Package.Name
	client := imports.alias(strings.TrimPrefix(cm.Package, sdkGoImportPrefix))
	mod := &ModularJSON{
		Group:       s.commandGroup(),
		Constructor: client + "." + cm.Constructor,
		Method:      cm.Method,
		Request:     imports.qualify(cm.Request),
		Var:         m.CamelName() + "ModularReq",
		HasResponse: cm.Response != "",
	}

	// The message that --json and the request body fields of cli_v1 write.
	bodySchema := cm.Request
	bodyExpr := mod.Var
	bodyPointer := false
	if f := m.RequestBodyField; f != nil {
		mf := p.field(cm.Request, f.Name)
		if mf == nil || mf.Ref == "" || mf.OneofVariant != "" {
			return nil, classicOnlyf(
				"request body field %s isn't a message field of sdk-go's %s",
				f.Name,
				cm.Request,
			)
		}
		bodySchema = mf.Ref
		bodyExpr = mod.Var + "." + mf.Go
		bodyPointer = mf.Pointer
		if mf.Pointer {
			mod.Setup = fmt.Sprintf("%s = &%s{}", bodyExpr, imports.qualify(mf.Ref))
		}
	}

	if m.canUseJSON() {
		classicKey := pkg + "." + m.Request.PascalName
		if m.RequestBodyField != nil {
			classicKey = pkg + "." + m.RequestBodyField.Entity.PascalName
		}
		if reason := p.missing("request", classicKey, bodySchema); reason != "" {
			return nil, reason
		}
		mod.JSONSchema = bodySchema
		mod.JSONTarget = "&" + bodyExpr
		if bodyPointer {
			mod.JSONTarget = bodyExpr
		}
	}

	// target returns the message that holds request field f, its climod field and the
	// message's package.
	target := func(f *FieldJSON) (string, *sdkgo.Field, string, classicOnly) {
		if m.RequestBodyField != nil && !f.IsPath && !f.IsQuery {
			mf := p.field(bodySchema, f.Name)
			if mf == nil {
				return "", nil, "", classicOnlyf(
					"request field %s.%s isn't in sdk-go's %s",
					m.RequestBodyField.Name,
					f.Name,
					bodySchema,
				)
			}
			return bodyExpr, mf, schemaPackage(bodySchema), ""
		}
		mf := p.field(cm.Request, f.Name)
		if mf == nil {
			return "", nil, "", classicOnlyf("request field %s isn't in sdk-go's %s",
				f.Name, cm.Request)
		}
		return mod.Var, mf, schemaPackage(cm.Request), ""
	}

	for _, b := range flagBindings(m) {
		holder, mf, fpkg, reason := target(b.field)
		if reason != "" {
			return nil, reason
		}
		if b.param {
			stmt, reason := parseWellKnown(b.field, mf, holder, b.classic)
			if reason != "" {
				return nil, reason
			}
			mod.Params = append(
				mod.Params,
				fmt.Sprintf("if %s != \"\" {\n%s\n}", b.classic, stmt),
			)
			continue
		}
		value, sent, reason := p.convert(b.field, mf, b.classic, imports)
		if reason != "" {
			return nil, reason
		}
		mod.Flags = append(mod.Flags,
			fmt.Sprintf("if %s {\n%s\n}", sent, assign(holder, mf, fpkg, value, imports)))
	}

	for i, f := range m.RequiredPositionalArguments {
		holder, mf, fpkg, reason := target(f)
		if reason != "" {
			return nil, reason
		}
		arg := fmt.Sprintf("args[%d]", i)
		e := f.Entity
		switch {
		case e.IsTimestamp || e.IsDuration || e.IsFieldMask:
			stmt, reason := parseWellKnown(f, mf, holder, arg)
			if reason != "" {
				return nil, reason
			}
			mod.Args = append(mod.Args, fmt.Sprintf("if %s != \"\" {\n%s\n}", arg, stmt))
		case e.IsString:
			value, _, reason := p.convert(f, mf, arg, imports)
			if reason != "" {
				return nil, reason
			}
			mod.Args = append(mod.Args, assign(holder, mf, fpkg, value, imports))
		default:
			// fmt.Sscan parses the argument as it parses the classic field, since the
			// two have the same kind.
			if _, _, reason := p.convert(f, mf, arg, imports); reason != "" {
				return nil, reason
			}
			goType, _ := p.goType(mf, imports)
			v := f.CamelName() + "Arg"
			mod.Args = append(mod.Args, fmt.Sprintf(
				"var %s %s\n"+
					"_, err = fmt.Sscan(%s, &%s)\n"+
					"if err != nil {\nreturn fmt.Errorf(\"invalid %s: %%s\", %s)\n}\n%s",
				v,
				goType,
				arg,
				v,
				f.ConstantName(),
				arg,
				assign(holder, mf, fpkg, v, imports),
			))
		}
	}

	for _, f := range m.AllFields {
		if !f.Required || f.IsPath || f.IsQuery {
			continue
		}
		// AllFields lists the request body field itself, which Setup allocates.
		if m.RequestBodyField != nil && f.Name == m.RequestBodyField.Name {
			continue
		}
		holder, mf, _, reason := target(f)
		if reason != "" {
			return nil, reason
		}
		zero := zeroValue(mf)
		if !mf.Pointer || mf.OneofVariant != "" || zero == "" {
			continue
		}
		field := holder + "." + mf.Go
		mod.Required = append(mod.Required,
			fmt.Sprintf("if %s == nil {\n%s = new(%s)\n}", field, field, zero))
	}

	if m.Response != nil && !m.Response.IsEmptyResponse {
		switch {
		case cm.Response == "":
			return nil, "sdk-go's method returns no response"
		case !cm.ResponseJSON:
			return nil, classicOnlyf("sdk-go's %s has no JSON methods", cm.Response)
		}
		classicKey := pkg + "." + m.Response.PascalName
		if reason := p.missing("response", classicKey, cm.Response); reason != "" {
			return nil, reason
		}
		if m.Pagination != nil {
			switch field := p.listField(cm.Response); {
			case cm.Pagination != nil:
				mod.Iterator = cm.Pagination.Iterator
				mod.Item = "*" + imports.qualify(cm.Pagination.Item)
			case field != nil:
				mod.Items = field.Go
				mod.Item = imports.qualify(field.Ref)
			default:
				return nil, "the classic SDK lists every page, " +
					"and sdk-go's method has no iterator"
			}
		}
	}
	return mod, ""
}

// commandGroup returns the command of service s as typed after "databricks", such as
// "account settings csp-enablement-account". It also names the group for
// sdkgo.UseModular. A subservice nests under its parent, which says whether it is an
// account service.
func (s *ServiceJSON) commandGroup() string {
	name := s.TrimPrefix("account").KebabName
	root := s
	if p := s.ParentService; p != nil {
		name = p.TrimPrefix("account").KebabName + " " + name
		root = p
	}
	if root.IsAccounts {
		return "account " + name
	}
	return name
}

func (m *MethodJSON) canUseJSON() bool {
	// The service template never gives http-request a --json flag.
	return m.CanUseJson && m.Request != nil && m.KebabName() != "http-request"
}

func (p *modularPlanner) field(schema, name string) *sdkgo.Field {
	s := p.climod.Schemas[schema]
	if s == nil {
		return nil
	}
	return s.Fields[name]
}

// listField returns the only field of a response, when it is a list of messages.
func (p *modularPlanner) listField(response string) *sdkgo.Field {
	s := p.climod.Schemas[response]
	if s == nil || len(s.Fields) != 1 {
		return nil
	}
	for _, f := range s.Fields {
		isMessageList := f.Type == sdkgo.JSONTypeArray && f.Items == sdkgo.JSONTypeObject
		if isMessageList && f.Ref != "" {
			return f
		}
	}
	return nil
}

// missing returns why the fields of the classic schema classicKey, and of the
// messages they hold, aren't all in climod's schema climodKey under the same JSON
// names, or "" when they are.
func (p *modularPlanner) missing(kind, classicKey, climodKey string) classicOnly {
	return p.walk(kind, classicKey, climodKey, "", map[[2]string]bool{})
}

func (p *modularPlanner) walk(
	kind, classicKey, climodKey, prefix string, seen map[[2]string]bool,
) classicOnly {
	if seen[[2]string{classicKey, climodKey}] {
		return ""
	}
	seen[[2]string{classicKey, climodKey}] = true
	cs := p.classic[classicKey]
	if cs == nil {
		return classicOnlyf("cli.json has no schema %s for the %s", classicKey, kind)
	}
	ms := p.climod.Schemas[climodKey]
	if ms == nil {
		return classicOnlyf("climod has no schema %s for the %s", climodKey, kind)
	}
	for _, name := range slices.Sorted(maps.Keys(cs.Fields)) {
		cf := cs.Fields[name]
		mf := ms.Fields[name]
		if mf == nil {
			return classicOnlyf(
				"%s field %s%s isn't in sdk-go's %s",
				kind,
				prefix,
				name,
				climodKey,
			)
		}
		if mf.Ref == "" || p.climod.Schemas[mf.Ref] == nil {
			continue
		}
		switch {
		case mf.Type == sdkgo.JSONTypeObject:
			nested := p.classic[cf.Ref]
			if cf.Ref == "" || nested == nil || nested.Enum != nil {
				continue
			}
			reason := p.walk(kind, cf.Ref, mf.Ref, prefix+name+".", seen)
			if reason != "" {
				return reason
			}
		case (mf.Type == sdkgo.JSONTypeArray || mf.Type == sdkgo.JSONTypeMap) &&
			mf.Items == sdkgo.JSONTypeObject:
			// cli.json names no schema for the items of a list or a map, so they are
			// paired by the name of sdk-go's type in the classic package.
			typeName := mf.Ref[strings.LastIndex(mf.Ref, ".")+1:]
			item := schemaPackageName(classicKey) + "." + typeName
			if p.classic[item] == nil {
				return classicOnlyf(
					"cli.json has no schema %s for the items of %s field %s%s",
					item,
					kind,
					prefix,
					name,
				)
			}
			reason := p.walk(kind, item, mf.Ref, prefix+name+"[*].", seen)
			if reason != "" {
				return reason
			}
		}
	}
	return ""
}

// schemaPackage returns the package path of a climod key, such as "clusterpolicies/v2".
func schemaPackage(key string) string {
	return key[:strings.LastIndex(key, ".")]
}

// schemaPackageName returns the package of a classic schema key, such as "compute".
func schemaPackageName(key string) string {
	pkg, _, _ := strings.Cut(key, ".")
	return pkg
}

// goType returns the Go type of a scalar climod field, or why it has none.
func (p *modularPlanner) goType(
	f *sdkgo.Field,
	imports *serviceImports,
) (string, string) {
	if f.Enum != "" {
		e := p.climod.Enums[f.Enum]
		if e == nil {
			return "", "climod has no enum " + f.Enum
		}
		return imports.alias(schemaPackage(f.Enum)) + "." + e.Go, ""
	}
	switch f.Type {
	case sdkgo.JSONTypeString:
		return "string", ""
	case sdkgo.JSONTypeBoolean:
		return "bool", ""
	case sdkgo.JSONTypeInteger:
		if f.Int64 {
			return "int64", ""
		}
		return "int", ""
	case sdkgo.JSONTypeNumber:
		if f.Float32 {
			return "float32", ""
		}
		return "float64", ""
	default:
		return "", fmt.Sprintf("sdk-go's field is a %s", f.Type)
	}
}

// convert returns the expression that turns the classic value expr of field f into
// the value of climod field mf, and the condition under which the classic SDK sends
// the value: the classic flags write fields whose JSON tags have omitempty.
func (p *modularPlanner) convert(
	f *FieldJSON, mf *sdkgo.Field, expr string, imports *serviceImports,
) (string, string, classicOnly) {
	e := f.Entity
	mismatch := typeMismatch(f.Name, classicKind(e), string(mf.Type))
	goType, reason := p.goType(mf, imports)
	if reason != "" {
		return "", "", mismatch
	}
	switch {
	case e.IsString || len(e.Enum) > 0:
		if mf.Enum == "" && mf.Type != sdkgo.JSONTypeString {
			return "", "", mismatch
		}
		if goType != "string" || len(e.Enum) > 0 {
			return goType + "(" + expr + ")", expr + ` != ""`, ""
		}
		return expr, expr + ` != ""`, ""
	case e.IsBool:
		if goType != "bool" {
			return "", "", mismatch
		}
		return expr, expr, ""
	case e.IsInt64 || e.IsInt:
		if mf.Type != sdkgo.JSONTypeInteger {
			return "", "", mismatch
		}
		if (goType == "int64") != e.IsInt64 {
			return goType + "(" + expr + ")", expr + " != 0", ""
		}
		return expr, expr + " != 0", ""
	case e.IsFloat64:
		if mf.Type != sdkgo.JSONTypeNumber {
			return "", "", mismatch
		}
		if goType != "float64" {
			return goType + "(" + expr + ")", expr + " != 0", ""
		}
		return expr, expr + " != 0", ""
	}
	return "", "", mismatch
}

func typeMismatch(field, classic, sdkGo string) classicOnly {
	return classicOnlyf(
		"request field %s has type %s in the classic SDK and %s in sdk-go",
		field, classic, sdkGo)
}

// classicKind names the JSON type of a classic scalar field, as climod names its types.
func classicKind(e *EntityJSON) string {
	switch {
	case e.IsString, len(e.Enum) > 0:
		return "string"
	case e.IsBool:
		return "boolean"
	case e.IsInt, e.IsInt64:
		return "integer"
	case e.IsFloat64:
		return "number"
	}
	return "non-scalar"
}

// parseWellKnown returns the statements that decode the string expr into the
// timestamp, duration or field mask of climod field mf, with the classic error.
func parseWellKnown(
	f *FieldJSON,
	mf *sdkgo.Field,
	holder, expr string,
) (string, classicOnly) {
	want := sdkgo.JSONTypeTimestamp
	switch {
	case f.Entity.IsDuration:
		want = sdkgo.JSONTypeDuration
	case f.Entity.IsFieldMask:
		want = sdkgo.JSONTypeFieldMask
	}
	if mf.Type != want {
		return "", typeMismatch(f.Name, string(want), string(mf.Type))
	}
	if mf.OneofVariant != "" {
		return "", classicOnlyf(
			"request field %s is a oneof member that holds a %s",
			f.Name,
			mf.Type,
		)
	}
	// Each type decodes from its JSON string, and the JSON of a field mask is the
	// comma-separated paths that the classic path splits.
	return fmt.Sprintf(
		"err = json.Unmarshal([]byte(fmt.Sprintf(\"\\\"%%s\\\"\", %s)), &%s.%s)\n"+
			"if err != nil {\nreturn fmt.Errorf(\"invalid %s: %%s\", %s)\n}",
		expr,
		holder,
		mf.Go,
		f.ConstantName(),
		expr,
	), ""
}

// assign returns the statement that sets climod field mf of the message holder, of
// the package pkg, to value.
func assign(
	holder string,
	mf *sdkgo.Field,
	pkg, value string,
	imports *serviceImports,
) string {
	if mf.OneofVariant != "" {
		dot := strings.LastIndex(mf.Go, ".")
		return fmt.Sprintf(
			"%s.%s = &%s.%s{%s: %s}",
			holder,
			mf.Go[:dot],
			imports.alias(pkg),
			mf.OneofVariant,
			mf.Go[dot+1:],
			value,
		)
	}
	if mf.Pointer {
		value = "new(" + value + ")"
	}
	return fmt.Sprintf("%s.%s = %s", holder, mf.Go, value)
}

// zeroValue returns the zero value of a scalar climod field as an expression of its
// Go type, or "" for any other field.
func zeroValue(f *sdkgo.Field) string {
	if f.Enum != "" {
		return ""
	}
	switch f.Type {
	case sdkgo.JSONTypeString:
		return `""`
	case sdkgo.JSONTypeBoolean:
		return "false"
	case sdkgo.JSONTypeInteger:
		if f.Int64 {
			return "int64(0)"
		}
		return "0"
	case sdkgo.JSONTypeNumber:
		if f.Float32 {
			return "float32(0)"
		}
		return "0.0"
	default:
		return ""
	}
}

// flagBinding is a request field that a command reads from a flag.
type flagBinding struct {
	field *FieldJSON

	// flag is the flag's name.
	flag string

	// classic is the Go variable that the flag writes.
	classic string

	// param reports that the flag is a string that the command parses into the
	// field, as for a timestamp.
	param bool
}

// clusterEvents is the path of the method that service.go.tmpl gives the pagination
// flags of cli_v0.
const clusterEvents = "/api/2.1/clusters/events"

// flagBindings returns the request fields that service.go.tmpl gives a flag, in the
// order of its flags. It follows the template's choice of fields field by field.
func flagBindings(m *MethodJSON) []flagBinding {
	request := m.Request
	if m.RequestBodyField != nil {
		request = m.RequestBodyField.Entity
	}
	if m.IsLegacyEmptyRequest || request == nil {
		return nil
	}
	reqVar := m.CamelName() + "Req"
	bodyObj := func(f *FieldJSON) string {
		if m.RequestBodyField != nil && !f.IsPath && !f.IsQuery {
			return reqVar + "." + m.RequestBodyField.PascalName() + "." + f.PascalName()
		}
		return reqVar + "." + f.PascalName()
	}
	bind := func(f *FieldJSON) flagBinding {
		return flagBinding{field: f, flag: f.KebabName(), classic: bodyObj(f)}
	}
	pg := m.Pagination

	var out []flagBinding
	if !m.IsJsonOnly {
		hasPageSize := slices.ContainsFunc(m.AllFields, func(f *FieldJSON) bool {
			return !f.Required && f.KebabName() == "page-size"
		})
		for _, f := range m.AllFields {
			if f.Required {
				continue
			}
			e := f.Entity
			switch {
			case pg != nil && isPaginationField(m, f):
			case pg != nil && f.KebabName() == "limit" && hasPageSize:
			case pg != nil && f.KebabName() == "limit":
				out = append(
					out,
					flagBinding{field: f, flag: "page-size", classic: bodyObj(f)},
				)
			case e.IsObject, e.IsAny, e.ArrayValue != nil, e.MapValue != nil,
				f.IsComputed, f.IsOutputOnly:
			case e.IsDuration || e.IsTimestamp || e.IsFieldMask:
				out = append(out, flagBinding{
					field:   f,
					flag:    f.KebabName(),
					classic: f.CamelName() + "Param",
					param:   true,
				})
			default:
				out = append(out, bind(f))
			}
		}
	}
	if pg == nil {
		return out
	}
	hidden := func(f *FieldJSON) {
		out = append(
			out,
			flagBinding{
				field:   f,
				flag:    f.KebabName(),
				classic: reqVar + "." + f.PascalName(),
			},
		)
	}
	if m.Path == clusterEvents {
		for _, f := range m.AllFields {
			if f.Name == "offset" {
				hidden(f)
			}
		}
	} else if pg.Token != nil && pg.Token.PollField != nil {
		hidden(pg.Token.PollField)
	}
	if pg.Offset != nil {
		hidden(pg.Offset)
	}
	if pg.Limit != nil && pg.Limit.KebabName() != "limit" {
		hidden(pg.Limit)
	}
	if pg.MaxResults != nil {
		hidden(pg.MaxResults)
	}
	return out
}

// isPaginationField reports whether f is a field that service.go.tmpl gives one of the
// hidden pagination flags, or none, instead of a regular flag.
func isPaginationField(m *MethodJSON, f *FieldJSON) bool {
	pg := m.Pagination
	token := pg.Token != nil && pg.Token.PollField != nil
	isToken := token && f.Name == pg.Token.PollField.Name
	return isToken && m.Path != clusterEvents ||
		pg.Offset != nil && f.Name == pg.Offset.Name ||
		pg.Limit != nil && f.Name == pg.Limit.Name ||
		pg.MaxResults != nil && f.Name == pg.MaxResults.Name ||
		m.Path == clusterEvents && (f.Name == "offset" || f.Name == "limit")
}
