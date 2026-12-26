// Command checkprogress checks the calls to Progress in a resources package, by default
// bundle/direct/dresources. Progress takes the resource's state as `any` and the framework checks
// its type only when the call runs, so a call on a path no test reaches could record the wrong
// type. This check makes it static. Every call must be:
//
//   - inside a method of a resource type, one with a DoCreate method (a method literal inside such a
//     method counts), so that the resource is known;
//   - passed a state of exactly the type DoCreate takes, the resource's state type.
//
// Usage, from the repository root: go run -modfile=tools/go.mod ./tools/checkprogress [package]
package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"os"

	"golang.org/x/tools/go/packages"
)

const defaultPackage = "./bundle/direct/dresources"

func main() {
	pattern := defaultPackage
	if len(os.Args) > 1 {
		pattern = os.Args[1]
	}
	problems, err := check(".", pattern)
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

// check loads the package pattern names, relative to dir, and returns one line per bad call to the
// package's own Progress function.
func check(dir, pattern string) ([]string, error) {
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
	progress, ok := pkg.Types.Scope().Lookup("Progress").(*types.Func)
	if !ok {
		return nil, fmt.Errorf("%s: no Progress function", pkg.PkgPath)
	}

	var problems []string
	report := func(node ast.Node, format string, args ...any) {
		pos := pkg.Fset.Position(node.Pos())
		problems = append(problems, fmt.Sprintf("%s: %s", pos, fmt.Sprintf(format, args...)))
	}
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || calledFunc(pkg.TypesInfo, call) != progress {
					return true
				}
				state, err := resourceStateType(pkg.TypesInfo, fn)
				if err != nil {
					report(call, "Progress called in %s: %v", fn.Name.Name, err)
					return true
				}
				if len(call.Args) != 4 {
					report(call, "Progress called with %d arguments, expected 4", len(call.Args))
					return true
				}
				got := pkg.TypesInfo.TypeOf(call.Args[2])
				if !types.Identical(got, state) {
					report(call.Args[2], "Progress state has type %s, expected the resource's state type %s", got, state)
				}
				return true
			})
		}
	}
	return problems, nil
}

// calledFunc returns the function a call names, or nil for a call through a value.
func calledFunc(info *types.Info, call *ast.CallExpr) *types.Func {
	var id *ast.Ident
	switch fun := call.Fun.(type) {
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

// resourceStateType returns the state type of the resource fn is a method of: the second parameter
// of the receiver type's DoCreate.
func resourceStateType(info *types.Info, fn *ast.FuncDecl) (types.Type, error) {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return nil, errors.New("not a method, so the resource is not known; call it from a method of the resource")
	}
	recv := info.TypeOf(fn.Recv.List[0].Type)
	if ptr, ok := recv.(*types.Pointer); ok {
		recv = ptr.Elem()
	}
	obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(recv), true, nil, "DoCreate")
	doCreate, ok := obj.(*types.Func)
	if !ok {
		return nil, fmt.Errorf("%s has no DoCreate method, so it is not a resource", recv)
	}
	params := doCreate.Signature().Params()
	if params.Len() != 2 {
		return nil, fmt.Errorf("%s.DoCreate takes %d parameters, expected (ctx, state)", recv, params.Len())
	}
	return params.At(1).Type(), nil
}
