package testserver

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// HandlerFunc is the test-server handler signature.
type HandlerFunc func(req Request) any

// Router maps method+path to a HandlerFunc. Wildcards use Go 1.22 ServeMux
// placeholder syntax ({name} or {name...}).
//
// # Why a custom router
//
// Go 1.22 added method matching ("GET /path") and {name}/{name...}
// placeholders to http.ServeMux, covering most of what we previously used
// gorilla/mux for. But two ServeMux behaviors make it inconvenient to use
// directly in the test server:
//
//   - Exact and wildcard patterns conflict when they cover the same
//     request under different methods. ServeMux treats `GET /x` as
//     matching both GET and HEAD, so it overlaps with `HEAD /{path...}`
//     and panics at registration. Test fixtures register both kinds of
//     routes side by side, so we keep exact paths in our own map and
//     only delegate wildcards to ServeMux. Exact lookup runs first;
//     misses fall through to ServeMux, which also lets a wildcard
//     handler serve methods that the exact registration doesn't cover.
//
//   - ServeMux panics on duplicate pattern registration. Router silently
//     drops the later registration — first wins. Two callers rely on this:
//     AddDefaultHandlers (libs/testserver/handlers.go) installs fallback
//     handlers that any test stub for the same pattern can override, and
//     startLocalServer (acceptance/internal/prepare_server.go) iterates
//     test.toml stubs in reverse so leaf-directory configs register first
//     and win over inherited parent stubs.
//
//   - First wins only works when the default is registered after the
//     stubs, as AddDefaultHandlers is. A default registered when the server
//     is created, before any stub, uses HandleFallback instead: it loses to
//     any exact or wildcard route, whatever the registration order.
//
// Router also clears req.URL.RawPath before dispatch so percent-encoded
// slashes (%2F) match literal slashes in patterns; workspace file paths
// in tests routinely contain encoded slashes.
type Router struct {
	exact    map[string]map[string]HandlerFunc
	wildcard map[string]wildcardRoute
	fallback map[string]map[string]HandlerFunc

	// wildcardMu guards wildcard and served. served is what requests use: the wildcard routes as
	// they were on the first request after a change, and the mux matching their patterns. The mux
	// is shared by every router with the same patterns, since a ServeMux registration checks the
	// pattern against all the others and each test server registers hundreds of them. Patterns
	// that conflict panic in AddDefaultHandlers, which builds the mux; ones added later answer
	// every request with a 500 naming the conflict.
	wildcardMu sync.Mutex
	served     *servedRoutes

	// Dispatch is invoked when a route matches. vars holds the path values for
	// wildcard routes and is nil for exact routes.
	Dispatch func(w http.ResponseWriter, r *http.Request, h HandlerFunc, vars map[string]string)
	// NotFound is invoked when no route matches.
	NotFound http.HandlerFunc
}

// wildcardRoute is the handler of a wildcard pattern: handler, or raw for HandleRaw.
type wildcardRoute struct {
	handler HandlerFunc
	raw     http.HandlerFunc
}

func NewRouter() *Router {
	return &Router{
		exact:    map[string]map[string]HandlerFunc{},
		wildcard: map[string]wildcardRoute{},
		fallback: map[string]map[string]HandlerFunc{},
	}
}

// Handle registers a handler for method+path. First registration wins;
// duplicate (method, path) registrations are ignored.
func (r *Router) Handle(method, path string, handler HandlerFunc) {
	if !strings.Contains(path, "{") {
		if r.exact[path] == nil {
			r.exact[path] = map[string]HandlerFunc{}
		}
		if _, ok := r.exact[path][method]; !ok {
			r.exact[path][method] = handler
		}
		return
	}
	r.addWildcard(method+" "+path, wildcardRoute{handler: handler})
}

func (r *Router) addWildcard(pattern string, route wildcardRoute) {
	r.wildcardMu.Lock()
	defer r.wildcardMu.Unlock()
	if _, ok := r.wildcard[pattern]; ok {
		return
	}
	r.wildcard[pattern] = route
	r.served = nil
}

// HandleFallback registers a handler for an exact method+path that serves
// only requests no other registration matches, whenever that one is made.
// Unlike the first-wins rule of Handle, this lets a handler installed when
// the server is created be overridden by a test stub registered later.
func (r *Router) HandleFallback(method, path string, handler HandlerFunc) {
	if r.fallback[path] == nil {
		r.fallback[path] = map[string]HandlerFunc{}
	}
	if _, ok := r.fallback[path][method]; !ok {
		r.fallback[path][method] = handler
	}
}

// HandleRaw registers a handler with the raw ResponseWriter and Request, bypassing
// the JSON serve() pipeline, for endpoints that take over the connection (e.g. a
// websocket upgrade). First registration wins; only wildcard patterns are supported.
func (r *Router) HandleRaw(method, path string, handler http.HandlerFunc) {
	r.addWildcard(method+" "+path, wildcardRoute{raw: handler})
}

