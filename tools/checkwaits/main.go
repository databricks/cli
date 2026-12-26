// Command checkwaits checks how the resources in a resources package, by default
// bundle/direct/dresources, wait and read in DoCreate, DoUpdate and DoUpdateWithID:
//
//   - A method must not end with a wait: a wait with nothing after it only checks that the resource
//     is ready, which the framework does when the method calls Pending.
//   - A method must not end with a read: the framework reads the resource when something needs its
//     remote state, so a read just to return it costs a request.
//   - A wait in DoCreate after the create request must come after a Progress call: a deploy killed
//     during the wait would leave the new resource untracked.
//   - Only a resource with a Status method may call Pending.
//
// Waits are SDK waiters (WaitGet*, *AndWait, a waiter's Get and GetWithTimeout), retries.Poll and
// Retrier.Run with a poll that continues without writing, and functions named Wait*. Reads are SDK
// Get*, List*, Read* and ClusterStatus* calls and DoRead. A call to a function of the package counts
// as what that function and the functions passed to it do, and the reads in create and etag recovery
// (recover*) decide whether a failed write landed, so they count as the write. The end is found on
// each path through the last statements, including one that skips an if without an else; a path
// that leaves through an earlier return is not followed, so a wait just before it is not found.
//
// Usage, from the repository root: go run -modfile=tools/go.mod ./tools/checkwaits [package]
package main

import (
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

const defaultPackage = "./bundle/direct/dresources"

// sdkModule ends the SDK's import paths. Matching the end lets the tests use a stand-in SDK.
const sdkModule = "/databricks-sdk-go"

// allowed lists the findings in defaultPackage that are known and not fixed yet, as
// "<type>.<method>: <rule>", with why. An entry that no longer matches a finding is reported too,
// so the list only shrinks.
var allowed = map[string]string{
	"ResourceApp.DoCreate: ends with a wait":                           "stopping an app for lifecycle.started=false waits for STOPPED; needs a lifecycle-aware Status",
	"ResourceApp.DoUpdate: ends with a wait":                           "stopping an app for lifecycle.started=false waits for STOPPED; needs a lifecycle-aware Status",
	"ResourceCluster.DoCreate: ends with a wait":                       "terminating a cluster for lifecycle.started=false waits for TERMINATED; needs a lifecycle-aware Status",
	"ResourceCluster.DoUpdate: ends with a wait":                       "waits for RUNNING or TERMINATED; needs a lifecycle-aware Status",
	"ResourceMaterializationSet.DoCreate: ends with a wait":            "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourceMaterializationSet.DoCreate: waits before Progress":       "a deploy killed during the create operation leaves the set untracked; needs a Progress call before the wait",
	"ResourceMaterializationSet.DoUpdate: ends with a wait":            "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresBranch.DoCreate: ends with a wait":                "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresBranch.DoUpdate: ends with a wait":                "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresCatalog.DoCreate: ends with a wait":               "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresDataApi.DoCreate: ends with a wait":               "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresDataApi.DoCreate: waits before Progress":          "a deploy killed during the create operation leaves the Data API enabled but untracked, so the next create gets ALREADY_EXISTS; needs a Progress call before the wait",
	"ResourcePostgresDataApi.DoUpdate: ends with a wait":               "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresDatabase.DoCreate: ends with a wait":              "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresDatabase.DoUpdate: ends with a wait":              "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresEndpoint.DoCreate: ends with a read":              "a wait, not a read: polls GetEndpoint until its pending state clears; moving it to Pending needs a Status that follows the pending state",
	"ResourcePostgresEndpoint.DoUpdate: ends with a read":              "a wait, not a read: polls GetEndpoint until its pending state clears; moving it to Pending needs a Status that follows the pending state",
	"ResourcePostgresProject.DoCreate: ends with a wait":               "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresProject.DoUpdate: ends with a wait":               "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresRole.DoCreate: ends with a wait":                  "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresRole.DoUpdate: ends with a wait":                  "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresSnapshotSchedule.DoCreate: ends with a wait":      "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresSnapshotSchedule.DoCreate: waits before Progress": "its create is an update of a schedule that always exists, so a killed wait leaves nothing untracked",
	"ResourcePostgresSnapshotSchedule.DoUpdate: ends with a wait":      "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourcePostgresSyncedTable.DoCreate: ends with a wait":           "waits for the Lakebase operation; moving it to Pending needs a Status that can follow the operation",
	"ResourceSqlWarehouse.DoCreate: ends with a wait":                  "stopping a warehouse for lifecycle.started=false waits for STOPPED; needs a lifecycle-aware Status",
	"ResourceSqlWarehouse.DoUpdate: ends with a wait":                  "waits for RUNNING or STOPPED; needs a lifecycle-aware Status",
	"ResourceVectorSearchIndex.DoCreate: ends with a read":             "reads the endpoint UUID for the state, not the remote",
}

func main() {
	pattern := defaultPackage
	if len(os.Args) > 1 {
		pattern = os.Args[1]
	}
	problems, err := check(".", pattern, allowedFor(pattern))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, p)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
}

