package sdkgoparity

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

var (
	errNoClient = errors.New("no sdk-go client is registered for the package")
	errorType   = reflect.TypeFor[error]()
)

// The cases that the harness runs for each method.
const (
	caseRequest              = "request"
	caseRequestOneofMember   = "request-first-oneof-member"
	caseRequestOneofGroup    = "request-oneof-group-in-field-mask"
	caseResponse             = "response"
	caseResponseOneofMember  = "response-first-oneof-member"
	caseResponseWithoutWait  = "response-no-wait"
	caseResponseNoWaitDetail = "the response that the classic waiter keeps and --no-wait prints"
)

// finding is one measured difference of one method.
type finding struct {
	// method is the climod key of the sdk-go method.
	method string
	// name is the cli_v1 method, such as "compute.ClusterPolicies.Get".
	name     string
	caseName string
	diff     partDiff
	category *category
}

// skip records a part of a method that the harness can't compare, and why.
type skip struct {
	name      string
	climodKey string
	// reason is one of the skip constants, and detail what it applies to.
	reason string
	detail string
}

// The reasons why the harness can't compare a method, or a part of it.
const (
	skipNoPair       = "No climod method has the method's join key"
	skipPanic        = "The classic method panics against the recording server"
	skipNoClassic    = "The classic client has no such service or method"
	skipNoClient     = "No sdk-go client is registered for the package"
	skipUnexported   = "The sdk-go method is unexported, so only the package's operation types call it"
	skipNoSDKMethod  = "The sdk-go client has no such method"
	skipRequestJSON  = "The sdk-go request has no JSON methods"
	skipPathField    = "A classic path field has no sdk-go path parameter"
	skipNoResponse   = "The classic method returns no response, so there is no output to compare"
	skipResponseJSON = "The sdk-go response has no JSON methods"
)

// harness runs both SDKs against one recorder.
type harness struct {
	server  *recorder
	clients *clients
	mod     *climodSpec
	synth   *synthesizer

	findings []*finding
	skips    []*skip
	compared map[string]int
}

func (h *harness) skip(p *pair, reason, format string, args ...any) {
	h.skips = append(h.skips, &skip{name: p.name(), climodKey: p.climodKey, reason: reason, detail: fmt.Sprintf(format, args...)})
}

func (h *harness) find(p *pair, caseName string, d partDiff) {
	h.findIn(classifyContext{mod: h.mod, method: p.climod}, p, caseName, d)
}

// findIn records a difference, split by category.
func (h *harness) findIn(c classifyContext, p *pair, caseName string, d partDiff) {
	for _, part := range classify(c, caseName, d) {
		h.findings = append(h.findings, &finding{method: p.climodKey, name: p.name(), caseName: caseName, diff: part.diff, category: part.category})
	}
}

// run compares one method's request and response, recording what it can't compare.
func (h *harness) run(ctx context.Context, p *pair) {
	if p.climod == nil {
		h.skip(p, skipNoPair, "%s", joinKey(p.method.Verb, p.method.Path))
		return
	}
	defer func() {
		if r := recover(); r != nil {
			h.skip(p, skipPanic, "%v", r)
		}
	}()
	classic, err := h.classicMethod(p)
	if err != nil {
		h.skip(p, skipNoClassic, "%v", err)
		return
	}
	client, err := h.clients.sdkGoClient(ctx, p.climod.Package, p.service.IsAccounts)
	if err != nil {
		h.skip(p, skipNoClient, "%s", p.climod.Package)
		return
	}
	sdkGo := reflect.ValueOf(client).MethodByName(p.climod.Method)
	if !sdkGo.IsValid() {
		if r := []rune(p.climod.Method); len(r) > 0 && unicode.IsLower(r[0]) {
			h.skip(p, skipUnexported, "%s", p.climod.Method)
		} else {
			h.skip(p, skipNoSDKMethod, "%s.Client.%s", p.climod.Package, p.climod.Method)
		}
		return
	}
	h.compared[p.climodKey]++
	h.runRequest(ctx, p, classic, sdkGo)
	h.runResponse(p, classic, sdkGo, reflect.ValueOf(client))
}

// accessorName is the name of the classic client's field, or the parent's accessor method,
// that returns a service, as cligen's service template derives it.
func accessorName(name string) string {
	if name == "" {
		return ""
	}
	camel := strings.ToLower(name[:1]) + name[1:]
	return strings.TrimPrefix(camel, "account")
}

