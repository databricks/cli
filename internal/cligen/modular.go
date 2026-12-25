package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/databricks/cli/libs/sdkgo"
)

// modularGroups lists the command groups whose commands get a constructor on the modular
// Go SDK (github.com/databricks/sdk-go), which sdkgo.NewCommand picks when
// DATABRICKS_CLI_GO_SDK selects it. A command of such a group without a plan keeps only
// its legacy constructor.
var modularGroups = map[string]bool{
	"access-control":                              true,
	"account access-control":                      true,
	"account custom-app-integration":              true,
	"account endpoints":                           true,
	"account federation-policy":                   true,
	"account groups-v2":                           true,
	"account metastores":                          true,
	"account network-connectivity":                true,
	"account network-policies":                    true,
	"account o-auth-published-apps":               true,
	"account published-app-integration":           true,
	"account service-principal-federation-policy": true,
	"account service-principals-v2":               true,
	"account settings-v2":                         true,
	"account usage-dashboards":                    true,
	"account users-v2":                            true,
	"account workspace-assignment":                true,
	"account workspace-network-configuration":     true,
	"agent-bricks":                                true,
	"agent-kit":                                   true,
	"ai-functions":                                true,
	"artifact-allowlists":                         true,
	"assume-group":                                true,
	"catalogs":                                    true,
	"clean-room-asset-revisions":                  true,
	"clean-room-task-runs":                        true,
	"cluster-policies":                            true,
	"compute-migrations":                          true,
	"connections":                                 true,
	"consumer-fulfillments":                       true,
	"consumer-installations":                      true,
	"consumer-listings":                           true,
	"consumer-personalization-requests":           true,
	"consumer-providers":                          true,
	"credentials":                                 true,
	"credentials-manager":                         true,
	"current-user":                                true,
	"experiments":                                 true,
	"external-locations":                          true,
	"functions":                                   true,
	"grants":                                      true,
	"groups-v2":                                   true,
	"jobs":                                        true,
	"lakeview-embedded":                           true,
	"metastores":                                  true,
	"model-versions":                              true,
	"notification-destinations":                   true,
	"online-tables":                               true,
	"permission-migration":                        true,
	"permissions":                                 true,
	"pipelines":                                   true,
	"policy-compliance-for-clusters":              true,
	"policy-compliance-for-jobs":                  true,
	"policy-families":                             true,
	"postgres":                                    true,
	"provider-exchange-filters":                   true,
	"provider-exchanges":                          true,
	"provider-files":                              true,
	"provider-listings":                           true,
	"provider-personalization-requests":           true,
	"provider-provider-analytics-dashboards":      true,
	"provider-providers":                          true,
	"recipient-activation":                        true,
	"recipient-federation-policies":               true,
	"resource-quotas":                             true,
	"schemas":                                     true,
	"service-principals-v2":                       true,
	"statement-execution-v2":                      true,
	"storage-credentials":                         true,
	"system-schemas":                              true,
	"table-constraints":                           true,
	"tables":                                      true,
	"temporary-path-credentials":                  true,
	"temporary-table-credentials":                 true,
	"temporary-volume-credentials":                true,
	"users-v2":                                    true,
	"volumes":                                     true,
	"workspace-bindings":                          true,
	"workspace-settings-v2":                       true,
}

// ModularJSON is the render context of a command's modular constructor: its plan, with
// the Go expressions that service.go.tmpl writes.
type ModularJSON struct {
	*ModularPlan

	// New is the sdk-go client's constructor.
	New string

	// Request is the sdk-go request type, Req the variable that holds it, and Body the
	// message that the request body fields set.
	Request string
	Req     string
	Body    string

	// BodySetup allocates the body's message, JSONTarget is the message that --json
	// decodes into, and JSONKey is the key of its schema in the group's mapping.
	BodySetup  string
	JSONTarget string
	JSONKey    string

	Flags    []ModularFlagJSON
	Args     []ModularFieldJSON
	Required []ModularFieldJSON

	// List is how a paginated command iterates over its items, and Prompt how its name
	// prompt lists names.
	List   *ModularListJSON
	Prompt *ModularPromptJSON

	// Wait is how a command that waits for a state polls its object.
	Wait *ModularWaitJSON

	// Operation is how a command that starts a long-running operation gets it.
	Operation *ModularOperationJSON

	// Raw is the sdkgo.RawFields literal of the raw JSON fields of the message that the
	// command prints, or "" when it has none.
	Raw string
}

