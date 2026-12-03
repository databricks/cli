package cmdparity

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/databricks/cli/cmd/account"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/cmd/workspace"
	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/climod"
	"github.com/databricks/databricks-sdk-go"
	"github.com/spf13/cobra"
)

// command is one generated command, joined to its cli_v1 method and to the classic SDK method
// that its legacy path calls.
type command struct {
	// path is the command as typed after "databricks", such as "account groups list".
	path    string
	account bool
	service *clijson.ServiceJSON
	method  *clijson.MethodJSON
	cobra   *cobra.Command

	// classic is the type of the classic SDK method, without its receiver. classicPath names
	// the client field, the subservice accessor if any and the method that lead to it.
	classic     reflect.Type
	classicPath []string

	// modular is the climod method that the method joins to, or nil when sdk-go has none.
	modular *climodMethod
}

// climodDoc is climod's cli.json: libs/climod's mapping and the methods block, which only
// cligen and this suite read.
type climodDoc struct {
	climod.Mapping

	Methods map[string]*climodMethod `json:"methods"`
}

// climodMethod is the part of a climod method that the suite reads: the schema keys of its
// request and response.
type climodMethod struct {
	JoinKey  string `json:"join_key"`
	Request  string `json:"request"`
	Response string `json:"response"`
}

func readClimod(path string) (*climodDoc, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc climodDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &doc, nil
}

// pathParam matches a path parameter of a path template, with its segment pattern if it has
// one, as in "{name}" or "{name=projects/*}".
var pathParam = regexp.MustCompile(`\{[^}=]*(=[^}]*)?\}`)

// joinKey is the key that joins a cli_v1 method to its climod method: the verb and the path,
// with the name of each path parameter left out and its segment pattern kept. It is the rule
// of joinKey in internal/cligen, which this package can't import.
func joinKey(verb, path string) string {
	return verb + " " + pathParam.ReplaceAllString(path, "{${1}}")
}

// readCoverage returns the paths of the commands that the coverage file marks modular. Each of
// its lines is "<command path>: modular" or "<command path>: classic-only: <reason>".
func readCoverage(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var modular []string
	s := bufio.NewScanner(f)
	for n := 1; s.Scan(); n++ {
		cmd, status, ok := strings.Cut(s.Text(), ": ")
		switch {
		case !ok:
			return nil, fmt.Errorf("%s:%d: want \"<command path>: <status>\", got %q", path, n, s.Text())
		case status == "modular":
			modular = append(modular, cmd)
		case !strings.HasPrefix(status, "classic-only: "):
			return nil, fmt.Errorf("%s:%d: unknown status %q", path, n, status)
		}
	}
	return modular, s.Err()
}

// useModularCall matches the call through which a generated command asks the selector in
// libs/sdkgo for its SDK, and captures the command group that it names.
var useModularCall = regexp.MustCompile(`sdkgo\.UseModular\(ctx, "([^"]+)"\)`)

