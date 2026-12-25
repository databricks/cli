package selection

import (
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
//     being named somewhere. Names the file declares itself, locals included, don't count.
//   - A suite starts from the invariant.X names in its own Go files, plus what runs for every
//     suite: the X named by Go code anywhere else under root (the TestInvariant harness, the
//     config hooks in configs/) and the files of package invariant with an init function.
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
	}

	// reach returns the files of package invariant that the names lead to, with the files in
	// always.
	reach := func(names []string) map[string]bool {
		reached := map[string]bool{}
		queue := slices.Clone(always)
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

	isSuiteDir := map[string]bool{}
	for _, suite := range suites {
		isSuiteDir[filepath.Join(root, filepath.FromSlash(suite))] = true
	}
	var common []string
	suiteNames := map[string][]string{}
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
		names := invariantNamesUsed(file)
		if dir := filepath.Dir(path); isSuiteDir[dir] && !strings.HasSuffix(path, "_test.go") {
			suiteNames[dir] = append(suiteNames[dir], names...)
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
		dir := filepath.Join(root, filepath.FromSlash(suite))
		for file := range reach(append(slices.Clone(common), suiteNames[dir]...)) {
			users[file] = append(users[file], suite)
		}
	}
	return users, nil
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

// invariantNamesUsed returns the X of each invariant.X in file, under whatever name file
// imports package invariant.
func invariantNamesUsed(file *ast.File) []string {
	pkgName := ""
	for _, spec := range file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil && path == invariantImportPath {
			pkgName = "invariant"
			if spec.Name != nil {
				pkgName = spec.Name.Name
			}
		}
	}
	if pkgName == "" {
		return nil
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
	return names
}
