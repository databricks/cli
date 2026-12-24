package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/sdkgo"
)

// This file joins each cli_v1 method to the method of the modular Go SDK
// (github.com/databricks/sdk-go) that climod's cli.json describes, and plans how the
// command calls it: which sdk-go field each flag, argument and --json sets, how a list
// renders and how the name prompt lists names. A command with a plan is modular-capable,
// and its line in .codegen/sdk-go-coverage.txt says so; any other command's line says why
// it isn't.

// climodDoc is climod's cli.json. Only cligen reads its methods block, so the types for
// it are here; their JSON tags follow climod's types in genkit.
type climodDoc struct {
	sdkgo.Mapping

	Methods map[string]*climodMethod `json:"methods"`
}

type climodMethod struct {
	JoinKey     string   `json:"join_key"`
	PathParams  []string `json:"path_params,omitempty"`
	Package     string   `json:"package"`
	Constructor string   `json:"constructor"`
	Method      string   `json:"method"`
	Request     string   `json:"request"`
	Response    string   `json:"response,omitempty"`

	RequestJSON  bool `json:"request_json,omitempty"`
	ResponseJSON bool `json:"response_json,omitempty"`

	Pagination           *climodPagination `json:"pagination,omitempty"`
	LongRunningOperation *climodOperation  `json:"long_running_operation,omitempty"`
	Wait                 *climodWaiter     `json:"wait,omitempty"`
}

type climodPagination struct {
	Iterator string `json:"iterator"`
	Item     string `json:"item"`

	// Offset is the JSON name of the request field that the iterator pages by, set only
	// for a method that pages by offset, which in sdk-go is a SCIM list.
	Offset string `json:"offset,omitempty"`
}

// climodWaiter is the waiter that a method of sdk-go returns, which polls another method
// until its object reaches a state.
type climodWaiter struct {
	// Result is the climod key of the polled object, or "" when the waiter returns none.
	Result string `json:"result,omitempty"`
}