func allowedFor(pattern string) map[string]string {
	if pattern == defaultPackage {
		return allowed
	}
	return nil
}

type kind int

const (
	none kind = iota
	write
	wait
	read
	progress
)

// op is a wait, read or write a method makes: call names what was called, at the method's own call
// that leads to it.
type op struct {
	kind kind
	name string
	at   ast.Node
}

type checker struct {
	pkg      *packages.Package
	decls    map[*types.Func]*ast.FuncDecl
	progress *types.Func
	pending  *types.Func
	lastMemo map[*ast.FuncDecl][]op
	seqMemo  map[*ast.FuncDecl][]op
	visiting map[*ast.FuncDecl]bool
}

// check loads the package pattern names, relative to dir, and returns one line per finding that
// allow doesn't list, and one per entry of allow that matched nothing.
func check(dir, pattern string, allow map[string]string) ([]string, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo,
		Dir:  dir,
	}
	pkgs, err := packages.Load(cfg, pattern)
	if err != nil {
		return nil, err
	}
	if len(pkgs) != 1 {
		return nil, fmt.Errorf("%s: expected one package, got %d", pattern, len(pkgs))
	}
	pkg := pkgs[0]
	if len(pkg.Errors) > 0 {
		return nil, fmt.Errorf("%s: %w", pattern, pkg.Errors[0])
	}
	c := &checker{
		pkg:      pkg,
		decls:    map[*types.Func]*ast.FuncDecl{},
		lastMemo: map[*ast.FuncDecl][]op{},
		seqMemo:  map[*ast.FuncDecl][]op{},
		visiting: map[*ast.FuncDecl]bool{},
	}
	for name, dst := range map[string]**types.Func{"Progress": &c.progress, "Pending": &c.pending} {
		fn, ok := pkg.Types.Scope().Lookup(name).(*types.Func)
		if !ok {
			return nil, fmt.Errorf("%s: no %s function", pattern, name)
		}
		*dst = fn
	}
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				if obj, ok := pkg.TypesInfo.Defs[fn.Name].(*types.Func); ok {
					c.decls[obj] = fn
				}
			}
		}
	}

	var problems []string
	used := map[string]bool{}
	report := func(node ast.Node, key, format string, args ...any) {
		if _, ok := allow[key]; ok {
			used[key] = true
			return
		}
		pos := pkg.Fset.Position(node.Pos())
		problems = append(problems, fmt.Sprintf("%s: %s", pos, fmt.Sprintf(format, args...)))
	}

	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			c.checkPending(fn, report)
			recv := resourceType(pkg.TypesInfo, fn)
			if recv == nil || (fn.Name.Name != "DoCreate" && fn.Name.Name != "DoUpdate" && fn.Name.Name != "DoUpdateWithID") {
				continue
			}
			method := recv.Obj().Name() + "." + fn.Name.Name
			for _, last := range c.bodyLast(fn.Body) {
				switch last.kind {
				case wait:
					report(last.at, method+": ends with a wait", "%s ends with a wait (%s): call dresources.Pending instead, and let the framework wait", method, last.name)
				case read:
					report(last.at, method+": ends with a read", "%s ends with a read (%s): return the write's response or nil, and let the framework read", method, last.name)
				case none, write, progress:
				}
			}
			if fn.Name.Name == "DoCreate" {
				c.checkProgressBeforeWait(fn, method, report)
			}
		}
	}

	for key := range allow {
		if !used[key] {
			problems = append(problems, fmt.Sprintf("allowed %q matches nothing: remove it from the allowed list", key))
		}
	}
	slices.Sort(problems)
	return problems, nil
}

// checkPending reports a Pending call in a method of a type without a Status method.
func (c *checker) checkPending(fn *ast.FuncDecl, report func(ast.Node, string, string, ...any)) {
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || calledFunc(c.pkg.TypesInfo, call) != c.pending {
			return true
		}
		recv := resourceType(c.pkg.TypesInfo, fn)
		if recv == nil {
			report(call, "", "Pending called in %s, which is not a method of a resource", fn.Name.Name)
			return true
		}
		obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(recv), true, nil, "Status")
		if _, ok := obj.(*types.Func); !ok {
			report(call, "", "Pending called in %s.%s, but %s has no Status method", recv.Obj().Name(), fn.Name.Name, recv.Obj().Name())
		}
		return true
	})
}

