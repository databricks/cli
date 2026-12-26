package selection

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// invariantImportPath is the Go package of the code the invariant suites share, the .go files
// directly in bundle/invariant.
const invariantImportPath = "github.com/databricks/cli/acceptance/bundle/invariant"

// invariantCodeUsers maps each non-test .go file of package invariant, by base name, to the
// suites that can run its code. It works on names, without type information:
//   - A file uses another when it names a top-level identifier the other declares; a method
//     goes with its receiver type, since a value of the type can't exist without the type
//     being named somewhere, and a file that declares a type uses it, which pulls in the
//     type's methods in other files. Other names the file declares itself, locals included,
//     don't count.
//   - A suite starts from the invariant.X names in its own Go files, plus what runs for every
//     suite: the X named by Go code anywhere else under root (the TestInvariant harness, the
//     config hooks in configs/), the names of the suite packages it imports, and the files of
//     package invariant with an init function or a var _ = initializer.
//
// A named package-level var initializer is assumed to do nothing at init that a suite which
// never names the var depends on: a panic there fails every local run of TestInvariant in CI
// anyway, and counting every initializer with a call would tie the sync.OnceValue tables of
// the local-only code to every suite.
//
// It reads the files as they are now, so a change that removes the only thing that tied a
// file to a suite (an init, a use) selects the suites that still reach the file.
//
// suites are FindInvariantDirs's names.
func invariantCodeUsers(root string, suites []string) (map[string][]string, error) {
	pkgDir := filepath.Join(root, filepath.FromSlash(invariantDirPrefix))
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()
	declaredIn := map[string][]string{}
	uses := map[string][]string{}
	var always []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		// Without SkipObjectResolution the parser resolves the names a file declares itself,
		// locals included, and leaves the rest in Unresolved: the top-level names of the
		// package's other files, imports and builtins.
		file, err := parser.ParseFile(fset, filepath.Join(pkgDir, name), nil, 0)
		if err != nil {
			return nil, err
		}
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				switch {
				case decl.Recv != nil:
					declaredIn[receiverTypeName(decl.Recv)] = append(declaredIn[receiverTypeName(decl.Recv)], name)
				case decl.Name.Name == "init":
					always = append(always, name)
				default:
					declaredIn[decl.Name.Name] = append(declaredIn[decl.Name.Name], name)
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						declaredIn[spec.Name.Name] = append(declaredIn[spec.Name.Name], name)
					case *ast.ValueSpec:
						for _, ident := range spec.Names {
							// var _ = f() exists for what f does at init.
							if ident.Name == "_" && len(spec.Values) > 0 {
								always = append(always, name)
							}
							declaredIn[ident.Name] = append(declaredIn[ident.Name], name)
						}
					}
				}
			}
		}
		uses[name] = []string{}
		for _, ident := range file.Unresolved {
			uses[name] = append(uses[name], ident.Name)
		}
		// The resolver leaves out a composite literal's bare keys, which may be field names
		// (go.dev/issue/45160); a key that names another file's constant is a use.
		ast.Inspect(file, func(node ast.Node) bool {
			if kv, ok := node.(*ast.KeyValueExpr); ok {
				if ident, ok := kv.Key.(*ast.Ident); ok && ident.Obj == nil {
					uses[name] = append(uses[name], ident.Name)
				}
			}
			return true
		})
		// A type this file declares resolves here, so its methods in other files are reached
		// through it.
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok {
				for _, spec := range gen.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						uses[name] = append(uses[name], ts.Name.Name)
					}
				}
			}
		}
	}

	isSuiteDir := map[string]bool{}
	suiteOfImport := map[string]string{}
	for _, suite := range suites {
		dir := filepath.Join(root, filepath.FromSlash(suite))
		isSuiteDir[dir] = true
		suiteOfImport[invariantImportPath+"/"+strings.TrimPrefix(suite, invariantDirPrefix)] = dir
	}
	var common []string
	suiteNames := map[string][]string{}
	// A suite that imports another suite's package runs that package's code too.
	suiteImports := map[string][]string{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || filepath.Dir(path) == filepath.Clean(pkgDir) {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		names, err := invariantNamesUsed(file)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if dir := filepath.Dir(path); isSuiteDir[dir] && !strings.HasSuffix(path, "_test.go") {
			suiteNames[dir] = append(suiteNames[dir], names...)
			for _, spec := range file.Imports {
				if imported, ok := suiteOfImport[importPath(spec)]; ok {
					suiteImports[dir] = append(suiteImports[dir], imported)
				}
			}
		} else {
			common = append(common, names...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	users := map[string][]string{}
	for name := range uses {
		users[name] = nil
	}
	for _, suite := range suites {
		names := slices.Clone(common)
		seen := map[string]bool{}
		queue := []string{filepath.Join(root, filepath.FromSlash(suite))}
		for len(queue) > 0 {
			dir := queue[0]
			queue = queue[1:]
			if seen[dir] {
				continue
			}
			seen[dir] = true
			names = append(names, suiteNames[dir]...)
			queue = append(queue, suiteImports[dir]...)
		}
		for file := range reachedFiles(declaredIn, uses, always, names) {
			users[file] = append(users[file], suite)
		}
	}
	return users, nil
}

// reachedFiles returns the files of package invariant that names lead to, with seed: the
// files declaring a name, then the files declaring the names those use, and so on. declaredIn
// and uses are as in invariantCodeUsers.
func reachedFiles(declaredIn, uses map[string][]string, seed, names []string) map[string]bool {
	reached := map[string]bool{}
	queue := slices.Clone(seed)
	for _, n := range names {
		queue = append(queue, declaredIn[n]...)
	}
	for len(queue) > 0 {
		file := queue[0]
		queue = queue[1:]
		if reached[file] {
			continue
		}
		reached[file] = true
		for _, n := range uses[file] {
			queue = append(queue, declaredIn[n]...)
		}
	}
	return reached
}

// receiverTypeName returns the type a method is declared on, without its pointer and type
// parameters.
func receiverTypeName(recv *ast.FieldList) string {
	expr := recv.List[0].Type
	for {
		switch e := expr.(type) {
		case *ast.StarExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.Ident:
			return e.Name
		default:
			return ""
		}
	}
}

// importPath returns the path spec imports.
func importPath(spec *ast.ImportSpec) string {
	path, _ := strconv.Unquote(spec.Path.Value)
	return path
}

// invariantNamesUsed returns the X of each invariant.X in file, under whatever name file
// imports package invariant. A dot import names them bare, which this doesn't follow.
func invariantNamesUsed(file *ast.File) ([]string, error) {
	pkgName := ""
	for _, spec := range file.Imports {
		if importPath(spec) == invariantImportPath {
			pkgName = "invariant"
			if spec.Name != nil {
				pkgName = spec.Name.Name
			}
		}
	}
	if pkgName == "." {
		return nil, errors.New("dot import of " + invariantImportPath)
	}
	if pkgName == "" {
		return nil, nil
	}
	var names []string
	ast.Inspect(file, func(node ast.Node) bool {
		if sel, ok := node.(*ast.SelectorExpr); ok {
			if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == pkgName {
				names = append(names, sel.Sel.Name)
			}
		}
		return true
	})
	return names, nil
}