// climodOperation is the long-running operation that a method starts. Result is the climod
// key of what the operation returns when it completes, or "" when it returns nothing.
type climodOperation struct {
	Result string `json:"result,omitempty"`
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

// pathParamRE matches one path parameter of a path template, with its segment pattern
// if it has one, as in "{name}" or "{name=projects/*}".
var pathParamRE = regexp.MustCompile(`\{[^}=]*(=[^}]*)?\}`)

// joinKey is climod's join key of an operation: the verb and the path, with the name of
// each path parameter left out but its segment pattern kept.
func joinKey(verb, path string) string {
	return verb + " " + pathParamRE.ReplaceAllString(path, "{${1}}")
}

// pathParamNameRE matches one path parameter of a path template and captures its name.
var pathParamNameRE = regexp.MustCompile(`\{([^}=]*)(?:=[^}]*)?\}`)

// pathParamFields returns the sdk-go field that each path parameter of m sets, keyed by
// cli_v1's name, or why one has no input. The field is the JSON path, from cm's request
// down, of the path parameter at the same position of cm's path, such as "name_arg" or
// "budget.account_id". The join matched the two paths by verb and position, while cli_v1
// names a path parameter after its OpenAPI parameter, which can differ from sdk-go's
// field or sit outside the message that holds it.
func pathParamFields(m *MethodJSON, cm *climodMethod) (map[string]string, classicOnly) {
	fields := map[string]string{}
	for i, match := range pathParamNameRE.FindAllStringSubmatch(m.Path, -1) {
		name := match[1]
		if i < len(cm.PathParams) {
			fields[name] = cm.PathParams[i]
		}
		hasField := slices.ContainsFunc(m.AllFields, func(f *FieldJSON) bool {
			return f.IsPath && f.Name == name
		})
		// cli_v1 has no field for an account_id, which both SDKs fill from the client's
		// account ID, sdk-go even where it nests it, as in budget.account_id.
		if !hasField && !isAccountID(fields[name]) {
			return nil, classicOnlyf("no input of the command sets path parameter %s", name)
		}
	}
	return fields, ""
}

// isAccountID reports whether the JSON path of an sdk-go field names an account_id.
func isAccountID(path string) bool {
	return path == "account_id" || strings.HasSuffix(path, ".account_id")
}

// planPathParam returns the plan of path parameter f, which sets the field of cm's request
// at the JSON path path. body is the plan of the request body field, or nil.
//
// sdk-go holds a path parameter that it nests, such as policy.policy_id, in the message
// that --json decodes, so the path and the body have one value. The command sets the
// positional argument after --json, so the argument replaces the value that --json gives
// the field, and sdk-go sends the argument in both. The classic command sends the
// argument in the path and the --json value in the body, or no value when the classic
// body lacks the field, which --json then drops on both SDKs.
func (p *modularPlanner) planPathParam(
	cm *climodMethod, body *FieldPlan, f *FieldJSON, path string,
) (FieldPlan, classicOnly) {
	if path == "" {
		return FieldPlan{}, classicOnlyf("path parameter %s isn't in sdk-go's path", f.Name)
	}
	fp := FieldPlan{Field: f}
	names := strings.Split(path, ".")
	schema := cm.Request
	for i, name := range names[:len(names)-1] {
		mf := p.field(schema, name)
		if mf == nil || mf.Type != sdkgo.JSONTypeObject || mf.Ref == "" ||
			mf.OneofVariant != "" {
			return FieldPlan{}, classicOnlyf("path parameter %s is %s in sdk-go, "+
				"and %s isn't a message field of sdk-go's %s", f.Name, path, name, schema)
		}
		// The command allocates the body's message before anything sets its fields.
		if i == 0 && body != nil && mf == body.Climod {
			fp.InBody = true
		} else {
			fp.Parents = append(fp.Parents, mf)
		}
		schema = mf.Ref
	}
	fp.Schema = schema
	fp.Climod = p.field(schema, names[len(names)-1])
	if fp.Climod == nil {
		return FieldPlan{}, classicOnlyf("path parameter %s is %s in sdk-go, "+
			"which isn't in sdk-go's %s", f.Name, path, schema)
	}
	return fp, ""
}

// ModularPlan is how a command calls the modular Go SDK.
type ModularPlan struct {
	// Group is the command's group as sdkgo.NewCommand names it.
	Group string

	// Method is the sdk-go method that the command calls.
	Method *climodMethod

	// Body is the request field that holds the message of cli_v1's request body field,
	// or nil when the request itself is the body.
	Body *FieldPlan

	// JSONRoot is the view of the message that --json decodes into as the legacy
	// command's --json schema, or the zero view for a command without --json, and
	// JSONViews holds it and each view of a message that its fields reach. The group's
	// mapping leaves out the fields that a view omits, such as the account_id of an
	// account request or a field of the path or the query, so --json warns about each one
	// as an unknown field and drops it, as the classic command does.
	JSONRoot  jsonView
	JSONViews map[jsonView]*jsonViewFields

	// Flags and Args are the request fields that the flags and the positional arguments
	// set; an Unscannable argument sets nothing. Required is the required scalar and
	// message fields that the request sends as their zero value or an empty message when
	// nothing sets them, as the classic SDK sends them.
	Flags    []FlagPlan
	Args     []FieldPlan
	Required []FieldPlan

	// RequiredBytes are the required bytes fields of the body, which the classic SDK
	// sends as "" when they are empty. sdk-go leaves out a nil one, such as the one that
	// an empty positional argument decodes to or that --json leaves unset, so the command
	// refuses to send them empty.
	RequiredBytes []FieldPlan

	// List is how a paginated command iterates over its items, and Prompt how its name
	// prompt lists names; each is nil for a command without one.
	List   *ListPlan
	Prompt *PromptPlan

	// Wait is how a command that waits for a state polls its object, or nil.
	Wait *WaitPlan

	// Operation is how a command that starts a long-running operation gets it and waits
	// for it, or nil.
	Operation *OperationPlan
}

// OperationPlan is how a command gets the long-running operation that its sdk-go method
// starts, which it prints with --no-wait, and what it prints once the operation completes.
type OperationPlan struct {
	// Get is the sdk-go method of the classic get-operation method that the legacy command
	// calls with --no-wait, and Name the field of its request that takes the operation's
	// name.
	Get  *climodMethod
	Name *sdkgo.Field

	// Result is the climod key of what the operation returns, or "" when it returns
	// nothing.
	Result string
}

// WaitPlan is how a command polls the object of its wait through sdk-go, as its classic
// waiter does. planWait plans only a command whose start response is empty, since sdk-go's
// waiter doesn't return it, so --no-wait prints nothing.
type WaitPlan struct {
	// Poll is the sdk-go method that gets the object, whose response is Object, the
	// object's climod key. Bindings are the fields of Poll's request that the command's
	// request sets.
	Poll     *climodMethod
	Object   string
	Bindings []WaitBinding

	// Success and Failure are the wire values of the states that end the wait.
	Success []string
	Failure []string

	// Status and Message are the climod fields along the path from the object to its
	// state and to its status message. Message is nil when the classic waiter has no status
	// message.
	Status  []*sdkgo.Field
	Message []*sdkgo.Field
}

// WaitBinding is a field of the poll's request that a field of the command's request, of
// the same Go type, sets.
type WaitBinding struct {
	Poll    *sdkgo.Field
	Request *sdkgo.Field
}

// FieldPlan is a field of an sdk-go request: a scalar that an input sets, a message or a
// list that a positional argument names but can't set, or a required field that the
// request sends when nothing sets it.
type FieldPlan struct {
	// Field is cli_v1's field.
	Field *FieldJSON

	// InBody reports whether the field is a field of the body's message rather than of
	// the request.
	InBody bool

	// Parents are the message fields, from the request or the body down, that lead to
	// the field of a path parameter that sdk-go nests in a message.
	Parents []*sdkgo.Field

	// Schema is the climod key of the message that holds the field, and Climod is the
	// field in its schema.
	Schema string
	Climod *sdkgo.Field

	// GoType is the field's Go type, a scalar type, bytesGoType or the climod key of an
	// enum, or sdkGoTime for a timestamp, or the climod key of the message for a required
	// message field, or "" when Unscannable. Decoder is the libs/flags function that
	// decodes the base64 text of a bytes field.
	GoType  string
	Decoder string

	// Unscannable reports a positional argument of a message or a list, which the classic
	// command reads with fmt.Sscan, which fails on it.
	Unscannable bool
}

// sameField reports whether fp and other set the same field of sdk-go's request.
func (fp FieldPlan) sameField(other FieldPlan) bool {
	return fp.Climod == other.Climod && fp.InBody == other.InBody &&
		slices.Equal(fp.Parents, other.Parents)
}

// sdkGoTime is sdk-go's timestamp type, core/types.Time, as a climod key.
const sdkGoTime = "core/types.Time"

// FlagKind is how a flag sets its field.
type FlagKind int

const (
	// FlagPtr sets a pointer field through flags.PtrVar.
	FlagPtr FlagKind = iota

	// FlagValue sets a value field through the flag of pflag of its type.
	FlagValue

	// FlagEnum sets an enum field through flags.EnumVar.
	FlagEnum

	// FlagIntPtr sets an int64 pointer field that cli_v1 holds in an int through
	// flags.IntPtrVar.
	FlagIntPtr

	// FlagTimestamp is a string flag that the command parses into a timestamp field, as
	// the legacy command parses it.
	FlagTimestamp

	// FlagBase64 sets a bytes field through flags.Base64Var.
	FlagBase64
)

// FlagPlan is a request field that a flag sets.
type FlagPlan struct {
	FieldPlan

	// Name is the flag's name.
	Name string

	Kind FlagKind

	// EnumType and EnumValues are the classic enum's type name and values, in their
	// order, for FlagEnum.
	EnumType   string
	EnumValues []string

	// Hidden reports a flag that the command hides: that of a field the API pages with,
	// such as --page-token, which the command writes after --limit. Usage is the help
	// of a hidden flag, or "" for its field's summary.
	Hidden bool
	Usage  string
}

// ListPlan is how a command iterates over the items of a list method of sdk-go.
type ListPlan struct {
	// Iterator is the method's iterator method, or "" when the method has none and
	// ItemsField names the field of the response that holds all items.
	Iterator   string
	ItemsField string

	// Item is the climod key of an item.
	Item string

	// StartIndex and Count are the Go fields of the offset and the page size of a SCIM
	// list, which sdkgo.SCIMFirstPage sets before the iterator runs, or "" for a list that
	// doesn't page by offset.
	StartIndex string
	Count      string
}

// PromptPlan is how a command's name prompt lists names through sdk-go.
type PromptPlan struct {
	// Method is the list method of the command's service, and List how its items are
	// iterated.
	Method *climodMethod
	List   ListPlan

	// Name is the string field of an item that the prompt shows, and ID the string or
	// int64 field whose text it returns.
	Name FieldPath
	ID   FieldPath
}

// FieldPath is a field of a message and the message fields that lead to it, outermost
// first, such as the settings of a job and then the name of the settings.
type FieldPath []*sdkgo.Field

// GoPath returns the path's Go selector, such as "Settings.Name".
func (path FieldPath) GoPath() string {
	names := make([]string, len(path))
	for i, f := range path {
		names[i] = f.Go
	}
	return strings.Join(names, ".")
}

// classicOnly is the reason that a command can't use the modular Go SDK.
type classicOnly string

func classicOnlyf(format string, args ...any) classicOnly {
	return classicOnly(fmt.Sprintf(format, args...))
}

// classicPagedReads gives, by join key, why a command stays classic-only when the
// classic SDK's method reads every page of the response and merges them, where sdk-go's
// method returns one page, so the modular command would print only part of it.
var classicPagedReads = map[string]classicOnly{
	// The API returns 100 elements of each of a job's arrays a page.
	"GET /api/2.2/jobs/get": "the classic SDK's Jobs.Get merges every page of the job's " +
		"tasks, job_clusters, parameters and environments, and sdk-go's GetJob returns one",
}

// modularPlanner plans the commands of one batch.
type modularPlanner struct {
	climod  *climodDoc
	classic map[string]*clijson.SchemaJSON
	byKey   map[string]*climodMethod

	// hooks gives, for a service, the file that registers each of its methods' override
	// hooks, keyed by the method's camel name.
	hooks map[*ServiceJSON]map[string]string

	// base64Decoders and emptyBytesTaken are the package's, which tests replace.
	base64Decoders  map[string]string
	emptyBytesTaken map[string]bool
}

func newModularPlanner(
	doc *climodDoc,
	classic map[string]*clijson.SchemaJSON,
	hooks map[*ServiceJSON]map[string]string,
) *modularPlanner {
	byKey := make(map[string]*climodMethod, len(doc.Methods))
	for _, m := range doc.Methods {
		byKey[m.JoinKey] = m
	}
	return &modularPlanner{
		climod:          doc,
		classic:         classic,
		byKey:           byKey,
		hooks:           hooks,
		base64Decoders:  base64Decoders,
		emptyBytesTaken: emptyBytesTaken,
	}
}

// findOverrideHooks returns the override hooks that the hand-written files next to each
// service's generated file under targetDir register.
func findOverrideHooks(
	targetDir string, services []*ServiceJSON,
) (map[*ServiceJSON]map[string]string, error) {
	hooks := map[*ServiceJSON]map[string]string{}
	fset := token.NewFileSet()
	for _, s := range services {
		generated := filepath.Join(targetDir, filepath.FromSlash(serviceFilename(s)))
		files, err := filepath.Glob(filepath.Join(filepath.Dir(generated), "*.go"))
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if file == generated || strings.HasSuffix(file, "_test.go") {
				continue
			}
			methods, err := hookedMethods(fset, file)
			if err != nil {
				return nil, err
			}
			for _, name := range methods {
				if hooks[s] == nil {
					hooks[s] = map[string]string{}
				}
				hooks[s][name] = filepath.Base(file)
			}
		}
	}
	return hooks, nil
}