// checkProgressBeforeWait reports the first wait in DoCreate that comes after the create request
// and before any Progress call.
func (c *checker) checkProgressBeforeWait(fn *ast.FuncDecl, method string, report func(ast.Node, string, string, ...any)) {
	wrote, progressed := false, false
	for _, o := range c.seq(fn) {
		switch o.kind {
		case write:
			wrote = true
		case progress:
			progressed = true
		case wait:
			if wrote && !progressed {
				report(o.at, method+": waits before Progress", "%s waits (%s) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked", method, o.name)
				return
			}
		case none, read:
		}
	}
}

// lastOps returns the operations that end stmts, on each path: those of the last statement that
// makes one, and of the statements before it while some path through it makes none (an if without
// an else, a switch without a default). It also reports whether every path makes one.
func (c *checker) lastOps(stmts []ast.Stmt) ([]op, bool) {
	var ops []op
	for _, stmt := range slices.Backward(stmts) {
		last, all := c.stmtLast(stmt)
		ops = append(ops, last...)
		if all {
			return ops, true
		}
	}
	return ops, false
}

func (c *checker) stmtLast(s ast.Stmt) ([]op, bool) {
	switch s := s.(type) {
	case *ast.BlockStmt:
		return c.lastOps(s.List)
	case *ast.IfStmt:
		ops, all := c.lastOps(s.Body.List)
		if s.Else != nil {
			elseOps, elseAll := c.stmtLast(s.Else)
			ops = append(ops, elseOps...)
			all = all && elseAll
		} else {
			all = false
		}
		if all {
			return ops, true
		}
		// A path whose branch makes none ends with the condition, or what comes before it.
		if cond := c.exprLast(s.Cond); len(cond) > 0 {
			return append(ops, cond...), true
		}
		if s.Init != nil {
			init, initAll := c.stmtLast(s.Init)
			return append(ops, init...), initAll
		}
		return ops, false
	case *ast.ForStmt:
		ops := c.bodyLast(s.Body)
		return ops, len(ops) > 0
	case *ast.RangeStmt:
		ops := c.bodyLast(s.Body)
		return ops, len(ops) > 0
	case *ast.SwitchStmt:
		return c.clausesLast(s.Body)
	case *ast.TypeSwitchStmt:
		return c.clausesLast(s.Body)
	case *ast.LabeledStmt:
		return c.stmtLast(s.Stmt)
	case *ast.DeferStmt, *ast.GoStmt, *ast.SelectStmt:
		return nil, false
	default:
		ops := c.exprLast(s)
		return ops, len(ops) > 0
	}
}

func (c *checker) bodyLast(body *ast.BlockStmt) []op {
	ops, _ := c.lastOps(body.List)
	return ops
}

func (c *checker) clausesLast(body *ast.BlockStmt) ([]op, bool) {
	var ops []op
	all, hasDefault := true, false
	for _, clause := range body.List {
		if cc, ok := clause.(*ast.CaseClause); ok {
			clauseOps, clauseAll := c.lastOps(cc.Body)
			ops = append(ops, clauseOps...)
			all = all && clauseAll
			hasDefault = hasDefault || cc.List == nil
		}
	}
	return ops, all && hasDefault
}

// exprLast returns the last operation the calls in n make, in the order they run.
func (c *checker) exprLast(n ast.Node) []op {
	calls := callsInOrder(n, false)
	for _, call := range slices.Backward(calls) {
		if ops := c.callLast(call); len(ops) > 0 {
			for j := range ops {
				ops[j].at = call
			}
			return ops
		}
	}
	return nil
}

// callLast returns what call does last.
func (c *checker) callLast(call *ast.CallExpr) []op {
	k, name := c.classify(call)
	if k != none {
		return []op{{kind: k, name: name}}
	}
	if lit, ok := call.Fun.(*ast.FuncLit); ok {
		return c.bodyLast(lit.Body)
	}
	if decl := c.localDecl(call); decl != nil {
		if ops := c.declLast(decl); len(ops) > 0 {
			return ops
		}
	}
	// A call that runs the functions it is passed, as retry.With and WaitCapped do, ends with what
	// the last of them ends with.
	for _, arg := range slices.Backward(call.Args) {
		switch arg := arg.(type) {
		case *ast.FuncLit:
			return c.bodyLast(arg.Body)
		default:
			if decl := c.funcValueDecl(arg); decl != nil {
				return c.declLast(decl)
			}
			if k, name := c.classifyFunc(c.funcValue(arg), nil); k != none {
				return []op{{kind: k, name: name}}
			}
		}
	}
	return nil
}