// serviceField returns the classic client's field of a service. cligen trims "account" from
// the names of the services it generates commands for, and the others keep it.
func serviceField(root reflect.Value, name string) reflect.Value {
	if v := fieldFold(root, accessorName(name)); v.IsValid() {
		return v
	}
	return fieldFold(root, name)
}

func fieldFold(v reflect.Value, name string) reflect.Value {
	t := v.Type()
	for i := range t.NumField() {
		if strings.EqualFold(t.Field(i).Name, name) {
			return v.Field(i)
		}
	}
	return reflect.Value{}
}

func methodFold(v reflect.Value, name string) reflect.Value {
	t := v.Type()
	for i := range t.NumMethod() {
		if strings.EqualFold(t.Method(i).Name, name) {
			return v.Method(i)
		}
	}
	return reflect.Value{}
}

// classicMethod returns the classic API method that cli_v1's method names.
func (h *harness) classicMethod(p *pair) (reflect.Value, error) {
	root := reflect.ValueOf(h.clients.workspace).Elem()
	clientName := "WorkspaceClient"
	if p.service.IsAccounts {
		root = reflect.ValueOf(h.clients.account).Elem()
		clientName = "AccountClient"
	}
	var api reflect.Value
	if p.parent != nil {
		parent := serviceField(root, p.parent.Name)
		if !parent.IsValid() {
			return reflect.Value{}, fmt.Errorf("the classic %s has no service %s", clientName, p.parent.Name)
		}
		accessor := methodFold(parent, accessorName(p.service.Name))
		if !accessor.IsValid() {
			return reflect.Value{}, fmt.Errorf("the classic %s.%s has no service %s", clientName, p.parent.Name, p.service.Name)
		}
		api = accessor.Call(nil)[0]
	} else {
		api = serviceField(root, p.service.Name)
		if !api.IsValid() {
			return reflect.Value{}, fmt.Errorf("the classic %s has no service %s", clientName, p.service.Name)
		}
	}
	m := methodFold(api, p.method.Name)
	if !m.IsValid() {
		return reflect.Value{}, fmt.Errorf("the classic %s service has no method %s", p.service.Name, p.method.Name)
	}
	return m, nil
}

// deepCopy copies a synthesized JSON value.
// It decodes numbers as json.Number, so an int64 above 2^53 keeps its value.
func deepCopy(v map[string]any) map[string]any {
	b, _ := json.Marshal(v)
	out, _ := decodeJSON(b)
	return out.(map[string]any)
}

// sanitize keeps the server's address, which changes on every run, out of an error.
func (h *harness) sanitize(err error) string {
	return strings.ReplaceAll(err.Error(), h.server.URL, "<host>")
}

func (h *harness) runRequest(ctx context.Context, p *pair, classic, sdkGo reflect.Value) {
	if !p.climod.RequestJSON {
		h.skip(p, skipRequestJSON, "%s", p.climod.Request)
		return
	}
	var classicType reflect.Type
	if classic.Type().NumIn() == 2 {
		classicType = classic.Type().In(1)
	}
	root := h.fieldMaskRoot(p, sdkGo.Type().In(1))
	synth := &synthesizer{mod: h.mod, fieldMask: h.synth.fieldMaskFor(root)}
	in := &requestInput{value: map[string]any{}, classicFields: map[string][]string{}}
	if classicType != nil {
		in = synth.request(classicType, p.climod, pathParamNames(p.method.Path))
	}
	if len(in.unmatched) > 0 {
		h.skip(p, skipPathField, "%s", strings.Join(in.unmatched, ", "))
		return
	}
	h.compareRequest(ctx, p, caseRequest, in.value, in, classicType, classic, sdkGo)
	reduced := deepCopy(in.value)
	if h.synth.keepFirstOneofMember(reduced, p.climod.Request, nil) {
		h.compareRequest(ctx, p, caseRequestOneofMember, reduced, in, classicType, classic, sdkGo)
	} else {
		reduced = in.value
	}
	// The field masks of some APIs name a oneof rather than its members.
	groups := h.synth.oneofGroupPaths(root)
	masks := h.synth.fieldMaskFields(p.climod.Request)
	if len(groups) == 0 || len(masks) == 0 {
		return
	}
	withGroups := deepCopy(reduced)
	set := false
	for _, name := range masks {
		if _, ok := withGroups[name]; ok {
			withGroups[name] = strings.Join(append([]string{synth.fieldMaskValue()}, groups...), ",")
			set = true
		}
	}
	if set {
		h.compareRequest(ctx, p, caseRequestOneofGroup, withGroups, in, classicType, classic, sdkGo)
	}
}

