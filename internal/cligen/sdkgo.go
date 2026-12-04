package main

import (
	"encoding/json"
	"fmt"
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

// pathParamsMismatch returns why the path parameters of m, in the order of its path,
// don't have the JSON names of cm's, or "". cli_v1 names a path parameter after its
// OpenAPI parameter, which can differ from the field that sdk-go sends in the path, as
// name and name_arg do, so a positional argument would set another field.
func pathParamsMismatch(m *MethodJSON, cm *climodMethod) classicOnly {
	matches := pathParamNameRE.FindAllStringSubmatch(m.Path, -1)
	for i, match := range matches {
		name := match[1]
		if i >= len(cm.PathParams) || cm.PathParams[i] != name {
			sdkGo := "missing"
			if i < len(cm.PathParams) {
				sdkGo = cm.PathParams[i]
			}
			return classicOnlyf("path parameter %s is %s in sdk-go", name, sdkGo)
		}
	}
	return ""
}

// namedIDFields gives the JSON names of the name and the id of the list item that a name
// prompt selects from, keyed by the prompt's map in cli_v1. cli_v1 writes only the map's
// name, so a command whose prompt is not listed here has no plan.
var namedIDFields = map[string]struct{ name, id string }{
	"PolicyNameToPolicyIdMap": {name: "name", id: "policy_id"},
}

// excludedFromPrompts are the commands that service.go.tmpl gives no name prompt.
var excludedFromPrompts = []string{
	"workspace get-status",
	"provider-exchanges get",
	"provider-exchanges delete",
	"provider-exchanges delete-listing-from-exchange",
	"provider-exchanges list-exchanges-for-listing",
	"provider-exchanges list-listings-for-exchange",
	"storage-credentials get",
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

	// JSONSchema is the climod key of the message that --json decodes into, or "" for a
	// command without --json.
	JSONSchema string

	// Flags, Args and Required are the request fields that the flags and the positional
	// arguments set, and the required scalar fields that the request sends as their zero
	// value when nothing sets them, as the classic SDK sends them.
	Flags    []FlagPlan
	Args     []FieldPlan
	Required []FieldPlan

	// List is how a paginated command iterates over its items, and Prompt how its name
	// prompt lists names; each is nil for a command without one.
	List   *ListPlan
	Prompt *PromptPlan
}

// FieldPlan is a scalar field of an sdk-go request that an input sets.
type FieldPlan struct {
	// Field is cli_v1's field.
	Field *FieldJSON

	// InBody reports whether the field is a field of the body's message rather than of
	// the request.
	InBody bool

	// Climod is the field in climod's schema of the message that holds it.
	Climod *sdkgo.Field

	// GoType is the field's Go type, a scalar type or the climod key of an enum.
	GoType string
}

// FlagKind is how a flag sets its field.
type FlagKind int

const (
	// FlagPtr sets a pointer field through flags.PtrVar.
	FlagPtr FlagKind = iota

	// FlagValue sets a value field through the flag of pflag of its type.
	FlagValue

	// FlagEnum sets an enum field through flags.EnumVar.
	FlagEnum

	// FlagParam is a string that the command parses into the field, a timestamp, a
	// duration or a field mask, as the classic command does.
	FlagParam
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

	// Hidden reports that the flag is hidden, and Usage is its fixed help text, or ""
	// for the text that the field's summary gives.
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
}

// PromptPlan is how a command's name prompt lists names through sdk-go.
type PromptPlan struct {
	// Method is the list method of the command's service, and List how its items are
	// iterated.
	Method *climodMethod
	List   ListPlan

	// Name and ID are the fields of an item that the prompt shows and returns.
	Name *sdkgo.Field
	ID   *sdkgo.Field
}

// classicOnly is the reason that a command can't use the modular Go SDK.
type classicOnly string

func classicOnlyf(format string, args ...any) classicOnly {
	return classicOnly(fmt.Sprintf(format, args...))
}

// modularPlanner plans the commands of one batch.
type modularPlanner struct {
	climod  *climodDoc
	classic map[string]*clijson.SchemaJSON
	byKey   map[string]*climodMethod

	// hooks gives, for a service, the file that registers each of its methods' override
	// hooks, keyed by the method's camel name.
	hooks map[*ServiceJSON]map[string]string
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
	return &modularPlanner{climod: doc, classic: classic, byKey: byKey, hooks: hooks}
}

// hookRE matches the registration of a method's override hook, such as
// "listOverrides = append(listOverrides, listOverride)", and captures the method's camel
// name. A service's own hooks, cmdOverrides, run on the service's command, which both
// SDKs share.
var hookRE = regexp.MustCompile(`\b([a-z][A-Za-z0-9]*)Overrides\s*=\s*append\(`)

// findOverrideHooks returns the override hooks that the hand-written files next to each
// service's generated file under targetDir register.
func findOverrideHooks(
	targetDir string, services []*ServiceJSON,
) (map[*ServiceJSON]map[string]string, error) {
	hooks := map[*ServiceJSON]map[string]string{}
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
			b, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}
			for _, match := range hookRE.FindAllStringSubmatch(string(b), -1) {
				if match[1] == "cmd" {
					continue
				}
				if hooks[s] == nil {
					hooks[s] = map[string]string{}
				}
				hooks[s][match[1]] = filepath.Base(file)
			}
		}
	}
	return hooks, nil
}