// ModularOperationJSON is how a modular constructor gets the long-running operation that
// it starts.
type ModularOperationJSON struct {
	// Get is the method that gets the operation, Request its request type, and Name the
	// field of the request that takes the operation's name.
	Get     string
	Request string
	Name    string

	// Result reports whether the operation returns a result once it completes.
	Result bool

	// Raw is the sdkgo.RawFields literal of the raw JSON fields of the operation that Get
	// returns, or "" when it has none.
	Raw string
}

// ModularWaitJSON is how a modular constructor polls the object of its wait.
type ModularWaitJSON struct {
	// Poll is the method that gets the object, Request its request type, Object the
	// object's type, and Bindings the fields of the request.
	Poll     string
	Request  string
	Object   string
	Bindings []ModularBindingJSON

	// Success and Failure are the Go literals of the states that end the wait, or "" for
	// none.
	Success string
	Failure string

	// State and Message read the state and the status message of the object named r;
	// Message is nil for an object without a status message.
	State   ModularPathJSON
	Message *ModularPathJSON
}

// ModularBindingJSON sets the poll's request field Field to the Go expression Value.
type ModularBindingJSON struct {
	Field string
	Value string
}

// ModularPathJSON reads a string field of the object named r. While Head, the message at
// the start of a longer path, is unset, the object holds no value, as the classic waiters
// read it; Guards are the other pointers along the path, and Value is the string.
type ModularPathJSON struct {
	Head   string
	Guards []string
	Value  string
}

// ModularFieldJSON is a request field that an input sets.
type ModularFieldJSON struct {
	Field *FieldJSON

	// Target is the field as a Go expression, such as "createReq.Name".
	Target string

	// Pointer reports that the Go field is a pointer, and GoType is its Go type, a scalar
	// type, a qualified enum or message type or sdk-go's qualified timestamp type.
	Pointer bool
	GoType  string

	// Unscannable reports a message or a list argument that the constructor doesn't set:
	// without --json, it returns the legacy command's invalid <ARG> error, since fmt.Sscan
	// can't scan a message or a list.
	Unscannable bool

	// Message reports that the field holds a message, which a required field that nothing
	// sets gets empty.
	Message bool

	// Parents are the messages that hold the field of a nested path parameter through a
	// pointer, outermost first, which the command allocates when they are nil.
	Parents []ModularParentJSON
}

// ModularParentJSON is a message that holds a request field through a pointer.
type ModularParentJSON struct {
	// Target is the pointer as a Go expression, such as "createReq.Budget", and Type is
	// the qualified type of its message.
	Target string
	Type   string
}

// ModularFlagJSON is a request field that a flag sets.
type ModularFlagJSON struct {
	ModularFieldJSON

	Name string

	// Kind is "ptr", "value", "enum", "int-ptr" or "timestamp", as FlagKind, and ArgType
	// is the FlagSet method of a value flag.
	Kind    string
	ArgType string

	EnumType   string
	EnumValues []string

	// Hidden and Usage are FlagPlan's.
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

	// StartIndex and Count are ListPlan's.
	StartIndex string
	Count      string
}

// ModularPromptJSON is how a name prompt lists names.
type ModularPromptJSON struct {
	ModularListJSON

	// Request is the list method's request type, and Name is the Go path of the field of
	// an item that the prompt shows, such as "Settings.Name".
	Request string
	Name    string

	// NameValue and IDValue read the name and the id of an item named item, and IDType
	// is the id's Go type, "string" or "int64".
	NameValue ModularValueJSON
	IDValue   ModularValueJSON
	IDType    string
}

// ModularValueJSON reads a scalar field of a message as a pointer, such as a *string.
type ModularValueJSON struct {
	// Nils are the pointer messages on the way to the field, outermost first, such as
	// "item.Settings". The value is nil when one of them is, since a response can leave
	// a message out.
	Nils []string

	// Value is the pointer to the field, such as "item.Settings.Name".
	Value string
}