// hookedMethods returns the camel names of the methods whose override hooks file
// registers, with an assignment such as "listOverrides = append(listOverrides,
// listOverride)". A service's own hooks, cmdOverrides, run on the service's command,
// which both SDKs share, so they are left out.
func hookedMethods(fset *token.FileSet, file string) ([]string, error) {
	f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var methods []string
	ast.Inspect(f, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != len(assign.Rhs) {
			return true
		}
		for i, lhs := range assign.Lhs {
			ident, ok := lhs.(*ast.Ident)
			if !ok || !isAppend(assign.Rhs[i]) {
				continue
			}
			name, ok := strings.CutSuffix(ident.Name, "Overrides")
			if ok && name != "" && name != "cmd" {
				methods = append(methods, name)
			}
		}
		return true
	})
	return methods, nil
}

// isAppend reports whether e calls the built-in append.
func isAppend(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	fun, ok := call.Fun.(*ast.Ident)
	return ok && fun.Name == "append"
}

// join returns the sdk-go method of m, or why m has none.
func (p *modularPlanner) join(m *MethodJSON) (*climodMethod, classicOnly) {
	key := joinKey(m.Verb, m.Path)
	cm := p.byKey[key]
	if cm == nil {
		return nil, classicOnlyf("no sdk-go method for %s", key)
	}
	// The modular constructor calls the method from the command's package, outside
	// sdk-go's.
	if !token.IsExported(cm.Method) {
		return nil, classicOnlyf("sdk-go's method %s is unexported", cm.Method)
	}
	return cm, ""
}

// jsonView is how --json sees the sdk-go message Climod: as the classic schema Classic,
// or whole when no classic schema describes it and Classic is "". One message can have
// several views, such as a settings message that a create request holds with fewer
// fields than an update request does.
type jsonView struct {
	Climod  string
	Classic string
}

// jsonViewFields is what a view keeps of its message.
type jsonViewFields struct {
	// Omits are the fields of the message that the legacy --json drops: those that the
	// classic schema lacks, and the request's query fields, which the classic request
	// tags `json:"-"`.
	Omits []string

	// Refs give the view of each kept field that holds a message, or messages.
	Refs map[string]jsonView
}

// plan returns how method m of service s calls the modular Go SDK, or why it can't.
func (p *modularPlanner) plan(s *ServiceJSON, m *MethodJSON) (*ModularPlan, classicOnly) {
	// A hook can change anything about the command, so the modular path needs its own,
	// which registers to <method>ModularOverrides.
	hooks := p.hooks[s]
	if file, ok := hooks[m.CamelName()]; ok && hooks[m.CamelName()+"Modular"] == "" {
		return nil, classicOnlyf(
			"the override hook in %s has no modular counterpart", file)
	}
	if reason, ok := classicPagedReads[joinKey(m.Verb, m.Path)]; ok {
		return nil, reason
	}
	plan, reason := p.planCall(s, m)
	if reason != "" {
		return nil, reason
	}
	if s.HasNamePrompt(m) {
		prompt, reason := p.planPrompt(s)
		if reason != "" {
			return nil, reason
		}
		plan.Prompt = prompt
	}
	return plan, ""
}

// planCall returns how method m of service s calls the modular Go SDK, without its name
// prompt, or why it can't.
func (p *modularPlanner) planCall(
	s *ServiceJSON, m *MethodJSON,
) (*ModularPlan, classicOnly) {
	cm, reason := p.join(m)
	if reason != "" {
		return nil, reason
	}
	pathFields, reason := pathParamFields(m, cm)
	if reason != "" {
		return nil, reason
	}
	switch {
	case m.IsResponseByteStream:
		return nil, "the response is a byte stream"
	case !cm.RequestJSON:
		return nil, classicOnlyf("sdk-go's %s has no JSON methods", cm.Request)
	}

	plan := &ModularPlan{Group: s.commandGroup(), Method: cm}
	pkg := s.Package.Name

	// The message that --json and cli_v1's request body fields write.
	bodySchema := cm.Request
	if f := m.RequestBodyField; f != nil {
		mf := p.field(cm.Request, f.Name)
		if mf == nil || mf.Ref == "" || mf.OneofVariant != "" {
			return nil, classicOnlyf(
				"request body field %s isn't a message field of sdk-go's %s",
				f.Name, cm.Request)
		}
		plan.Body = &FieldPlan{Field: f, Climod: mf}
		bodySchema = mf.Ref
	}

	if m.HasJSONFlag() {
		// classicJSON is the classic schema that the legacy command's --json decodes into.
		classicJSON := pkg + "." + m.Request.PascalName
		if m.RequestBodyField != nil {
			classicJSON = pkg + "." + m.RequestBodyField.Entity.PascalName
		}
		// The classic schema names the request's query fields, but the classic request
		// tags them `json:"-"`, so the legacy --json drops each one.
		var queryFields []string
		if m.RequestBodyField == nil {
			for _, f := range m.AllFields {
				if f.IsQuery {
					queryFields = append(queryFields, f.Name)
				}
			}
		}
		plan.JSONViews = map[jsonView]*jsonViewFields{}
		reason := p.missing("request", classicJSON, bodySchema, queryFields, plan.JSONViews)
		if reason != "" {
			return nil, reason
		}
		if reason := p.undecodedJSONBytes(bodySchema, "", map[string]bool{}); reason != "" {
			return nil, reason
		}
		plan.JSONRoot = jsonView{Climod: bodySchema, Classic: classicJSON}
	}

	// target returns the plan of request field f, which the body's message holds when
	// cli_v1 sends it in the body, and sdk-go's path names when it is a path parameter.
	target := func(f *FieldJSON) (FieldPlan, classicOnly) {
		if f.IsPath {
			return p.planPathParam(cm, plan.Body, f, pathFields[f.Name])
		}
		inBody := m.RequestBodyField != nil && !f.IsQuery
		schema := cm.Request
		if inBody {
			schema = bodySchema
		}
		mf := p.field(schema, f.Name)
		if mf == nil {
			return FieldPlan{}, classicOnlyf("request field %s isn't in sdk-go's %s",
				f.Name, schema)
		}
		return FieldPlan{Field: f, InBody: inBody, Schema: schema, Climod: mf}, ""
	}

	for _, f := range slices.Concat(m.FieldFlags(), m.PaginationFlags()) {
		if f.Todo != "" {
			continue
		}
		fp, reason := target(f.Field)
		if reason != "" {
			return nil, reason
		}
		flag, reason := p.planFlag(fp, f, m.HasRequiredPositionalArguments)
		if reason != "" {
			return nil, reason
		}
		plan.Flags = append(plan.Flags, flag)
	}

	// The classic command skips an argument of the request body with --json, also behind
	// a name prompt, but the modular path plans the skip only on a command without one.
	skippedWithJSON := m.HasJSONFlag() && !s.HasNamePrompt(m)
	for _, f := range m.RequiredPositionalArguments {
		fp, reason := target(f)
		if reason != "" {
			return nil, reason
		}
		// A flag can set the body's field that sdk-go nests a path parameter in, such as
		// --clean-room-name for asset.clean_room_name, and the argument would replace the
		// flag's value, which the classic command sends in the body.
		for _, flag := range plan.Flags {
			if f.IsPath && flag.sameField(fp) {
				return nil, classicOnlyf("path parameter %s is %s in sdk-go, "+
					"which flag --%s also sets", f.Name, pathFields[f.Name], flag.Name)
			}
		}
		if f.Entity.IsObject || f.Entity.ArrayValue != nil {
			reason = planUnscannable(&fp, skippedWithJSON && f.IsRequestBodyField)
		} else {
			reason = p.planScalar(&fp)
		}
		if reason != "" {
			return nil, classicOnlyf("positional argument %s: %s", f.Name, reason)
		}
		plan.Args = append(plan.Args, fp)
	}

	for _, f := range m.AllFields {
		if !f.Required || f.IsPath || f.IsQuery {
			continue
		}
		// AllFields lists the request body field itself, which Body holds.
		if m.RequestBodyField != nil && f.Name == m.RequestBodyField.Name {
			continue
		}
		fp, reason := target(f)
		if reason != "" {
			return nil, reason
		}
		if fp.Climod.OneofVariant != "" {
			continue
		}
		switch {
		case fp.Climod.Pointer && isScalar(fp.Climod):
			fp.GoType = goType(fp.Climod)
			plan.Required = append(plan.Required, fp)
		case fp.Climod.Pointer && isMessage(fp.Climod):
			fp.GoType = fp.Climod.Ref
			plan.Required = append(plan.Required, fp)
		case fp.Climod.Type == sdkgo.JSONTypeBytes:
			fp.GoType = bytesGoType
			plan.RequiredBytes = append(plan.RequiredBytes, fp)
		}
	}

	// The response of a method that starts an operation is the operation, which the
	// command prints with --no-wait and otherwise waits for.
	if m.LongRunningOperation != nil || cm.LongRunningOperation != nil {
		if reason := p.operationMismatch(pkg, m, cm); reason != "" {
			return nil, reason
		}
		op, reason := p.planOperation(s, m, cm)
		if reason != "" {
			return nil, reason
		}
		plan.Operation = op
		return plan, ""
	}

	if m.Response != nil && !m.Response.IsEmptyResponse {
		switch {
		case cm.Response == "":
			return nil, "sdk-go's method returns no response"
		case !cm.ResponseJSON:
			return nil, classicOnlyf("sdk-go's %s has no JSON methods", cm.Response)
		}
		classicKey := pkg + "." + m.Response.PascalName
		if reason := p.missing("response", classicKey, cm.Response, nil, nil); reason != "" {
			return nil, reason
		}
		if m.Pagination != nil {
			list, reason := p.planList(cm, m.Pagination)
			if reason != "" {
				return nil, reason
			}
			plan.List = list
		}
	}

	wait, reason := p.planWait(pkg, m, cm)
	if reason != "" {
		return nil, reason
	}
	plan.Wait = wait
	return plan, ""
}