// fieldMaskRoot returns the message whose fields the request's field masks name. sdk-go
// checks each path against that message, so the harness tries each message the request
// holds with sdk-go's own check.
func (h *harness) fieldMaskRoot(p *pair, sdkGoRequest reflect.Type) string {
	masks := h.synth.fieldMaskFields(p.climod.Request)
	if len(masks) == 0 {
		return ""
	}
	for _, root := range h.synth.maskRoots(p.climod.Request) {
		value := map[string]any{}
		for _, name := range masks {
			value[name] = h.synth.fieldMaskFor(root)
		}
		raw, _ := json.Marshal(value)
		if json.Unmarshal(raw, reflect.New(sdkGoRequest).Interface()) == nil {
			return root
		}
	}
	return ""
}

// compareRequest builds both requests from value, sends them and compares what was sent.
func (h *harness) compareRequest(ctx context.Context, p *pair, caseName string, value map[string]any, in *requestInput, classicType reflect.Type, classic, sdkGo reflect.Value) {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	args := []reflect.Value{reflect.ValueOf(ctx)}
	if classicType != nil {
		req := reflect.New(classicType)
		if err := json.Unmarshal(raw, req.Interface()); err != nil {
			h.find(p, caseName, partDiff{part: "input", kind: "classic", detail: "classic can't decode the input: " + h.sanitize(err)})
			return
		}
		for _, goName := range sortedKeys(in.classicFields) {
			v, ok := getPath(value, in.classicFields[goName])
			if !ok {
				continue
			}
			b, _ := json.Marshal(v)
			if err := json.Unmarshal(b, req.Elem().FieldByName(goName).Addr().Interface()); err != nil {
				h.find(p, caseName, partDiff{part: "input", kind: "classic", detail: fmt.Sprintf("classic can't set %s: %s", goName, h.sanitize(err))})
				return
			}
		}
		args = append(args, req.Elem())
	}
	sdkReq := reflect.New(sdkGo.Type().In(1))
	if err := json.Unmarshal(raw, sdkReq.Interface()); err != nil {
		h.find(p, caseName, partDiff{part: "input", kind: "sdk-go", detail: "sdk-go's UnmarshalJSON rejects the input: " + h.sanitize(err)})
		return
	}

	var classicErr, sdkGoErr error
	classicRequests := h.server.record(func() { classicErr = callClassic(ctx, classic, args) })
	sdkGoRequests := h.server.record(func() {
		out := sdkGo.Call([]reflect.Value{reflect.ValueOf(ctx), sdkReq.Elem()})
		sdkGoErr = callError(out)
	})
	if len(classicRequests) == 0 || len(sdkGoRequests) == 0 {
		switch {
		case len(classicRequests) == 0 && len(sdkGoRequests) == 0:
			h.find(p, caseName, partDiff{part: "error", kind: "both", detail: fmt.Sprintf("neither SDK sends the request: classic %s; sdk-go %s", errText(h, classicErr), errText(h, sdkGoErr))})
		case len(classicRequests) == 0:
			h.find(p, caseName, partDiff{part: "error", kind: "classic", detail: "classic sends no request: " + errText(h, classicErr)})
		default:
			h.find(p, caseName, partDiff{part: "error", kind: "sdk-go", detail: "sdk-go sends no request: " + errText(h, sdkGoErr)})
		}
		return
	}
	if len(classicRequests) != len(sdkGoRequests) {
		h.find(p, caseName, partDiff{part: "requests", kind: "count", detail: fmt.Sprintf("classic sends %d requests, sdk-go %d", len(classicRequests), len(sdkGoRequests))})
	}
	for i := range min(len(classicRequests), len(sdkGoRequests)) {
		for _, d := range compareRequests(classicRequests[i], sdkGoRequests[i]) {
			h.find(p, caseName, d)
		}
	}
}

func errText(h *harness, err error) string {
	if err == nil {
		return "no error"
	}
	return h.sanitize(err)
}