// planModularGroups sets the modular constructors of the commands of groups, the request
// types of their modular override hooks, and their imports, which tmpl, the service
// template, writes. It returns the climod mapping files to write, keyed by their paths.
func planModularGroups(
	batch *CommandsBlock,
	planner *modularPlanner,
	groups map[string]bool,
	tmpl *template.Template,
) (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, s := range batch.Services {
		if !groups[s.commandGroup()] {
			continue
		}
		imports, err := newServiceImports(tmpl, s)
		if err != nil {
			return nil, fmt.Errorf("read the imports of %s: %w", s.Name, err)
		}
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
			m.Modular = newModularJSON(m, plan, planner, imports)
		}
		s.ModularImports = imports.list()
		views := serviceJSONViews(s)
		keys := jsonKeys(views)
		for _, m := range s.Methods {
			if m.Modular != nil && m.Modular.JSONRoot.Climod != "" {
				m.Modular.JSONKey = keys[m.Modular.JSONRoot]
			}
		}
		mapping, err := renderMapping(s, planner.climod, views, keys)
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
	m *MethodJSON, plan *ModularPlan, p *modularPlanner, imports *serviceImports,
) *ModularJSON {
	cm := plan.Method
	mod := &ModularJSON{
		ModularPlan: plan,
		New:         imports.alias(strings.TrimPrefix(cm.Package, sdkGoImportPrefix)) + "." + cm.Constructor,
		Request:     imports.qualify(cm.Request),
		Req:         m.CamelName() + "Req",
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
		var parents []ModularParentJSON
		for _, parent := range fp.Parents {
			holder += "." + parent.Go
			if parent.Pointer {
				parents = append(parents, ModularParentJSON{
					Target: holder,
					Type:   imports.qualify(parent.Ref),
				})
			}
		}
		f := ModularFieldJSON{
			Field:       fp.Field,
			Target:      holder + "." + fp.Climod.Go,
			Pointer:     fp.Climod.Pointer,
			GoType:      fp.GoType,
			Unscannable: fp.Unscannable,
			Parents:     parents,
		}
		// The template never writes an Unscannable field's type, such as the enum of a list
		// of enums, so importing its package would leave the import unused.
		if fp.Unscannable {
			return f
		}
		if e := p.climod.Enums[fp.Climod.Enum]; e != nil {
			f.GoType = imports.alias(schemaPackage(fp.Climod.Enum)) + "." + e.Go
		} else if isMessage(fp.Climod) {
			f.GoType = imports.qualify(fp.Climod.Ref)
			f.Message = true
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
		case FlagIntPtr:
			flag.Kind = "int-ptr"
		case FlagTimestamp:
			flag.Kind = "timestamp"
			flag.GoType = imports.qualify(f.GoType)
		}
		mod.Flags = append(mod.Flags, flag)
	}
	for _, a := range plan.Args {
		mod.Args = append(mod.Args, field(a))
	}
	for _, r := range plan.Required {
		mod.Required = append(mod.Required, field(r))
	}
	if plan.List != nil {
		mod.List = listJSON(cm, *plan.List, imports)
	}
	if pr := plan.Prompt; pr != nil {
		mod.Prompt = &ModularPromptJSON{
			ModularListJSON: *listJSON(pr.Method, pr.List, imports),
			Request:         imports.qualify(pr.Method.Request),
			Name:            pr.Name.GoPath(),
			NameValue:       readValue("item", pr.Name),
			IDValue:         readValue("item", pr.ID),
			IDType:          goType(pr.ID[len(pr.ID)-1]),
		}
	}
	if w := plan.Wait; w != nil {
		mod.Wait = waitJSON(w, mod.Req, imports)
	}
	if op := plan.Operation; op != nil {
		mod.Operation = &ModularOperationJSON{
			Get:     op.Get.Method,
			Request: imports.qualify(op.Get.Request),
			Name:    op.Name.Go,
			Result:  op.Result != "",
			Raw:     rawFieldsLiteral(p.rawFields(op.Get.Response, nil)),
		}
	}
	mod.Raw = rawFieldsLiteral(p.rawFields(printedMessage(plan), nil))
	return mod
}

// printedMessage returns the climod key of the message that the command of plan prints
// as the service.go.tmpl renders it, or "" for none: the object that a wait polls, the
// result of an operation, an item of a list or the response.
func printedMessage(plan *ModularPlan) string {
	switch {
	case plan.Wait != nil:
		return plan.Wait.Object
	case plan.Operation != nil:
		return plan.Operation.Result
	case plan.List != nil:
		return plan.List.Item
	}
	return plan.Method.Response
}