// ServeHTTP routes a request to the registered handler, falling back to
// NotFound if no route matches.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	// Force ServeMux to match against the decoded path; see the type doc.
	req.URL.RawPath = ""
	if methods, ok := r.exact[req.URL.Path]; ok {
		if h, ok := methods[req.Method]; ok {
			if r.Dispatch != nil {
				r.Dispatch(w, req, h, nil)
			}
			return
		}
	}
	served := r.servedRoutes()
	if served.err != nil {
		http.Error(w, "testserver: "+served.err.Error(), http.StatusInternalServerError)
		return
	}
	served.mux.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), servedKey{}, served)))
}

// servedRoutes are a router's wildcard routes at one point, with the mux that matches them.
type servedRoutes struct {
	router *Router
	routes map[string]wildcardRoute
	mux    *http.ServeMux
	// err is why the patterns don't make a mux, such as two that conflict.
	err error
}

func (r *Router) servedRoutes() *servedRoutes {
	r.wildcardMu.Lock()
	defer r.wildcardMu.Unlock()
	if r.served == nil {
		mux, err := sharedMux(slices.Sorted(maps.Keys(r.wildcard)))
		r.served = &servedRoutes{router: r, routes: maps.Clone(r.wildcard), mux: mux, err: err}
	}
	return r.served
}

// prepare builds the mux now, panicking as ServeMux registration does if patterns conflict, so a
// conflict shows during setup on the test's goroutine rather than as an error response.
func (r *Router) prepare() {
	if err := r.servedRoutes().err; err != nil {
		panic(err)
	}
}

// servedKey holds the servedRoutes of the request, for the handlers of a shared mux.
type servedKey struct{}

// maxSharedMuxes bounds the cache: TestAccept servers with their own stubs each have another set of
// patterns, while the default set is the one most servers have.
const maxSharedMuxes = 32

var (
	sharedMuxesMu sync.Mutex
	sharedMuxes   = map[string]*http.ServeMux{}
)

// sharedMux returns the mux for the sorted patterns. Its handlers serve a request with the
// servedRoutes in its context, so routers with the same patterns match the same way. The mux is
// built outside the lock: servers with other patterns build theirs at the same time.
func sharedMux(patterns []string) (*http.ServeMux, error) {
	key := strings.Join(patterns, "\x00")
	sharedMuxesMu.Lock()
	mux, ok := sharedMuxes[key]
	sharedMuxesMu.Unlock()
	if ok {
		return mux, nil
	}
	mux, err := buildMux(patterns)
	if err != nil {
		return nil, err
	}
	sharedMuxesMu.Lock()
	defer sharedMuxesMu.Unlock()
	if existing, ok := sharedMuxes[key]; ok {
		return existing, nil
	}
	if len(sharedMuxes) >= maxSharedMuxes {
		clear(sharedMuxes)
	}
	sharedMuxes[key] = mux
	return mux, nil
}

// buildMux returns the error of a registration that ServeMux panics on, such as a conflict.
func buildMux(patterns []string) (mux *http.ServeMux, err error) {
	defer func() {
		if p := recover(); p != nil {
			mux, err = nil, fmt.Errorf("%v", p)
		}
	}()
	mux = http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		req.Context().Value(servedKey{}).(*servedRoutes).router.serveFallback(w, req)
	})
	for _, pattern := range patterns {
		_, path, _ := strings.Cut(pattern, " ")
		names := wildcardNames(path)
		mux.HandleFunc(pattern, func(w http.ResponseWriter, req *http.Request) {
			req.Context().Value(servedKey{}).(*servedRoutes).serveWildcard(pattern, names, w, req)
		})
	}
	return mux, nil
}

func (s *servedRoutes) serveWildcard(pattern string, names []string, w http.ResponseWriter, req *http.Request) {
	r := s.router
	route := s.routes[pattern]
	if route.raw != nil {
		route.raw(w, req)
		return
	}
	vars := make(map[string]string, len(names))
	for _, name := range names {
		vars[name] = req.PathValue(name)
	}
	if r.Dispatch != nil {
		r.Dispatch(w, req, route.handler, vars)
	}
}

func (r *Router) serveFallback(w http.ResponseWriter, req *http.Request) {
	if h, ok := r.fallback[req.URL.Path][req.Method]; ok {
		if r.Dispatch != nil {
			r.Dispatch(w, req, h, nil)
		}
		return
	}
	if r.NotFound != nil {
		r.NotFound(w, req)
	}
}

// wildcardNames extracts wildcard parameter names from a path pattern,
// e.g. "/api/{id}/files/{path...}" returns ["id", "path"].
func wildcardNames(path string) []string {
	var names []string
	for part := range strings.SplitSeq(path, "/") {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			name := part[1 : len(part)-1]
			name = strings.TrimSuffix(name, "...")
			names = append(names, name)
		}
	}
	return names
}