// callError returns the error that a call's last result holds.
func callError(out []reflect.Value) error {
	if len(out) == 0 {
		return nil
	}
	err, _ := reflect.TypeAssert[error](out[len(out)-1])
	return err
}

// callClassic calls a classic API method, and for one that returns an iterator, reads the
// iterator's first page, which is when the classic SDK sends the request.
func callClassic(ctx context.Context, m reflect.Value, args []reflect.Value) error {
	out := m.Call(args)
	if len(out) > 0 && out[0].Kind() == reflect.Interface && !out[0].IsNil() {
		if hasNext := out[0].MethodByName("HasNext"); hasNext.IsValid() {
			hasNext.Call([]reflect.Value{reflect.ValueOf(ctx)})
			if next := out[0].MethodByName("Next"); next.IsValid() {
				return callError(next.Call([]reflect.Value{reflect.ValueOf(ctx)}))
			}
		}
	}
	return callError(out)
}

// responseShape is what a method gives its caller: a message, the items of its pages, or
// the result that its waiter or operation waits for.
type responseShape struct {
	kind string
	typ  reflect.Type
	// schema is the climod schema key of an sdk-go type.
	schema string
	// noWait is the classic waiter's Response type, which --no-wait prints.
	noWait reflect.Type
}

const (
	shapeNone    = "no response"
	shapeMessage = "a message"
	shapeList    = "a list"
	shapeItems   = "the items of its pages"
	shapeWait    = "the result it waits for"
)

// classicShape returns what a classic API method of type t gives its caller.
func classicShape(t reflect.Type) responseShape {
	if t.NumOut() == 0 || t.Out(0) == errorType {
		return responseShape{kind: shapeNone}
	}
	out := t.Out(0)
	if out.Kind() == reflect.Interface {
		if next, ok := out.MethodByName("Next"); ok {
			if _, ok := out.MethodByName("HasNext"); ok {
				return responseShape{kind: shapeItems, typ: next.Type.Out(0)}
			}
		}
		if wait, ok := out.MethodByName("Wait"); ok {
			if wait.Type.NumOut() < 2 {
				return responseShape{kind: shapeNone}
			}
			return responseShape{kind: shapeWait, typ: wait.Type.Out(0).Elem()}
		}
	}
	if out.Kind() == reflect.Pointer && out.Elem().Kind() == reflect.Struct {
		if response, ok := out.Elem().FieldByName("Response"); ok {
			if _, ok := out.Elem().FieldByName("Poll"); ok {
				get, _ := out.MethodByName("Get")
				return responseShape{kind: shapeWait, typ: get.Type.Out(0).Elem(), noWait: response.Type.Elem()}
			}
		}
		return responseShape{kind: shapeMessage, typ: out.Elem()}
	}
	if out.Kind() == reflect.Slice {
		return responseShape{kind: shapeList, typ: out}
	}
	return responseShape{kind: shapeMessage, typ: out}
}

// sdkGoShape returns what sdk-go's method m gives its caller, preferring the items of a
// paginated method when the classic method returns items.
func sdkGoShape(m *climodMethod, method, client reflect.Value, classic responseShape) responseShape {
	t := method.Type()
	if t.NumOut() < 2 {
		return responseShape{kind: shapeNone}
	}
	if m.Pagination != nil && classic.kind == shapeItems {
		if it := client.MethodByName(m.Pagination.Iterator); it.IsValid() {
			// iter.Seq2[*Item, error] is a func(yield func(*Item, error) bool).
			item := it.Type().Out(0).In(0).In(0)
			return responseShape{kind: shapeItems, typ: item.Elem(), schema: m.Pagination.Item}
		}
	}
	out := t.Out(0)
	if waiter := m.Wait; waiter != nil || m.LongRunningOperation != nil {
		if waiter == nil {
			waiter = m.LongRunningOperation
		}
		wait, ok := out.MethodByName("Wait")
		if ok && wait.Type.NumOut() == 2 {
			return responseShape{kind: shapeWait, typ: wait.Type.Out(0).Elem(), schema: waiter.Result}
		}
		return responseShape{kind: shapeNone}
	}
	return responseShape{kind: shapeMessage, typ: out.Elem(), schema: m.Response}
}