// planWait returns how command m of the classic package pkg polls the object of its wait
// through sdk-go's method cm, nil for a command that doesn't wait, or why it can't.
//
// cli.json doesn't give the states that fail a wait or the fields of its poll's request
// yet, so a wait that passes every other check stops at the last one.
func (p *modularPlanner) planWait(
	pkg string, m *MethodJSON, cm *climodMethod,
) (*WaitPlan, classicOnly) {
	w := m.Wait
	switch {
	case w == nil && cm.Wait == nil:
		return nil, ""
	case w == nil:
		return nil, "sdk-go's method waits for a state, which the command doesn't"
	case cm.Wait == nil:
		return nil, "the command waits for a state, which sdk-go's method doesn't"
	case cm.Wait.Result == "":
		return nil, "sdk-go's waiter returns no object"
	}
	object := cm.Wait.Result
	classicKey := pkg + "." + w.Poll.Response.PascalName
	if reason := p.missing("polled object", classicKey, object, nil, nil); reason != "" {
		return nil, reason
	}
	status, reason := p.waitPath("status", object, w.StatusPath)
	if reason != "" {
		return nil, reason
	}
	if reason := p.waitStates(status[len(status)-1], w.Success); reason != "" {
		return nil, reason
	}
	if len(w.MessagePath) > 0 {
		message, reason := p.waitPath("status message", object, w.MessagePath)
		if reason != "" {
			return nil, reason
		}
		// A classic waiter shows no status message while the message at the head of a
		// longer path is unset, which sdk-go tells apart from an empty one only for a
		// message it holds by pointer.
		if head := message[0]; len(message) > 1 && !head.Pointer {
			return nil, classicOnlyf(
				"the wait's status message reads through %s, which sdk-go holds by value",
				head.Go)
		}
	}
	if m.Response != nil && !m.Response.IsEmptyResponse {
		return nil, "sdk-go's waiter doesn't return the start response, which --no-wait prints"
	}
	return nil, "cli.json gives no failure states or poll binding for the wait"
}

// waitPath returns the climod fields along path, cli_v1's Go names of the fields from the
// polled object schema to the string that holds the wait's kind of value, or why sdk-go's
// schemas don't hold them.
func (p *modularPlanner) waitPath(
	kind, schema string, path []*FieldRef,
) ([]*sdkgo.Field, classicOnly) {
	var fields []*sdkgo.Field
	for i, ref := range path {
		f := p.fieldByGo(schema, ref.PascalName)
		if f == nil || f.OneofVariant != "" {
			return nil, classicOnlyf("the wait's %s field %s isn't a field of sdk-go's %s",
				kind, ref.PascalName, schema)
		}
		fields = append(fields, f)
		if i == len(path)-1 {
			break
		}
		if f.Type != sdkgo.JSONTypeObject || f.Ref == "" {
			return nil, classicOnlyf(
				"the wait reads its %s through %s, which is %s in sdk-go",
				kind, ref.PascalName, describe(f))
		}
		schema = f.Ref
	}
	if last := fields[len(fields)-1]; last.Type != sdkgo.JSONTypeString {
		return nil, classicOnlyf("the wait's %s field %s is %s in sdk-go",
			kind, last.Go, describe(last))
	}
	return fields, ""
}

// waitStates returns why sdk-go's status field f can't hold each of states, or "".
func (p *modularPlanner) waitStates(f *sdkgo.Field, states []*EnumEntryJSON) classicOnly {
	if f.Enum == "" {
		return ""
	}
	e := p.climod.Enums[f.Enum]
	if e == nil {
		return classicOnlyf("climod has no enum %s for the wait's status", f.Enum)
	}
	for _, s := range states {
		if !slices.ContainsFunc(e.Values, func(v sdkgo.EnumValue) bool {
			return v.Wire == s.Content
		}) {
			return classicOnlyf("the wait's state %s isn't a value of sdk-go's %s",
				s.Content, f.Enum)
		}
	}
	return ""
}