func (c *checker) declLast(decl *ast.FuncDecl) []op {
	if ops, ok := c.lastMemo[decl]; ok {
		return slices.Clone(ops)
	}
	if c.visiting[decl] {
		return nil
	}
	c.visiting[decl] = true
	ops := c.bodyLast(decl.Body)
	delete(c.visiting, decl)
	c.lastMemo[decl] = ops
	return slices.Clone(ops)
}

// seq returns the operations fn makes, in source order, with the calls to the package's functions
// expanded, each at fn's own call.
func (c *checker) seq(decl *ast.FuncDecl) []op {
	if ops, ok := c.seqMemo[decl]; ok {
		return ops
	}
	if c.visiting[decl] {
		return nil
	}
	c.visiting[decl] = true
	var ops []op
	for _, call := range callsInOrder(decl.Body, true) {
		k, name := c.classify(call)
		if k != none {
			if k == wait && strings.HasSuffix(name, "AndWait") {
				// The request and the wait for it in one call.
				ops = append(ops, op{kind: write, name: name, at: call})
			}
			ops = append(ops, op{kind: k, name: name, at: call})
			continue
		}
		if d := c.localDecl(call); d != nil {
			ops = append(ops, at(c.seq(d), call)...)
		}
		// The function values a call is passed run during it, as with retry.With, WaitCapped and the
		// package's own helpers.
		for _, arg := range call.Args {
			if d := c.funcValueDecl(arg); d != nil {
				ops = append(ops, at(c.seq(d), call)...)
			} else if k, name := c.classifyFunc(c.funcValue(arg), nil); k != none {
				ops = append(ops, op{kind: k, name: name, at: call})
			}
		}
	}
	delete(c.visiting, decl)
	c.seqMemo[decl] = ops
	return ops
}

func at(ops []op, node ast.Node) []op {
	out := slices.Clone(ops)
	for i := range out {
		out[i].at = node
	}
	return out
}

// classify returns what call does by itself, or none for a call that only does what the functions
// it calls or runs do.
func (c *checker) classify(call *ast.CallExpr) (kind, string) {
	return c.classifyFunc(calledFunc(c.pkg.TypesInfo, call), call)
}

// classifyFunc returns what a call of fn does by itself; call is nil for fn passed as a value.
func (c *checker) classifyFunc(fn *types.Func, call *ast.CallExpr) (kind, string) {
	if fn == nil || fn.Pkg() == nil {
		return none, ""
	}
	name := funcName(fn)
	switch {
	case fn == c.progress:
		return progress, name
	case fn.Pkg() == c.pkg.Types:
		if strings.HasPrefix(fn.Name(), "recover") {
			return write, name
		}
		if fn.Name() == "DoRead" {
			return read, name
		}
		return none, ""
	}
	path := fn.Pkg().Path()
	recv := recvName(fn)
	switch {
	case strings.HasSuffix(path, sdkModule+"/retries") && (fn.Name() == "Poll" || fn.Name() == "Run"):
		if call == nil {
			return none, ""
		}
		if lit := lastFuncLit(call); lit != nil && c.polls(lit) {
			return wait, name
		}
		return none, ""
	case strings.Contains(path, sdkModule+"/service/"):
		switch {
		case strings.HasPrefix(recv, "Wait") && (fn.Name() == "Get" || fn.Name() == "GetWithTimeout"):
			return wait, name
		case fn.Name() == "Wait" || strings.HasPrefix(fn.Name(), "WaitGet") || strings.HasSuffix(fn.Name(), "AndWait"):
			return wait, name
		case strings.HasPrefix(fn.Name(), "Get") || strings.HasPrefix(fn.Name(), "List") || strings.HasPrefix(fn.Name(), "Read") || strings.HasPrefix(fn.Name(), "ClusterStatus"):
			return read, name
		case recv != "":
			return write, name
		}
		return none, ""
	case strings.HasPrefix(fn.Name(), "Wait"):
		return wait, name
	case takesWorkspaceClient(fn):
		return write, name
	}
	return none, ""
}