func (h *harness) runResponse(p *pair, classic, sdkGo, client reflect.Value) {
	classicResp := classicShape(classic.Type())
	if classicResp.kind == shapeNone {
		h.skip(p, skipNoResponse, "")
		return
	}
	if !p.climod.ResponseJSON {
		h.skip(p, skipResponseJSON, "%s", p.climod.Response)
		return
	}
	sdkGoResp := sdkGoShape(p.climod, sdkGo, client, classicResp)
	if classicResp.kind == shapeWait && classicResp.noWait != nil && hasFields(classicResp.noWait) && sdkGoResp.kind == shapeWait && !returnsType(sdkGo.Type().Out(0), p.climod.Package, p.climod.Response) {
		h.find(p, caseResponseWithoutWait, partDiff{part: "json", kind: "no-wait", detail: fmt.Sprintf("%s returns no %s: sdk-go's waiter holds only what it polls with, so --no-wait has nothing to print", sdkGo.Type().Out(0), caseResponseNoWaitDetail)})
	}
	if classicResp.kind == shapeItems && sdkGoResp.kind == shapeMessage {
		// The classic SDK iterates over the list field of the response, which the CLI prints
		// as a JSON array, so the items are compared with that field of sdk-go's message.
		items := responseShape{kind: shapeList, typ: reflect.SliceOf(classicResp.typ)}
		h.compareListResponse(p, items, sdkGoResp, "items-in-message", "classic prints the items of the response's %q as a JSON array, sdk-go the response, an object")
		return
	}
	if classicResp.kind != sdkGoResp.kind && (classicResp.kind != shapeList || sdkGoResp.kind != shapeMessage) {
		h.find(p, caseResponse, partDiff{part: "json", kind: "shape", detail: fmt.Sprintf("classic gives %s, sdk-go %s", classicResp.kind, sdkGoResp.kind)})
		return
	}
	if classicResp.kind == shapeList {
		h.compareListResponse(p, classicResp, sdkGoResp, "list-in-message", "classic prints the JSON array, sdk-go an object that holds it in %q")
		return
	}
	value := h.responseValue(classicResp, sdkGoResp.schema)
	h.compareResponse(p, caseResponse, value, classicResp.typ, sdkGoResp)
	if reduced, ok := value.(map[string]any); ok {
		reduced = deepCopy(reduced)
		if h.synth.keepFirstOneofMember(reduced, sdkGoResp.schema, nil) {
			h.compareResponse(p, caseResponseOneofMember, reduced, classicResp.typ, sdkGoResp)
		}
	}
}

// returnsType reports whether an accessor of t, a method that takes no arguments and so
// doesn't poll, returns the sdk-go message whose climod key is schemaKey, in package pkg.
func returnsType(t reflect.Type, pkg, schemaKey string) bool {
	_, name, _ := strings.Cut(schemaKey, ".")
	for m := range t.Methods() {
		if m.Type.NumIn() != 1 {
			continue
		}
		for out := range m.Type.Outs() {
			for out.Kind() == reflect.Pointer {
				out = out.Elem()
			}
			if out.PkgPath() == pkg && out.Name() == name {
				return true
			}
		}
	}
	return false
}

func hasFields(t reflect.Type) bool {
	for field := range t.Fields() {
		if jsonName(field) != "" {
			return true
		}
	}
	return false
}

// responseValue synthesizes a response that sets every field of the classic type and of
// sdk-go's schema, the schema of each item when the classic type is a list.
func (h *harness) responseValue(classic responseShape, schema string) any {
	union := &synthesizer{mod: h.mod, union: true}
	t := classic.typ
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Slice {
		v, _ := union.value(t, &climodField{Type: "array", Items: "object", Ref: schema}, "item", nil)
		return v
	}
	v, _ := union.value(t, &climodField{Ref: schema}, "response", nil)
	return v
}

