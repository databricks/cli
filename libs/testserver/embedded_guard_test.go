package testserver

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The CLI's experimental fake workspace mode runs this package inside the CLI: NewEmbedded
// registers every default handler (see embedded.go). There, a handler must not start a process,
// a goroutine or timer that outlives a request, a listener or a network request, and must not
// change what it does by the token. The two tests below fail when the package gains such code,
// or a route that is not part of the API, until someone has checked that an embedded server
// cannot reach it.

// guardFinding is one kind of such code in one function: file, function, and what it does.
type guardFinding struct {
	File, Func, What string
}

func (f guardFinding) String() string {
	return f.File + " " + f.Func + ": " + f.What
}

// embeddedGuardAllowlist is every guarded thing the package does today, with why an embedded
// server never runs it.
var embeddedGuardAllowlist = map[guardFinding]string{
	{"jobs.go", "FakeWorkspace.executePythonWheelTask", "exec.Command: starts a process"}: "runs a job task's code; JobsRunNow skips task code when noTaskExecution is set, which NewEmbedded sets",
	{"jobs.go", "FakeWorkspace.executeNotebookTask", "exec.Command: starts a process"}:    "as executePythonWheelTask",
	{"jobs.go", "FakeWorkspace.executeSparkPythonTask", "exec.Command: starts a process"}: "as executePythonWheelTask",
	{"jobs.go", "FakeWorkspace.getOrCreateClusterEnv", "exec.Command: starts a process"}:  "creates the environment executePythonWheelTask and executeSparkPythonTask run in",

	{"ssh.go", "Server.sshTunnelHandler", "exec.CommandContext: starts a process"}: "the SSH tunnel under /driver-proxy-api/, which an embedded server refuses",
	{"ssh.go", "Server.sshTunnelHandler", ".Go: starts a goroutine"}:               "as above",

	{"kill.go", "killProcess", "os.FindProcess: finds a process to signal"}:      "kill rules run in withKillRules, which wraps the listeners of New and AddHost; an embedded server has no listener and no /__testserver/kill",
	{"process_unix.go", "waitForProcessExit", "syscall.Kill: signals a process"}: "signal 0, to see whether killProcess's process has exited",
	{"loopback.go", "ListenLoopback", "net.Listen: opens a listener"}:            "used by New and AddHost; NewEmbedded calls neither, and AddHost returns before it for an embedded server",

	{"fake_workspace.go", "NewFakeWorkspace", "ServicePrincipalTokenPrefix: selects behavior by token prefix"}:    "NewEmbedded passes embeddedToken, which has no prefix",
	{"fake_workspace.go", "NewFakeWorkspace", "EventualConsistencyTokenPrefix: selects behavior by token prefix"}: "as above",
	{"fake_workspace.go", "isGuestToken", "GuestServicePrincipalTokenPrefix: selects behavior by token prefix"}:   "an embedded server handles every request with embeddedToken, whatever the client sends",
	{"fake_workspace.go", "userForToken", "ServicePrincipalTokenPrefix: selects behavior by token prefix"}:        "as isGuestToken",
	{"server.go", "workspaceKeyForToken", "UserNameTokenPrefix: selects behavior by token prefix"}:                "reached only through getWorkspaceForToken, which an embedded server's dispatch does not call",
	{"server.go", "workspaceKeyForToken", "ServicePrincipalTokenPrefix: selects behavior by token prefix"}:        "as above",
	{"server.go", "workspaceKeyForToken", "GuestServicePrincipalTokenPrefix: selects behavior by token prefix"}:   "as above",
}

func TestEmbeddedGuardAllowlist(t *testing.T) {
	found := scanGuarded(t)
	for _, f := range found {
		if _, ok := embeddedGuardAllowlist[f]; !ok {
			t.Errorf(`libs/testserver gained code an embedded server must not run:
  %s
Check that NewEmbedded cannot reach it: for example it is behind a route isRefusedPath refuses
(embedded.go), or a FakeWorkspace setting NewEmbedded turns off, as noTaskExecution does for job
task code. Then add it to embeddedGuardAllowlist in this file, with that reason.`, f)
		}
	}
	for f := range embeddedGuardAllowlist {
		if !slices.Contains(found, f) {
			t.Errorf("embeddedGuardAllowlist lists %s, which the package no longer has: remove it", f)
		}
	}
}

// embeddedAPIPrefixes are the prefixes of the routes that model the API, which an embedded
// server serves.
var embeddedAPIPrefixes = map[string]string{
	"/api/":          "the REST API",
	"/oidc/":         "the OAuth endpoints",
	"/.well-known/":  "the host metadata",
	"/ai-gateway/":   "the AI gateway's MCP services",
	"/telemetry-ext": "the telemetry upload, which the CLI does not send in fake workspace mode",
}

func TestEmbeddedRoutesAreAPIOrRefused(t *testing.T) {
	e := newTestEmbedded(t)
	for _, r := range embeddedRoutes(e) {
		if isRefusedPath(r) || hasPrefixIn(r, embeddedAPIPrefixes) {
			continue
		}
		t.Errorf(`the test server registers %s, which is neither part of the API nor refused by an
embedded server (embedded.go). If the route exists for tests to steer the server, register it
under /__testserver/, or add its prefix to embeddedRefusedPrefixes in embedded.go. If it models
the API, add its prefix to embeddedAPIPrefixes in this file.`, r)
	}
}