// rawFields returns the fields of climod schema key that hold raw JSON, and those of the
// messages and lists of messages that it holds, or nil for none. It doesn't descend into
// maps, or into a message already on path (the messages above key), because
// sdkgo.RawFields can't name raw fields there, so sdkgo.Render sorts the keys inside those.
func (p *modularPlanner) rawFields(key string, path []string) sdkgo.RawFields {
	s := p.climod.Schemas[key]
	if s == nil || slices.Contains(path, key) {
		return nil
	}
	path = append(path, key)
	var raw sdkgo.RawFields
	for name, f := range s.Fields {
		var inner sdkgo.RawFields
		switch {
		case f.Type == sdkgo.JSONTypeAny ||
			f.Type == sdkgo.JSONTypeArray && f.Items == sdkgo.JSONTypeAny:
		case f.Type == sdkgo.JSONTypeObject || f.Type == sdkgo.JSONTypeArray:
			inner = p.rawFields(f.Ref, path)
			if inner == nil {
				continue
			}
		default:
			continue
		}
		if raw == nil {
			raw = sdkgo.RawFields{}
		}
		raw[name] = inner
	}
	return raw
}

// rawFieldsLiteral returns the Go literal of raw, or "" for nil.
func rawFieldsLiteral(raw sdkgo.RawFields) string {
	if raw == nil {
		return ""
	}
	return "sdkgo.RawFields" + rawFieldsElements(raw)
}

// rawFieldsElements returns the elements of the literal of raw, with the type of each
// inner literal elided, or "nil" for nil.
func rawFieldsElements(raw sdkgo.RawFields) string {
	if raw == nil {
		return "nil"
	}
	elements := make([]string, 0, len(raw))
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		elements = append(elements, strconv.Quote(name)+": "+rawFieldsElements(raw[name]))
	}
	return "{" + strings.Join(elements, ", ") + "}"
}

// waitJSON returns how the modular constructor polls the object of wait plan w, whose
// command's request is the variable req.
func waitJSON(w *WaitPlan, req string, imports *serviceImports) *ModularWaitJSON {
	state := waitPathJSON(w.Status)
	// While the message that holds the state is unset, the object has no state.
	if state.Head != "" {
		state.Guards = append([]string{state.Head}, state.Guards...)
		state.Head = ""
	}
	wait := &ModularWaitJSON{
		Poll:    w.Poll.Method,
		Request: imports.qualify(w.Poll.Request),
		Object:  imports.qualify(w.Object),
		Success: stringsLiteral(w.Success),
		Failure: stringsLiteral(w.Failure),
		State:   state,
	}
	for _, b := range w.Bindings {
		wait.Bindings = append(wait.Bindings, ModularBindingJSON{
			Field: b.Poll.Go,
			Value: req + "." + b.Request.Go,
		})
	}
	if w.Message != nil {
		message := waitPathJSON(w.Message)
		wait.Message = &message
	}
	return wait
}

// waitPathJSON returns how the code reads the string at the end of path, climod's fields
// from the object named r.
func waitPathJSON(path []*sdkgo.Field) ModularPathJSON {
	var p ModularPathJSON
	expr := "r"
	for i, f := range path {
		expr += "." + f.Go
		switch {
		case !f.Pointer:
			// A field held by value is always set.
		case i == 0 && len(path) > 1:
			p.Head = expr
		default:
			p.Guards = append(p.Guards, expr)
		}
	}
	last := path[len(path)-1]
	if last.Pointer {
		expr = "*" + expr
	}
	p.Value = expr
	if last.Enum != "" {
		p.Value = "string(" + expr + ")"
	}
	return p
}

// stringsLiteral returns the Go literal of values, or "" for none.
func stringsLiteral(values []string) string {
	if len(values) == 0 {
		return ""
	}
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}
	return "[]string{" + strings.Join(quoted, ", ") + "}"
}