// planFlag returns how flag f sets its field fp. hasPosArgs reports whether the command
// has required positional arguments.
func (p *modularPlanner) planFlag(
	fp FieldPlan, f FieldFlag, hasPosArgs bool,
) (FlagPlan, classicOnly) {
	flag := FlagPlan{FieldPlan: fp, Name: f.Name, Hidden: f.Hidden, Usage: f.Usage}
	e := fp.Field.Entity
	mf := fp.Climod
	if mf.OneofVariant != "" {
		return flag, classicOnlyf("flag --%s sets a member of a oneof", f.Name)
	}
	switch {
	case f.Param:
		if reason := wellKnownMismatch(fp); reason != "" {
			return flag, reason
		}
		if !e.IsTimestamp {
			return flag, classicOnlyf(
				"flag --%s is a %s, %s", f.Name, mf.Type, wellKnownUnparsed)
		}
		// The legacy constructor parses such a flag only after the positional
		// arguments, so a command without them drops it. Such a command stays
		// classic-only rather than having the modular constructor drop it too.
		if !hasPosArgs {
			return flag, classicOnlyf("flag --%s is a timestamp, which a command "+
				"without positional arguments drops", f.Name)
		}
		// The classic SDK's protojson and sdk-go's types.Time send a timestamp in the
		// same text: UTC, with 0, 3, 6 or 9 fractional digits. sdk-go refuses a few
		// texts that protojson takes, which libs/sdkgo/KNOWN_DIFFERENCES.md lists.
		flag.Kind = FlagTimestamp
		flag.GoType = sdkGoTime
	case len(e.Enum) > 0:
		if reason := p.planEnum(&flag.FieldPlan); reason != "" {
			return flag, reason
		}
		flag.Kind = FlagEnum
		flag.EnumType = e.PascalName
		for _, v := range e.Enum {
			flag.EnumValues = append(flag.EnumValues, v.Content)
		}
	default:
		if reason := p.planScalar(&flag.FieldPlan); reason != "" {
			return flag, reason
		}
		switch {
		case flag.GoType == bytesGoType:
			flag.Kind = FlagBase64
		case flag.GoType != classicGoType(e):
			// pflag's Int64Var would name the flag's type int64, unlike the classic flag.
			if !mf.Pointer {
				return flag, classicOnlyf("flag --%s is an int that sets an int64 value "+
					"field, which the modular path doesn't do yet", f.Name)
			}
			flag.Kind = FlagIntPtr
		case mf.Pointer:
			flag.Kind = FlagPtr
		default:
			flag.Kind = FlagValue
		}
	}
	return flag, ""
}

// planScalar sets fp's Go type, when its sdk-go field has the Go type of cli_v1's field,
// or is the int64 of an int: a flag of pflag, flags.PtrVar, flags.IntPtrVar and fmt.Sscan
// then parse it as the classic command does. A bytes field of cli_v1's string field gets
// bytesGoType and its decoder from base64Decoders.
func (p *modularPlanner) planScalar(fp *FieldPlan) classicOnly {
	e := fp.Field.Entity
	if e.IsTimestamp || e.IsDuration || e.IsFieldMask {
		if reason := wellKnownMismatch(*fp); reason != "" {
			return reason
		}
		return classicOnlyf(
			"request field %s is a %s, %s", fp.Field.Name, fp.Climod.Type, wellKnownUnparsed)
	}
	if fp.Climod.OneofVariant != "" {
		return classicOnlyf("request field %s is a member of a oneof", fp.Field.Name)
	}
	if len(e.Enum) > 0 {
		return p.planEnum(fp)
	}
	classic := classicGoType(e)
	if classic == "string" && fp.Climod.Type == sdkgo.JSONTypeBytes {
		fp.Decoder = p.base64Decoders[fp.Schema+"."+fp.Field.Name]
		if fp.Decoder == "" {
			return classicOnlyf("request field %s is a string in the classic SDK, "+
				"which sends the text as given, and bytes in sdk-go, "+
				"which sends them as canonical base64, %s",
				fp.Field.Name, base64Unknown)
		}
		fp.GoType = bytesGoType
		return ""
	}
	sdkGo := goType(fp.Climod)
	if classic == "string" && fp.Climod.Type == sdkgo.JSONTypeTimestamp {
		return classicOnlyf("request field %s is a string in the classic SDK, "+
			"which sends the text as given, and a timestamp in sdk-go, "+
			"which sends it in UTC with 0, 3, 6 or 9 fractional digits", fp.Field.Name)
	}
	if classic == "float64" && sdkGo == "float32" {
		// sdk-go's float32 rounds some values that the classic float64 keeps, such as
		// 0.30000001 to 0.3, and refuses others, such as 1e39.
		// libs/sdkgo/KNOWN_DIFFERENCES.md records that only with an acceptance case,
		// which needs a group that runs on sdk-go, so a flag or positional argument that
		// sets the field stays classic-only until then, as walk keeps one that --json
		// sets. To plan the field, parse the text with strconv.ParseFloat(s, 32), not
		// float32(strconv.ParseFloat(s, 64)): for 7.038531e-26, that double rounding
		// gives another float32 than parsing at 32 bits does.
		return float32Reason(fp.Field.Name, fp.Climod)
	}
	// The CLI is built only for 64-bit platforms, where an int holds each int64.
	intToInt64 := classic == "int" && sdkGo == "int64"
	if classic == "" || (classic != sdkGo && !intToInt64) {
		if classic == "" {
			classic = "non-scalar"
		}
		return typeMismatch(fp.Field.Name, classic, describe(fp.Climod))
	}
	fp.GoType = sdkGo
	return ""
}

// planUnscannable marks fp, a positional argument of a message or a list, Unscannable,
// when its sdk-go field holds one too: the classic command fails on it without --json,
// and the modular one fails the same way. skippedWithJSON reports that --json skips the
// argument on a command without a name prompt. Otherwise the command stays classic-only,
// also where the classic one skips the argument behind its name prompt.
func planUnscannable(fp *FieldPlan, skippedWithJSON bool) classicOnly {
	kind, want := "message", sdkgo.JSONTypeObject
	if fp.Field.Entity.ArrayValue != nil {
		kind, want = "list", sdkgo.JSONTypeArray
	}
	if fp.Climod.Type != want {
		return typeMismatch(fp.Field.Name, kind, describe(fp.Climod))
	}
	if !skippedWithJSON {
		return classicOnlyf("request field %s is a %s, which the modular path plans only "+
			"as a request body field of a command with --json and no name prompt",
			fp.Field.Name, kind)
	}
	fp.Unscannable = true
	return ""
}

// float32Reason is the reason of a command whose input sets request field name, which
// sdk-go holds in float32 f or in the float32 items of f. It names only what the float32
// does, since walk can't see the classic field's type.
func float32Reason(name string, f *sdkgo.Field) classicOnly {
	if f.Type == sdkgo.JSONTypeNumber {
		return classicOnlyf("request field %s is a float32 in sdk-go, which rounds some "+
			"values, such as 0.30000001 to 0.3, and refuses others, such as 1e39", name)
	}
	return classicOnlyf("the items of request field %s are float32s in sdk-go, which "+
		"round some values, such as 0.30000001 to 0.3, and refuse others, such as 1e39",
		name)
}

// bytesGoType is the Go type of an sdk-go bytes field.
const bytesGoType = "[]byte"

// base64Unknown ends the reason of a command whose input sets an sdk-go bytes field that
// base64Decoders has no decoder for.
const base64Unknown = "and cligen doesn't know which base64 text its server takes"

// base64EmptyTaken ends the reason of a command whose --json sets an sdk-go bytes field
// of emptyBytesTaken.
const base64EmptyTaken = "which doesn't send an empty one that its server takes"

// undecodedJSONBytes returns why --json can't set a bytes field of climod's schema key,
// or of the messages that it holds, as the field's server takes it, or "". The mapping
// that renderMapping writes gives each field of base64Decoders its decoder,
// normalizeMessage of libs/sdkgo decodes no list or map of bytes, and sdk-go doesn't send
// the empty value that the servers of emptyBytesTaken take.
func (p *modularPlanner) undecodedJSONBytes(
	key, prefix string, seen map[string]bool,
) classicOnly {
	if seen[key] {
		return ""
	}
	seen[key] = true
	s := p.climod.Schemas[key]
	if s == nil {
		return ""
	}
	for _, name := range slices.Sorted(maps.Keys(s.Fields)) {
		f := s.Fields[name]
		if f.Items == sdkgo.JSONTypeBytes ||
			f.Type == sdkgo.JSONTypeBytes && p.base64Decoders[key+"."+name] == "" {
			return classicOnlyf("--json field %s%s is bytes in sdk-go, %s",
				prefix, name, base64Unknown)
		}
		if f.Type == sdkgo.JSONTypeBytes && p.emptyBytesTaken[key+"."+name] {
			return classicOnlyf("--json field %s%s is bytes in sdk-go, %s",
				prefix, name, base64EmptyTaken)
		}
		if f.Ref == "" {
			continue
		}
		path := prefix + name + "."
		if f.Type != sdkgo.JSONTypeObject {
			path = prefix + name + "[*]."
		}
		if reason := p.undecodedJSONBytes(f.Ref, path, seen); reason != "" {
			return reason
		}
	}
	return ""
}