// compareResponse decodes the same response bytes with both SDKs and compares the JSON that
// each writes of what it decoded.
func (h *harness) compareResponse(p *pair, caseName string, value any, classicType reflect.Type, sdkGo responseShape) {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	classicOut, classicErr := roundTrip(raw, classicType)
	sdkGoOut, sdkGoErr := roundTrip(raw, sdkGo.typ)
	c := classifyContext{mod: h.mod, method: p.climod, classicType: classicType, schema: sdkGo.schema}
	switch {
	case classicErr != nil && sdkGoErr != nil:
		h.find(p, caseName, partDiff{part: "json", kind: "decode", detail: fmt.Sprintf("neither SDK decodes the response: classic %s; sdk-go %s", h.sanitize(classicErr), h.sanitize(sdkGoErr))})
	case classicErr != nil:
		h.find(p, caseName, partDiff{part: "json", kind: "decode", detail: "classic can't decode the response: " + h.sanitize(classicErr)})
	case sdkGoErr != nil:
		h.find(p, caseName, partDiff{part: "json", kind: "decode", detail: "sdk-go can't decode the response: " + h.sanitize(sdkGoErr)})
	default:
		for _, d := range compareJSON(classicOut, sdkGoOut) {
			d.part = "json"
			h.findIn(c, p, caseName, d)
		}
	}
}

// compareListResponse compares a response that the API sends as a bare JSON array. The
// classic SDK returns it as a slice. sdk-go's client decodes it into the one list field of
// its response message (the HTTP rule's response_body), so the harness wraps it the same way.
// It records the wrapper as a difference of kind, described by detail with the list field.
func (h *harness) compareListResponse(p *pair, classic, sdkGo responseShape, kind, detail string) {
	var lists []string
	if schema := h.mod.Schemas[sdkGo.schema]; schema != nil {
		for _, name := range sortedKeys(schema.Fields) {
			if schema.Fields[name].Type == "array" {
				lists = append(lists, name)
			}
		}
	}
	if len(lists) != 1 {
		h.find(p, caseResponse, partDiff{part: "json", kind: "shape", detail: fmt.Sprintf("classic gives %s, sdk-go %s with %d list fields", shapeList, shapeMessage, len(lists))})
		return
	}
	h.find(p, caseResponse, partDiff{part: "json", kind: kind, detail: fmt.Sprintf(detail, lists[0])})
	itemSchema := h.mod.Schemas[sdkGo.schema].Fields[lists[0]].Ref
	value := h.responseValue(classic, itemSchema)
	h.compareListItems(p, caseResponse, value, lists[0], classic.typ, sdkGo.typ, itemSchema)
	raw, _ := json.Marshal(value)
	reduced, _ := decodeJSON(raw)
	removed := false
	for _, item := range reduced.([]any) {
		removed = h.synth.keepFirstOneofMember(item, itemSchema, nil) || removed
	}
	if removed {
		h.compareListItems(p, caseResponseOneofMember, reduced, lists[0], classic.typ, sdkGo.typ, itemSchema)
	}
}

// compareListItems decodes a JSON array with the classic list type, and wrapped in the list
// field of sdk-go's message, and compares the arrays that each writes.
func (h *harness) compareListItems(p *pair, caseName string, value any, list string, classicType, sdkGoType reflect.Type, itemSchema string) {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	wrapped, _ := json.Marshal(map[string]json.RawMessage{list: raw})
	classicOut, classicErr := roundTrip(raw, classicType)
	sdkGoOut, sdkGoErr := roundTrip(wrapped, sdkGoType)
	c := classifyContext{mod: h.mod, method: p.climod, classicType: classicType, schema: itemSchema}
	if classicErr != nil || sdkGoErr != nil {
		h.findIn(c, p, caseName, partDiff{part: "json", kind: "decode", detail: fmt.Sprintf("classic %s; sdk-go %s", errText(h, classicErr), errText(h, sdkGoErr))})
		return
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(sdkGoOut, &fields)
	for _, d := range compareJSON(classicOut, fields[list]) {
		d.part = "json"
		h.findIn(c, p, caseName, d)
	}
}

// roundTrip decodes raw into a new value of type t and returns the JSON that encoding/json
// writes of it, which is what -o json prints.
func roundTrip(raw []byte, t reflect.Type) ([]byte, error) {
	v := reflect.New(t)
	if err := json.Unmarshal(raw, v.Interface()); err != nil {
		return nil, err
	}
	return json.Marshal(v.Interface())
}

// sortFindings orders findings by method, case, part and kind.
func sortFindings(findings []*finding) {
	slices.SortStableFunc(findings, func(a, b *finding) int {
		return cmp.Or(
			cmp.Compare(a.method, b.method),
			cmp.Compare(a.caseName, b.caseName),
			cmp.Compare(a.diff.part, b.diff.part),
			cmp.Compare(a.diff.kind, b.diff.kind),
		)
	})
}