// join returns the sdk-go method of m, or why m has none.
func (p *modularPlanner) join(m *MethodJSON) (*climodMethod, classicOnly) {
	key := joinKey(m.Verb, m.Path)
	cm := p.byKey[key]
	if cm == nil {
		return nil, classicOnlyf("no sdk-go method for %s", key)
	}
	return cm, ""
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
	plan, reason := p.planCall(s, m)
	if reason != "" {
		return nil, reason
	}
	// The modular commands don't parse these JSON strings from their inputs yet. sdk-go's
	// types for them are core/types.Time, Duration and FieldMask[T].
	for _, f := range plan.Flags {
		if f.Kind == FlagParam {
			return nil, classicOnlyf(
				"flag --%s is a %s, which the modular path doesn't parse yet", f.Name, f.GoType)
		}
	}
	for _, a := range plan.Args {
		if isWellKnown(a.GoType) {
			return nil, classicOnlyf(
				"positional argument %s is a %s, which the modular path doesn't parse yet",
				a.Field.Name, a.GoType)
		}
	}
	if s.hasNamePrompt(m) {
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
	if reason := pathParamsMismatch(m, cm); reason != "" {
		return nil, reason
	}
	switch {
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

	if m.canUseJSON() {
		classicKey := pkg + "." + m.Request.PascalName
		if m.RequestBodyField != nil {
			classicKey = pkg + "." + m.RequestBodyField.Entity.PascalName
		}
		if reason := p.missing("request", classicKey, bodySchema); reason != "" {
			return nil, reason
		}
		plan.JSONSchema = bodySchema
	}

	// target returns the plan of request field f, which the body's message holds when
	// cli_v1 sends it in the body.
	target := func(f *FieldJSON) (FieldPlan, classicOnly) {
		inBody := m.RequestBodyField != nil && !f.IsPath && !f.IsQuery
		schema := cm.Request
		if inBody {
			schema = bodySchema
		}
		mf := p.field(schema, f.Name)
		if mf == nil {
			return FieldPlan{}, classicOnlyf("request field %s isn't in sdk-go's %s",
				f.Name, schema)
		}
		return FieldPlan{Field: f, InBody: inBody, Climod: mf}, ""
	}

	for _, b := range flagBindings(m) {
		fp, reason := target(b.field)
		if reason != "" {
			return nil, reason
		}
		flag, reason := p.planFlag(fp, b)
		if reason != "" {
			return nil, reason
		}
		plan.Flags = append(plan.Flags, flag)
	}

	for _, f := range m.RequiredPositionalArguments {
		fp, reason := target(f)
		if reason != "" {
			return nil, reason
		}
		if reason := p.planScalar(&fp); reason != "" {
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
		if fp.Climod.Pointer && fp.Climod.OneofVariant == "" && isScalar(fp.Climod) {
			plan.Required = append(plan.Required, fp)
		}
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
			list, reason := p.planList(cm, m.Pagination)
			if reason != "" {
				return nil, reason
			}
			plan.List = list
		}
	}
	return plan, ""
}

// planFlag returns how flag b sets its field fp.
func (p *modularPlanner) planFlag(fp FieldPlan, b flagBinding) (FlagPlan, classicOnly) {
	flag := FlagPlan{FieldPlan: fp, Name: b.flag, Hidden: b.hidden, Usage: b.usage}
	e := fp.Field.Entity
	mf := fp.Climod
	if mf.OneofVariant != "" {
		return flag, classicOnlyf("flag --%s sets a member of a oneof", b.flag)
	}
	switch {
	case b.param:
		if reason := wellKnownMismatch(fp); reason != "" {
			return flag, reason
		}
		flag.Kind = FlagParam
		flag.GoType = string(mf.Type)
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
		flag.Kind = FlagValue
		if mf.Pointer {
			flag.Kind = FlagPtr
		}
	}
	return flag, ""
}

// planScalar sets fp's Go type, when its sdk-go field has the Go type of cli_v1's field:
// a flag of pflag, flags.PtrVar and fmt.Sscan then parse it as the classic command does.
func (p *modularPlanner) planScalar(fp *FieldPlan) classicOnly {
	e := fp.Field.Entity
	if e.IsTimestamp || e.IsDuration || e.IsFieldMask {
		fp.GoType = string(fp.Climod.Type)
		return wellKnownMismatch(*fp)
	}
	if fp.Climod.OneofVariant != "" {
		return classicOnlyf("request field %s is a member of a oneof", fp.Field.Name)
	}
	if len(e.Enum) > 0 {
		return p.planEnum(fp)
	}
	classic := classicGoType(e)
	sdkGo := goType(fp.Climod)
	if classic == "" || classic != sdkGo {
		if classic == "" {
			classic = "non-scalar"
		}
		return typeMismatch(fp.Field.Name, classic, describe(fp.Climod))
	}
	fp.GoType = sdkGo
	return ""
}

// isWellKnown reports whether a FieldPlan's GoType is a timestamp, a duration or a field
// mask.
func isWellKnown(goType string) bool {
	switch sdkgo.JSONType(goType) {
	case sdkgo.JSONTypeTimestamp, sdkgo.JSONTypeDuration, sdkgo.JSONTypeFieldMask:
		return true
	default:
		return false
	}
}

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

// planList returns how the items of list method cm are iterated: by its iterator, or,
// when the classic SDK makes one request, by the only field of its response when it is a
// list of messages. pg is cli_v1's pagination of the method.
func (p *modularPlanner) planList(
	cm *climodMethod, pg *PaginationJSON,
) (*ListPlan, classicOnly) {
	if cm.Pagination != nil {
		return &ListPlan{Iterator: cm.Pagination.Iterator, Item: cm.Pagination.Item}, ""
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

// planPrompt returns how the name prompt of a command of s lists names through sdk-go.
func (p *modularPlanner) planPrompt(s *ServiceJSON) (*PromptPlan, classicOnly) {
	mapName := s.List.NamedIdMap.PascalName
	fields, ok := namedIDFields[mapName]
	if !ok {
		return nil, classicOnlyf(
			"cli.json gives no name and id fields of the %s prompt",
			mapName,
		)
	}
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
	name := p.field(list.Item, fields.name)
	id := p.field(list.Item, fields.id)
	if !isPromptString(name) || !isPromptString(id) {
		return nil, classicOnlyf(
			"the %s prompt's name and id aren't string fields of sdk-go's %s",
			mapName, list.Item)
	}
	return &PromptPlan{Method: call.Method, List: *list, Name: name, ID: id}, ""
}

func isPromptString(f *sdkgo.Field) bool {
	return f != nil && f.Type == sdkgo.JSONTypeString && f.Enum == "" &&
		f.OneofVariant == "" && !strings.Contains(f.Go, ".")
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

// hasNamePrompt reports whether service.go.tmpl gives command m a prompt that lists the
// names of the service's items when its one positional argument is missing.
func (s *ServiceJSON) hasNamePrompt(m *MethodJSON) bool {
	request := m.Request
	if m.RequestBodyField != nil {
		request = m.RequestBodyField.Entity
	}
	noPrompt := m.IsCrudCreate ||
		slices.Contains(excludedFromPrompts, s.KebabName()+" "+m.KebabName())
	singleArg := m.HasRequiredPositionalArguments && request != nil &&
		len(m.RequiredPositionalArguments) == 1 && len(request.RequiredFields) == 1
	namedIDMap := s.List != nil && s.List.NamedIdMap != nil && m.PascalName() != "List"
	return !noPrompt && singleArg && namedIDMap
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

// missing returns why the fields of the classic schema classicKey, and of the messages
// they hold, aren't all in climod's schema climodKey under the same JSON names, or "".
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
			return classicOnlyf("%s field %s%s isn't in sdk-go's %s",
				kind, prefix, name, climodKey)
		}
		// cli.json gives a field's type only as the schema of a message or an enum, so
		// those are what both sides can be compared on.
		classicRef := p.classic[cf.Ref]
		switch {
		case classicRef != nil && classicRef.Enum != nil:
			if mf.Enum == "" {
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
		}
		if mf.Ref == "" || p.climod.Schemas[mf.Ref] == nil {
			continue
		}
		switch {
		case mf.Type == sdkgo.JSONTypeObject:
			if classicRef == nil {
				continue
			}
			reason := p.walk(kind, cf.Ref, mf.Ref, prefix+name+".", seen)
			if reason != "" {
				return reason
			}
		case (mf.Type == sdkgo.JSONTypeArray || mf.Type == sdkgo.JSONTypeMap) &&
			mf.Items == sdkgo.JSONTypeObject:
			// cli.json names no schema for the items of a list or a map, so they are
			// paired by the name of sdk-go's type in the classic package. That misses
			// a classic type of another package or name, such as a nested proto
			// message, whose classic name drops the underscores.
			typeName := mf.Ref[strings.LastIndex(mf.Ref, ".")+1:]
			classicPkg, _, _ := strings.Cut(classicKey, ".")
			item := classicPkg + "." + typeName
			if p.classic[item] == nil {
				return classicOnlyf(
					"the items of %s field %s%s pair with no classic schema, "+
						"since cli.json names none and has no %s",
					kind,
					prefix,
					name,
					item,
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

	// hidden reports that the flag is hidden, and usage is its fixed help text, or ""
	// for the text that the field's summary gives.
	hidden bool
	usage  string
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
				out = append(out, flagBinding{
					field:   f,
					flag:    "page-size",
					classic: bodyObj(f),
					hidden:  true,
				})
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
	hidden := func(f *FieldJSON, usage string) {
		out = append(out, flagBinding{
			field:   f,
			flag:    f.KebabName(),
			classic: reqVar + "." + f.PascalName(),
			hidden:  true,
			usage:   usage,
		})
	}
	if m.Path == clusterEvents {
		for _, f := range m.AllFields {
			if f.Name == "offset" {
				hidden(f, "")
			}
		}
	} else if pg.Token != nil && pg.Token.PollField != nil {
		hidden(pg.Token.PollField, "Pagination token.")
	}
	if pg.Offset != nil {
		hidden(pg.Offset, "")
	}
	if pg.Limit != nil && pg.Limit.KebabName() != "limit" {
		hidden(pg.Limit, "Number of results per API page.")
	}
	if pg.MaxResults != nil {
		hidden(pg.MaxResults, "")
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