// base64Decoders gives the libs/flags function that decodes the base64 text of each
// sdk-go bytes field that a flag, a positional argument or --json sets, keyed by the
// climod key of the field's message and the field's JSON name. The OpenAPI spec writes
// a proto bytes field as a base64 string, which the classic command sends as the user
// gives it, and sdk-go writes the bytes as canonical standard base64. The function takes
// the text that the field's server takes, so that the server decodes the same bytes from
// either command's request; the probes in databricks/cli#8853 show what each server
// takes, and the tests of each decoder replay them. sdk-go leaves out only a nil value,
// so the function also decides whether an empty value goes out: the classic command
// sends "script": "" and leaves out an empty etag.
var base64Decoders = map[string]string{
	// The AI Gateway server refuses an etag query parameter that java.util.Base64's basic
	// and URL decoders both refuse with 400 Malformed etag.
	"aigateway/v1.DeleteMcpServiceRequest.etag":           "DecodeBase64OrBase64URL",
	"aigateway/v1.DeleteModelProviderServiceRequest.etag": "DecodeBase64OrBase64URL",
	"aigateway/v1.DeleteModelServiceRequest.etag":         "DecodeBase64OrBase64URL",
	"aigateway/v1.DeleteSkillRequest.etag":                "DecodeBase64OrBase64URL",

	// The AI Gateway server parses a JSON body with protobuf-java's JsonFormat, whose
	// errors name the Guava BaseEncoding that it decodes a bytes field with.
	"aigateway/v1.McpService.etag":           "DecodeProtoJSONBase64",
	"aigateway/v1.ModelProviderService.etag": "DecodeProtoJSONBase64",
	"aigateway/v1.ModelService.etag":         "DecodeProtoJSONBase64",
	"aigateway/v1.Skill.etag":                "DecodeProtoJSONBase64",

	// The apps and global init scripts servers parse their JSON bodies with Jackson.
	"apps/v1.AppThumbnail.thumbnail":                            "DecodeJacksonBase64",
	"globalinitscripts/v2.CreateGlobalInitScriptRequest.script": "DecodeJacksonBase64",
	"globalinitscripts/v2.UpdateGlobalInitScriptRequest.script": "DecodeJacksonBase64",
}

// emptyBytesTaken holds the fields of base64Decoders whose server takes an empty value in
// a JSON body, keyed alike. sdk-go leaves an empty bytes field out of the request, where
// the classic command sends "", so a command whose --json sets such a field stays
// classic-only until sdk-go sends "".
var emptyBytesTaken = map[string]bool{
	// The AI Gateway server takes an empty etag in the body of a create or an update.
	"aigateway/v1.McpService.etag":           true,
	"aigateway/v1.ModelProviderService.etag": true,
	"aigateway/v1.ModelService.etag":         true,
	"aigateway/v1.Skill.etag":                true,
}

// wellKnownUnparsed ends the reason of a command whose input is a duration, a field mask,
// or a timestamp in a positional argument. sdk-go's types for them are core/types.Time,
// Duration and FieldMask[T], which the modular commands parse from a string only for a
// timestamp flag.
const wellKnownUnparsed = "which the modular path doesn't parse yet"

// planEnum sets fp's Go type to its sdk-go enum, when the sdk-go field holds an enum
// that climod describes as a value, as cli_v1's field does.
func (p *modularPlanner) planEnum(fp *FieldPlan) classicOnly {
	mf := fp.Climod
	if mf.Enum == "" || mf.Pointer {
		return typeMismatch(fp.Field.Name, "enum", describe(mf))
	}
	if p.climod.Enums[mf.Enum] == nil {
		return classicOnlyf("climod has no enum %s for request field %s",
			mf.Enum, fp.Field.Name)
	}
	fp.GoType = mf.Enum
	return ""
}

// wellKnownMismatch returns why fp's sdk-go field doesn't hold the timestamp, duration or
// field mask of cli_v1's field, or "".
func wellKnownMismatch(fp FieldPlan) classicOnly {
	e := fp.Field.Entity
	want := sdkgo.JSONTypeTimestamp
	switch {
	case e.IsDuration:
		want = sdkgo.JSONTypeDuration
	case e.IsFieldMask:
		want = sdkgo.JSONTypeFieldMask
	}
	if fp.Climod.Type != want || fp.Climod.OneofVariant != "" {
		return typeMismatch(fp.Field.Name, string(want), describe(fp.Climod))
	}
	return ""
}

// operationMismatch returns why the legacy command of m doesn't wait for the long-running
// operation that cm, the sdk-go method of m, starts, or for what it returns, or "". pkg is
// the classic package of m.
func (p *modularPlanner) operationMismatch(
	pkg string, m *MethodJSON, cm *climodMethod,
) classicOnly {
	op := cm.LongRunningOperation
	switch {
	case m.LongRunningOperation == nil:
		return "sdk-go's method starts a long-running operation, " +
			"which the classic SDK doesn't wait for"
	case op == nil:
		return "the classic SDK waits for a long-running operation, " +
			"which sdk-go's method doesn't start"
	}
	// cli.json says of the classic result only whether it is empty.
	empty := m.LongRunningOperation.ResponseType != nil &&
		m.LongRunningOperation.ResponseType.IsEmptyResponse
	switch {
	case empty && op.Result != "":
		return classicOnlyf(
			"the operation returns nothing in the classic SDK and %s in sdk-go", op.Result)
	case !empty && op.Result == "":
		return "the operation returns a message in the classic SDK and nothing in sdk-go"
	case op.Result != "":
		// Both SDKs name the result after its proto message, and cli.json doesn't name
		// the classic one.
		classicKey := pkg + op.Result[strings.LastIndex(op.Result, "."):]
		return p.missing("result", classicKey, op.Result, nil, nil)
	}
	return ""
}

// planOperation returns how the command of method m of service s gets the operation that
// start, the sdk-go method of m, starts: through the sdk-go method of the get-operation
// method of s that the legacy command calls with --no-wait, with the same request, or why
// it can't.
func (p *modularPlanner) planOperation(
	s *ServiceJSON, m *MethodJSON, start *climodMethod,
) (*OperationPlan, classicOnly) {
	ref := m.LongRunningOperation.GetOperation
	i := slices.IndexFunc(s.Methods, func(g *MethodJSON) bool {
		return g.PascalName() == ref.PascalName
	})
	if i < 0 {
		return nil, classicOnlyf("the operation's get method %s isn't in cli.json", ref.PascalName)
	}
	get := s.Methods[i]
	cm, reason := p.join(get)
	if reason != "" {
		return nil, classicOnlyf("the operation's get method: %s", reason)
	}
	// The command sets the request field of path parameter name to the operation's name,
	// which the operation types of sdk-go give as a *string, and sets nothing else, as the
	// legacy command does.
	pathFields, reason := pathParamFields(get, cm)
	if reason != "" {
		return nil, classicOnlyf("the operation's get method: %s", reason)
	}
	name := p.field(cm.Request, pathFields["name"])
	if name == nil || !name.Pointer || goType(name) != "string" || name.OneofVariant != "" {
		return nil, classicOnlyf("sdk-go's %s has no optional string field "+
			"for the operation's name", cm.Request)
	}
	if !cm.ResponseJSON {
		return nil, classicOnlyf("sdk-go's %s has no JSON methods", cm.Response)
	}
	classicKey := s.Package.Name + "." + get.Response.PascalName
	if reason := p.missing("operation", classicKey, cm.Response, nil, nil); reason != "" {
		return nil, reason
	}
	return &OperationPlan{Get: cm, Name: name, Result: start.LongRunningOperation.Result}, ""
}