func listJSON(cm *climodMethod, list ListPlan, imports *serviceImports) *ModularListJSON {
	return &ModularListJSON{
		Method:     cm.Method,
		Iterator:   list.Iterator,
		Items:      list.ItemsField,
		Response:   imports.qualify(cm.Response),
		Item:       imports.qualify(list.Item),
		StartIndex: list.StartIndex,
		Count:      list.Count,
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

// readValue returns how to read the scalar field at the end of path from the message
// named v.
func readValue(v string, path FieldPath) ModularValueJSON {
	var r ModularValueJSON
	for _, f := range path[:len(path)-1] {
		v += "." + f.Go
		if f.Pointer {
			r.Nils = append(r.Nils, v)
		}
	}
	r.Value = valuePointer(v, path[len(path)-1])
	return r
}

// valuePointer returns the pointer to scalar field f of the message named v.
func valuePointer(v string, f *sdkgo.Field) string {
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
	// reserved are the names that the generated file's other imports take.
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

// newServiceImports reserves the names of the imports that the "imports" template of
// tmpl writes for s, before s has sdk-go imports.
func newServiceImports(tmpl *template.Template, s *ServiceJSON) (*serviceImports, error) {
	var sb strings.Builder
	sb.WriteString("package p\n\nimport (\n")
	if err := tmpl.ExecuteTemplate(&sb, "imports", s); err != nil {
		return nil, err
	}
	sb.WriteString("\n)\n")
	f, err := parser.ParseFile(token.NewFileSet(), "", sb.String(), parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	reserved := map[string]bool{}
	for _, imp := range f.Imports {
		reserved[importName(imp)] = true
	}
	return &serviceImports{reserved: reserved, byPath: map[string]string{}}, nil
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
// importable package, and the commands need only these schemas of it. It fails on a
// schema or enum that climod lacks, which the planner doesn't check for every field, and
// without which the command's --json fails. Each schema is a view of an sdk-go message
// under its key in keys, without the fields that the view omits.
func renderMapping(
	s *ServiceJSON,
	doc *climodDoc,
	views map[jsonView]*jsonViewFields,
	keys map[jsonView]string,
) ([]byte, error) {
	schemas := map[string]*sdkgo.Schema{}
	enums := map[string]bool{}
	var visit func(v jsonView) error
	visit = func(v jsonView) error {
		key := keys[v]
		if schemas[key] != nil {
			return nil
		}
		schema := doc.Schemas[v.Climod]
		if schema == nil {
			return fmt.Errorf("climod has no schema %s", v.Climod)
		}
		view := views[v]
		out := &sdkgo.Schema{Fields: map[string]*sdkgo.Field{}}
		schemas[key] = out
		for _, name := range slices.Sorted(maps.Keys(schema.Fields)) {
			if slices.Contains(view.Omits, name) {
				continue
			}
			f := *schema.Fields[name]
			if f.Enum != "" {
				if doc.Enums[f.Enum] == nil {
					return fmt.Errorf(
						"climod has no enum %s for field %s of %s", f.Enum, name, v.Climod)
				}
				enums[f.Enum] = true
			}
			if f.Ref != "" {
				// The planner gives no view of a message that climod lacks.
				child, ok := view.Refs[name]
				if !ok {
					return fmt.Errorf("climod has no schema %s", f.Ref)
				}
				if err := visit(child); err != nil {
					return err
				}
				f.Ref = keys[child]
			}
			out.Fields[name] = &f
		}
		return nil
	}
	for _, m := range s.Methods {
		if m.Modular != nil && m.Modular.JSONRoot.Climod != "" {
			if err := visit(m.Modular.JSONRoot); err != nil {
				return nil, err
			}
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
	sb.WriteString("// the --json flags of this group's commands decode, without the\n")
	sb.WriteString("// fields that the classic messages lack, and the enums of their\n")
	sb.WriteString("// fields.\n")
	sb.WriteString("var climodMapping = sdkgo.Mapping{\n")
	sb.WriteString("Schemas: map[string]*sdkgo.Schema{\n")
	for _, key := range slices.Sorted(maps.Keys(schemas)) {
		fmt.Fprintf(&sb, "%q: {Fields: map[string]*sdkgo.Field{\n", key)
		fields := schemas[key].Fields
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

// serviceJSONViews returns the views that the --json flags of s's modular constructors
// decode with.
func serviceJSONViews(s *ServiceJSON) map[jsonView]*jsonViewFields {
	views := map[jsonView]*jsonViewFields{}
	for _, m := range s.Methods {
		if m.Modular != nil {
			maps.Copy(views, m.Modular.JSONViews)
		}
	}
	return views
}

// jsonKeys returns the key in the group's mapping of each of views. A message that the
// group's commands see in one way keeps its climod key. Otherwise each view takes the
// climod key with its classic schema, or with "whole" when it keeps the whole message,
// since a view's fields follow from that pair.
func jsonKeys(views map[jsonView]*jsonViewFields) map[jsonView]string {
	perMessage := map[string]int{}
	for v := range views {
		perMessage[v.Climod]++
	}
	keys := map[jsonView]string{}
	for v := range views {
		switch {
		case perMessage[v.Climod] == 1:
			keys[v] = v.Climod
		case v.Classic == "":
			keys[v] = v.Climod + " whole"
		default:
			keys[v] = v.Climod + " as " + v.Classic
		}
	}
	return keys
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