// polls reports whether lit is a poll: it continues (retries.Continues) without writing.
func (c *checker) polls(lit *ast.FuncLit) bool {
	continues := false
	for _, call := range callsInOrder(lit.Body, true) {
		fn := calledFunc(c.pkg.TypesInfo, call)
		if fn != nil && fn.Pkg() != nil && strings.HasSuffix(fn.Pkg().Path(), sdkModule+"/retries") && fn.Name() == "Continues" {
			continues = true
		}
		if k, _ := c.classify(call); k == write {
			return false
		}
		if d := c.localDecl(call); d != nil && slices.ContainsFunc(c.seq(d), func(o op) bool { return o.kind == write }) {
			return false
		}
	}
	return continues
}

func (c *checker) localDecl(call *ast.CallExpr) *ast.FuncDecl {
	fn := calledFunc(c.pkg.TypesInfo, call)
	if fn == nil || fn.Pkg() != c.pkg.Types {
		return nil
	}
	return c.decls[originFunc(fn)]
}

// funcValue returns the function or method e names as a value (waiter.Wait), or nil.
func (c *checker) funcValue(e ast.Expr) *types.Func {
	var id *ast.Ident
	switch e := e.(type) {
	case *ast.Ident:
		id = e
	case *ast.SelectorExpr:
		id = e.Sel
	default:
		return nil
	}
	fn, _ := c.pkg.TypesInfo.Uses[id].(*types.Func)
	return fn
}

// funcValueDecl returns the declaration of the package's function or method that e names as a
// value (r.attempt), or nil.
func (c *checker) funcValueDecl(e ast.Expr) *ast.FuncDecl {
	fn := c.funcValue(e)
	if fn == nil || fn.Pkg() != c.pkg.Types {
		return nil
	}
	return c.decls[originFunc(fn)]
}

// callsInOrder returns the calls in n in the order they run: a call's arguments before the call.
// With intoLiterals, the calls in function literals come where the literals are.
func callsInOrder(n ast.Node, intoLiterals bool) []*ast.CallExpr {
	var out []*ast.CallExpr
	var visit func(ast.Node)
	visit = func(n ast.Node) {
		ast.Inspect(n, func(m ast.Node) bool {
			switch m := m.(type) {
			case *ast.FuncLit:
				return intoLiterals
			case *ast.CallExpr:
				visit(m.Fun)
				for _, arg := range m.Args {
					visit(arg)
				}
				out = append(out, m)
				return false
			}
			return true
		})
	}
	visit(n)
	return out
}

func lastFuncLit(call *ast.CallExpr) *ast.FuncLit {
	for _, arg := range slices.Backward(call.Args) {
		if lit, ok := arg.(*ast.FuncLit); ok {
			return lit
		}
	}
	return nil
}

func takesWorkspaceClient(fn *types.Func) bool {
	for param := range fn.Signature().Params().Variables() {
		if strings.HasSuffix(param.Type().String(), sdkModule+".WorkspaceClient") {
			return true
		}
	}
	return false
}

func originFunc(fn *types.Func) *types.Func {
	return fn.Origin()
}

func recvName(fn *types.Func) string {
	recv := fn.Signature().Recv()
	if recv == nil {
		return ""
	}
	t := recv.Type()
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	if named, ok := t.(*types.Named); ok {
		return named.Obj().Name()
	}
	return ""
}

func funcName(fn *types.Func) string {
	if recv := recvName(fn); recv != "" {
		return recv + "." + fn.Name()
	}
	if fn.Pkg() != nil {
		return fn.Pkg().Name() + "." + fn.Name()
	}
	return fn.Name()
}

// calledFunc returns the function a call names, or nil for a call through a value.
func calledFunc(info *types.Info, call *ast.CallExpr) *types.Func {
	fun := call.Fun
	if idx, ok := fun.(*ast.IndexExpr); ok {
		fun = idx.X
	}
	if idx, ok := fun.(*ast.IndexListExpr); ok {
		fun = idx.X
	}
	var id *ast.Ident
	switch fun := fun.(type) {
	case *ast.Ident:
		id = fun
	case *ast.SelectorExpr:
		id = fun.Sel
	default:
		return nil
	}
	fn, _ := info.Uses[id].(*types.Func)
	return fn
}

// resourceType returns the type fn is a method of, if that type is a resource (has a DoCreate
// method), or nil.
func resourceType(info *types.Info, fn *ast.FuncDecl) *types.Named {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return nil
	}
	recv := info.TypeOf(fn.Recv.List[0].Type)
	if ptr, ok := recv.(*types.Pointer); ok {
		recv = ptr.Elem()
	}
	named, ok := recv.(*types.Named)
	if !ok {
		return nil
	}
	obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(named), true, nil, "DoCreate")
	if _, ok := obj.(*types.Func); !ok {
		return nil
	}
	return named
}