// planList returns how the items of list method cm are iterated: by its iterator, or,
// when the classic SDK makes one request, by the only field of its response when it is a
// list of messages. pg is cli_v1's pagination of the method.
func (p *modularPlanner) planList(
	cm *climodMethod, pg *PaginationJSON,
) (*ListPlan, classicOnly) {
	if cm.Pagination != nil {
		list := &ListPlan{Iterator: cm.Pagination.Iterator, Item: cm.Pagination.Item}
		if offset := cm.Pagination.Offset; offset != "" {
			// sdkgo.SCIMFirstPage gives the first page of the classic SDK's SCIM List,
			// which pages by a 1-based startIndex and a count, so another offset list
			// stays on the classic SDK.
			if offset != scimOffset || pg.Limit == nil || pg.Limit.Name != scimPageSize {
				return nil, classicOnlyf("sdk-go pages by %s, "+
					"which the modular path pages like the classic SDK only for SCIM's "+
					"%s and %s", offset, scimOffset, scimPageSize)
			}
			var reason classicOnly
			if list.StartIndex, reason = p.pageField(cm.Request, offset); reason != "" {
				return nil, reason
			}
			if list.Count, reason = p.pageField(cm.Request, pg.Limit.Name); reason != "" {
				return nil, reason
			}
		}
		return list, ""
	}
	// The classic SDK fetches every page of a method that pages by token, offset or
	// limit.
	if pg.Token != nil || pg.Offset != nil || pg.Limit != nil || pg.MaxResults != nil {
		return nil, "the classic SDK lists every page, " +
			"and sdk-go's method has no iterator"
	}
	s := p.climod.Schemas[cm.Response]
	if s != nil && len(s.Fields) == 1 {
		for _, f := range s.Fields {
			if f.Type == sdkgo.JSONTypeArray && f.Items == sdkgo.JSONTypeObject &&
				f.Ref != "" {
				return &ListPlan{ItemsField: f.Go, Item: f.Ref}, ""
			}
		}
	}
	return nil, "sdk-go's method has no iterator, " +
		"and its response isn't one list of items"
}

// scimOffset and scimPageSize are the JSON names of the request fields that a SCIM list
// pages by.
const (
	scimOffset   = "startIndex"
	scimPageSize = "count"
)

// pageField returns the Go field of request field name of the request schema, which
// sdkgo.SCIMFirstPage sets, or why it can't set it.
func (p *modularPlanner) pageField(schema, name string) (string, classicOnly) {
	f := p.field(schema, name)
	if f == nil || !f.Pointer || goType(f) != "int64" {
		return "", classicOnlyf(
			"page field %s isn't an optional int64 in sdk-go's %s", name, schema)
	}
	return f.Go, ""
}

// planPrompt returns how the name prompt of a command of s lists names through sdk-go.
func (p *modularPlanner) planPrompt(s *ServiceJSON) (*PromptPlan, classicOnly) {
	mapName := s.List.NamedIdMap.PascalName
	i := slices.IndexFunc(s.Methods, func(m *MethodJSON) bool {
		return m.Request != nil && s.List.Request != nil &&
			m.Request.PascalName == s.List.Request.PascalName
	})
	if i < 0 {
		return nil, classicOnlyf("the %s prompt's list method isn't in cli.json", mapName)
	}
	// The prompt calls the list method as its command would, with an empty request.
	call, reason := p.planCall(s, s.Methods[i])
	if reason != "" {
		return nil, classicOnlyf("the %s prompt's list method: %s", mapName, reason)
	}
	list := call.List
	if list == nil {
		return nil, classicOnlyf("the %s prompt's list method isn't paginated", mapName)
	}
	if list.StartIndex != "" {
		return nil, classicOnlyf("the %s prompt's list pages by offset, "+
			"which the modular prompt doesn't start at the first page yet", mapName)
	}
	fields := s.List.NamedIDFields
	name, stop := p.promptPath(list.Item, fields.NamePath, "string")
	if stop != "" {
		return nil, classicOnlyf("the %s prompt's name %s", mapName, stop)
	}
	// sdkgo.NameToIDMap writes an int64 id as cmdio.Select writes the int64 of a classic
	// map.
	id, stop := p.promptPath(list.Item, fields.IDPath, "string", "int64")
	if stop != "" {
		return nil, classicOnlyf("the %s prompt's id %s", mapName, stop)
	}
	return &PromptPlan{Method: call.Method, List: *list, Name: name, ID: id}, ""
}

// promptPath returns the fields that the JSON names of path name from a message of
// schema down. Unless each but the last is a message field and the last has one of the
// Go types leafTypes, it returns nil and a reason that names the step it stops at and
// why, and the path when it has more than one step. The path isn't empty, since
// CommandsBlock.Resolve refuses a named_id_map with an empty name or id path.
func (p *modularPlanner) promptPath(
	schema string, path []string, leafTypes ...string,
) (FieldPath, string) {
	var fields FieldPath
	for i, name := range path {
		f := p.field(schema, name)
		if why := promptStepProblem(f, i == len(path)-1, leafTypes); why != "" {
			step := fmt.Sprintf("%s in sdk-go's %s", name, schema)
			if len(path) == 1 {
				return nil, "field " + step + " " + why
			}
			return nil, fmt.Sprintf("path %s stops at %s, which %s",
				strings.Join(path, "."), step, why)
		}
		fields = append(fields, f)
		schema = f.Ref
	}
	return fields, ""
}

// promptStepProblem returns why field f can't be a step of a prompt's path, such as
// "is a list", or "". The last step has to have one of the Go types leafTypes.
func promptStepProblem(f *sdkgo.Field, last bool, leafTypes []string) string {
	want := "a message"
	if last {
		want = "a " + strings.Join(leafTypes, " or ")
	}
	switch {
	case f == nil:
		return "doesn't exist"
	// A oneof member's Go path goes through its oneof field, so no Go selector reaches
	// it.
	case f.OneofVariant != "" || strings.Contains(f.Go, "."):
		return "is a member of a oneof"
	case f.Type == sdkgo.JSONTypeArray:
		return "is a list"
	case f.Type == sdkgo.JSONTypeMap:
		return "is a map"
	case f.Enum != "":
		return "is an enum"
	case f.Type == sdkgo.JSONTypeObject && f.Ref == "":
		return "is a Struct"
	case last && slices.Contains(leafTypes, goType(f)):
		return ""
	case !last && f.Type == sdkgo.JSONTypeObject:
		return ""
	case f.Type == sdkgo.JSONTypeObject:
		return "is a message, not " + want
	}
	return "is " + describe(f) + ", not " + want
}

// commandGroup returns the command of service s as typed after "databricks", such as
// "account settings csp-enablement-account". It also names the group for
// sdkgo.NewCommand. A subservice nests under its parent, which says whether it is an
// account service.
func (s *ServiceJSON) commandGroup() string {
	name := s.TrimPrefix("account").KebabName
	root := s
	if parent := s.ParentService; parent != nil {
		name = parent.TrimPrefix("account").KebabName + " " + name
		root = parent
	}
	if root.IsAccounts {
		return "account " + name
	}
	return name
}