// Every refused route is refused: answered 501 without reaching its handler.
func TestEmbeddedRefusesRefusedRoutes(t *testing.T) {
	e := newTestEmbedded(t)
	wildcard := regexp.MustCompile(`\{[^}]*\}`)
	for host, router := range embeddedRouters(e) {
		for _, r := range routesOf(router) {
			if !isRefusedPath(r) {
				continue
			}
			path := wildcard.ReplaceAllString(r, "x")
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+host+path, nil)
			require.NoError(t, err)
			resp, err := e.RoundTrip(req)
			require.NoError(t, err, r)
			resp.Body.Close()
			assert.Equal(t, http.StatusNotImplemented, resp.StatusCode, r)
		}
	}
}

// scanGuarded returns the guarded code in the package's non-test sources and those of its
// subpackages, by file and function.
func scanGuarded(t *testing.T) []guardFinding {
	var found []guardFinding
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		path = filepath.ToSlash(path)
		for _, decl := range file.Decls {
			// A constant's declaration is not a use of it.
			if g, ok := decl.(*ast.GenDecl); ok && g.Tok == token.CONST {
				continue
			}
			fn := funcName(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				if what := guarded(n); what != "" {
					f := guardFinding{File: path, Func: fn, What: what}
					if !slices.Contains(found, f) {
						found = append(found, f)
					}
				}
				return true
			})
		}
		return nil
	})
	require.NoError(t, err)
	return found
}

// guardedCalls are the calls that start a process, a timer, a listener or a request.
var guardedCalls = map[string]string{
	"exec.Command":          "starts a process",
	"exec.CommandContext":   "starts a process",
	"os.StartProcess":       "starts a process",
	"syscall.Exec":          "starts a process",
	"syscall.ForkExec":      "starts a process",
	"os.FindProcess":        "finds a process to signal",
	"syscall.Kill":          "signals a process",
	"time.AfterFunc":        "starts a timer",
	"time.NewTimer":         "starts a timer",
	"time.NewTicker":        "starts a timer",
	"time.Tick":             "starts a timer",
	"time.After":            "starts a timer",
	"net.Listen":            "opens a listener",
	"net.ListenPacket":      "opens a listener",
	"httptest.NewServer":    "opens a listener",
	"httptest.NewTLSServer": "opens a listener",
	"http.ListenAndServe":   "opens a listener",
	"net.Dial":              "opens a connection",
	"net.DialTimeout":       "opens a connection",
	"http.Get":              "sends a request",
	"http.Post":             "sends a request",
	"http.Head":             "sends a request",
	"http.PostForm":         "sends a request",
}

// guardedNames are the names whose use sends requests or selects behavior by token.
var guardedNames = map[string]string{
	"http.DefaultClient":               "sends a request",
	"http.DefaultTransport":            "sends a request",
	"http.Client":                      "sends requests",
	"UserNameTokenPrefix":              "selects behavior by token prefix",
	"ServicePrincipalTokenPrefix":      "selects behavior by token prefix",
	"GuestServicePrincipalTokenPrefix": "selects behavior by token prefix",
	"EventualConsistencyTokenPrefix":   "selects behavior by token prefix",
}

// guarded says what n does that an embedded server must not run, or "".
func guarded(n ast.Node) string {
	switch n := n.(type) {
	case *ast.GoStmt:
		return "go statement: starts a goroutine"
	case *ast.CallExpr:
		if name := selectorName(n.Fun); guardedCalls[name] != "" {
			return name + ": " + guardedCalls[name]
		}
		// sync.WaitGroup.Go and errgroup.Group.Go.
		if s, ok := n.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Go" {
			return ".Go: starts a goroutine"
		}
	case *ast.SelectorExpr:
		if name := selectorName(n); guardedNames[name] != "" {
			return name + ": " + guardedNames[name]
		}
	case *ast.Ident:
		if guardedNames[n.Name] != "" {
			return n.Name + ": " + guardedNames[n.Name]
		}
	}
	return ""
}

// funcName is the name of the function decl declares, with its receiver type, or "package
// level" for another declaration.
func funcName(decl ast.Decl) string {
	f, ok := decl.(*ast.FuncDecl)
	if !ok {
		return "package level"
	}
	if f.Recv == nil || len(f.Recv.List) != 1 {
		return f.Name.Name
	}
	recv := f.Recv.List[0].Type
	if s, ok := recv.(*ast.StarExpr); ok {
		recv = s.X
	}
	if i, ok := recv.(*ast.IndexExpr); ok {
		recv = i.X
	}
	if i, ok := recv.(*ast.Ident); ok {
		return i.Name + "." + f.Name.Name
	}
	return f.Name.Name
}

func selectorName(e ast.Expr) string {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	x, ok := s.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return x.Name + "." + s.Sel.Name
}

// embeddedRouters returns the routers of an embedded server by the host they answer for.
func embeddedRouters(e *Embedded) map[string]*Router {
	routers := map[string]*Router{e.workspaceHost: e.server.Router}
	maps.Copy(routers, e.hosts)
	return routers
}

// embeddedRoutes returns the paths of every route an embedded server registers, on any host.
func embeddedRoutes(e *Embedded) []string {
	var paths []string
	for _, r := range embeddedRouters(e) {
		paths = append(paths, routesOf(r)...)
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// routesOf returns the paths of the routes registered on r, without their methods.
func routesOf(r *Router) []string {
	var paths []string
	for p := range r.exact {
		paths = append(paths, p)
	}
	for p := range r.fallback {
		paths = append(paths, p)
	}
	for pattern := range r.wildcard {
		_, p, _ := strings.Cut(pattern, " ")
		paths = append(paths, p)
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

func hasPrefixIn(path string, prefixes map[string]string) bool {
	for p := range prefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}