// modularBranchGroups returns the command groups whose generated commands have a modular
// branch, which calls sdkgo.UseModular. cligen generates the branch only for the groups on its
// allowlist, and a command of such a group that the coverage file marks modular has one.
func modularBranchGroups(root string) (map[string]bool, error) {
	groups := map[string]bool{}
	for _, dir := range []string{"workspace", "account"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range useModularCall.FindAllSubmatch(b, -1) {
				groups[string(m[1])] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return groups, nil
}

// commandGroup is the group that a command's modular branch names to the selector: its path
// without the command's own name, such as "account groups-v2".
func commandGroup(path string) string {
	words := strings.Fields(path)
	return strings.Join(words[:len(words)-1], " ")
}

// nameKey folds a name into the form that cli_v1 names, Go names and kebab-case command names
// share, so that they can be compared without porting cligen's casing functions.
func nameKey(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// serviceKey is the nameKey of a service's command name, which cligen derives from the service
// name without its "account" prefix.
func serviceKey(name string) string {
	return strings.TrimPrefix(nameKey(name), "account")
}

// commandTree builds the cobra commands of the workspace and account groups.
type commandTree struct {
	groups map[string]*cobra.Command
}

func newCommandTree(ctx context.Context) *commandTree {
	groups := map[string]*cobra.Command{}
	for _, spec := range workspace.All() {
		c := root.NewCommand(ctx, spec)
		groups[c.Name()] = c
	}
	groups["account"] = root.NewCommand(ctx, account.Spec)
	return &commandTree{groups: groups}
}

func (t *commandTree) find(words []string) (*cobra.Command, error) {
	c, ok := t.groups[words[0]]
	if !ok {
		return nil, fmt.Errorf("no command group %q", words[0])
	}
	for _, w := range words[1:] {
		i := slices.IndexFunc(c.Commands(), func(sub *cobra.Command) bool { return sub.Name() == w })
		if i < 0 {
			return nil, fmt.Errorf("%q has no subcommand %q", c.CommandPath(), w)
		}
		c = c.Commands()[i]
	}
	return c, nil
}

// resolveCommand joins the command at path to its cli_v1 method, its cobra command, its
// classic SDK method and its climod method.
func resolveCommand(doc *clijson.CliJSON, modular *climodDoc, tree *commandTree, path string) (*command, error) {
	words := strings.Fields(path)
	c := &command{path: path}
	rest := words
	if words[0] == "account" {
		c.account = true
		rest = words[1:]
	}
	if len(rest) != 2 && len(rest) != 3 {
		return nil, fmt.Errorf("%s: want a group, an optional subgroup and a command", path)
	}

	var parent *clijson.ServiceJSON
	for _, s := range doc.Commands.Services {
		if !s.HasParent && s.IsAccounts == c.account && serviceKey(s.Name) == nameKey(rest[0]) {
			parent = s
		}
	}
	if parent == nil {
		return nil, fmt.Errorf("%s: no service for %q in cli.json", path, rest[0])
	}
	c.service = parent
	if len(rest) == 3 {
		c.service = nil
		for _, s := range doc.Commands.Services {
			if s.ParentServiceID == parent.ID && serviceKey(s.Name) == nameKey(rest[1]) {
				c.service = s
			}
		}
		if c.service == nil {
			return nil, fmt.Errorf("%s: %s has no subservice %q in cli.json", path, parent.Name, rest[1])
		}
	}
	for _, m := range c.service.Methods {
		if nameKey(m.Name) == nameKey(rest[len(rest)-1]) {
			c.method = m
		}
	}
	if c.method == nil {
		return nil, fmt.Errorf("%s: %s has no method %q in cli.json", path, c.service.Name, rest[len(rest)-1])
	}

	var err error
	c.cobra, err = tree.find(words)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	client := reflect.TypeFor[databricks.WorkspaceClient]()
	if c.account {
		client = reflect.TypeFor[databricks.AccountClient]()
	}
	field, err := clientField(client, parent.Name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	svc := field.Type
	c.classicPath = []string{field.Name}
	if c.service != parent {
		sub, err := interfaceMethod(svc, c.service.Name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		svc = sub.Type.Out(0)
		c.classicPath = append(c.classicPath, sub.Name)
	}
	m, err := interfaceMethod(svc, c.method.Name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.classic = m.Type
	c.classicPath = append(c.classicPath, m.Name)

	key := joinKey(c.method.Verb, c.method.Path)
	for _, mm := range modular.Methods {
		if mm.JoinKey == key {
			c.modular = mm
		}
	}
	return c, nil
}

// clientField returns the type of the field of a classic client that holds the service, which
// cligen names after the service with or without its "account" prefix.
func clientField(client reflect.Type, service string) (reflect.StructField, error) {
	for _, key := range []string{nameKey(service), serviceKey(service)} {
		for f := range client.Fields() {
			if f.IsExported() && nameKey(f.Name) == key {
				return f, nil
			}
		}
	}
	return reflect.StructField{}, fmt.Errorf("%s has no field for service %s", client, service)
}

func interfaceMethod(t reflect.Type, name string) (reflect.Method, error) {
	for m := range t.Methods() {
		if nameKey(m.Name) == nameKey(name) {
			return m, nil
		}
	}
	return reflect.Method{}, fmt.Errorf("%s has no method %s", t, name)
}