func (p *modularPlanner) field(schema, name string) *sdkgo.Field {
	s := p.climod.Schemas[schema]
	if s == nil {
		return nil
	}
	return s.Fields[name]
}

// fieldByGo returns the field of climod's schema whose Go name is goName, or nil.
func (p *modularPlanner) fieldByGo(schema, goName string) *sdkgo.Field {
	s := p.climod.Schemas[schema]
	if s == nil {
		return nil
	}
	for _, f := range s.Fields {
		if f.Go == goName {
			return f
		}
	}
	return nil
}

// missing returns why the fields of the classic schema classicKey, and of the messages
// they hold, aren't all in climod's schema climodKey under the same JSON names, or why
// sdk-go holds a request field they reach, or its items, in a float32, or "". It skips
// the fields of classicKey named in omit, which --json drops.
// Unless views is nil, it records in it each view of a climod schema that it compares,
// starting with climodKey as classicKey, whose view omits them.
func (p *modularPlanner) missing(
	kind, classicKey, climodKey string, omit []string, views map[jsonView]*jsonViewFields,
) classicOnly {
	return p.walk(kind, classicKey, climodKey, "", omit, map[[2]string]bool{}, views)
}

func (p *modularPlanner) walk(
	kind, classicKey, climodKey, prefix string, omit []string,
	seen map[[2]string]bool, views map[jsonView]*jsonViewFields,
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
	var view *jsonViewFields
	if views != nil {
		view = &jsonViewFields{Refs: map[string]jsonView{}}
		for _, name := range slices.Sorted(maps.Keys(ms.Fields)) {
			if cs.Fields[name] == nil || slices.Contains(omit, name) {
				view.Omits = append(view.Omits, name)
			}
		}
		views[jsonView{Climod: climodKey, Classic: classicKey}] = view
	}
	for _, name := range slices.Sorted(maps.Keys(cs.Fields)) {
		if slices.Contains(omit, name) {
			continue
		}
		cf := cs.Fields[name]
		mf := ms.Fields[name]
		if mf == nil {
			return classicOnlyf("%s field %s%s isn't in sdk-go's %s",
				kind, prefix, name, climodKey)
		}
		// --json decodes a float32 at 32 bits, as planScalar says of a flag. A response's
		// float32 keeps its plan: the server writes a proto float as the shortest text of
		// its float32 value, as protojson does, and both SDKs print that text the same.
		// Longer text of the same value, such as 0.30000001192092896 for float32(0.3),
		// would differ.
		if kind == "request" && mf.Float32 {
			return float32Reason(prefix+name, mf)
		}
		// cli.json gives a field's type only as the schema of a message or an enum, so
		// those are what both sides can be compared on.
		classicRef := p.classic[cf.Ref]
		switch {
		case classicRef != nil && classicRef.Enum != nil:
			// A classic enum is a Go string type without JSON methods, so --json and the
			// output carry any string in it as they do in a string field of sdk-go, such
			// as one that the proto declares as a string and the OpenAPI spec as an enum.
			if mf.Type != sdkgo.JSONTypeString {
				return classicOnlyf(
					"%s field %s%s is an enum in the classic SDK and %s in sdk-go",
					kind, prefix, name, describe(mf))
			}
			continue
		case classicRef != nil:
			if mf.Type != sdkgo.JSONTypeObject || mf.Ref == "" {
				return classicOnlyf(
					"%s field %s%s is a message in the classic SDK and %s in sdk-go",
					kind, prefix, name, describe(mf))
			}
		case cf.ItemsRef != "":
			if mf.Items != sdkgo.JSONTypeObject || mf.Ref == "" {
				return classicOnlyf(
					"the items of %s field %s%s are messages in the classic SDK "+
						"and not in sdk-go",
					kind, prefix, name)
			}
		}
		if mf.Ref == "" || p.climod.Schemas[mf.Ref] == nil {
			continue
		}
		switch {
		case mf.Type == sdkgo.JSONTypeObject:
			if classicRef == nil {
				// No classic schema describes the message, so the mapping keeps all of its
				// fields, and those of the messages it holds.
				if view != nil {
					view.Refs[name] = jsonView{Climod: mf.Ref}
				}
				p.keepAll(mf.Ref, views)
				continue
			}
			if view != nil {
				view.Refs[name] = jsonView{Climod: mf.Ref, Classic: cf.Ref}
			}
			reason := p.walk(kind, cf.Ref, mf.Ref, prefix+name+".", nil, seen, views)
			if reason != "" {
				return reason
			}
		case (mf.Type == sdkgo.JSONTypeArray || mf.Type == sdkgo.JSONTypeMap) &&
			mf.Items == sdkgo.JSONTypeObject:
			// cli.json gives no items_ref here, so sdk-go's message items have no classic
			// schema to compare with.
			if cf.ItemsRef == "" {
				return classicOnlyf(
					"cli.json names no schema for the items of %s field %s%s",
					kind, prefix, name)
			}
			if view != nil {
				view.Refs[name] = jsonView{Climod: mf.Ref, Classic: cf.ItemsRef}
			}
			reason := p.walk(kind, cf.ItemsRef, mf.Ref, prefix+name+"[*].", nil, seen, views)
			if reason != "" {
				return reason
			}
		}
	}
	return ""
}

// keepAll records in views, unless it is nil, the views of climod schema key and of the
// schemas it holds that keep all of their fields.
func (p *modularPlanner) keepAll(key string, views map[jsonView]*jsonViewFields) {
	v := jsonView{Climod: key}
	if views == nil || views[v] != nil {
		return
	}
	s := p.climod.Schemas[key]
	view := &jsonViewFields{Refs: map[string]jsonView{}}
	views[v] = view
	for _, name := range slices.Sorted(maps.Keys(s.Fields)) {
		if ref := s.Fields[name].Ref; ref != "" && p.climod.Schemas[ref] != nil {
			view.Refs[name] = jsonView{Climod: ref}
			p.keepAll(ref, views)
		}
	}
}

func typeMismatch(field, classic, sdkGo string) classicOnly {
	return classicOnlyf(
		"request field %s has type %s in the classic SDK and %s in sdk-go",
		field, classic, sdkGo)
}

// classicGoType returns the Go type of a scalar field of cli_v1, or "".
func classicGoType(e *EntityJSON) string {
	switch {
	case e.IsString:
		return "string"
	case e.IsBool:
		return "bool"
	case e.IsInt:
		return "int"
	case e.IsInt64:
		return "int64"
	case e.IsFloat64:
		return "float64"
	}
	return ""
}

// goType returns the Go type of a scalar climod field without an enum, or "".
func goType(f *sdkgo.Field) string {
	if f.Enum != "" {
		return ""
	}
	switch f.Type {
	case sdkgo.JSONTypeString:
		return "string"
	case sdkgo.JSONTypeBoolean:
		return "bool"
	case sdkgo.JSONTypeInteger:
		if f.Int64 {
			return "int64"
		}
		return "int"
	case sdkgo.JSONTypeNumber:
		if f.Float32 {
			return "float32"
		}
		return "float64"
	default:
		return ""
	}
}

// describe names the type of a climod field for a reason.
func describe(f *sdkgo.Field) string {
	if f.Enum != "" {
		if f.Pointer {
			return "optional enum"
		}
		return "enum"
	}
	if t := goType(f); t != "" {
		return t
	}
	return string(f.Type)
}

func isScalar(f *sdkgo.Field) bool {
	return goType(f) != ""
}

// isMessage reports whether f holds a message, and not a Struct, which has no Ref.
func isMessage(f *sdkgo.Field) bool {
	return f.Type == sdkgo.JSONTypeObject && f.Ref != ""
}
