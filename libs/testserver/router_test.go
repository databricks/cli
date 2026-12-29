package testserver_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
)

type capture struct {
	handler  string
	vars     map[string]string
	notFound bool
}

func newRouter(t *testing.T) (*testserver.Router, *capture) {
	t.Helper()
	c := &capture{}
	r := testserver.NewRouter()
	r.Dispatch = func(w http.ResponseWriter, req *http.Request, h testserver.HandlerFunc, vars map[string]string) {
		c.vars = vars
		c.handler = h(testserver.Request{}).(string)
	}
	r.NotFound = func(w http.ResponseWriter, req *http.Request) {
		c.notFound = true
	}
	return r, c
}

func handlerNamed(name string) testserver.HandlerFunc {
	return func(req testserver.Request) any { return name }
}

func TestRouterExactMatch(t *testing.T) {
	r, c := newRouter(t)
	r.Handle("GET", "/foo", handlerNamed("foo-get"))

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/foo", nil))
	assert.Equal(t, "foo-get", c.handler)
	assert.Nil(t, c.vars)
}

func TestRouterWildcardMatch(t *testing.T) {
	r, c := newRouter(t)
	r.Handle("GET", "/items/{id}", handlerNamed("item-get"))

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/items/42", nil))
	assert.Equal(t, "item-get", c.handler)
	assert.Equal(t, map[string]string{"id": "42"}, c.vars)
}

func TestRouterCatchAllWildcard(t *testing.T) {
	r, c := newRouter(t)
	r.Handle("GET", "/files/{path...}", handlerNamed("files-get"))

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/files/a/b/c", nil))
	assert.Equal(t, "files-get", c.handler)
	assert.Equal(t, map[string]string{"path": "a/b/c"}, c.vars)
}

func TestRouterMultipleWildcards(t *testing.T) {
	r, c := newRouter(t)
	r.Handle("GET", "/items/{id}/files/{path...}", handlerNamed("nested"))

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/items/42/files/a/b", nil))
	assert.Equal(t, "nested", c.handler)
	assert.Equal(t, map[string]string{"id": "42", "path": "a/b"}, c.vars)
}

func TestRouterExactBeforeWildcard(t *testing.T) {
	r, c := newRouter(t)
	r.Handle("GET", "/foo", handlerNamed("exact"))
	r.Handle("HEAD", "/{path...}", handlerNamed("wildcard-head"))

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/foo", nil))
	assert.Equal(t, "exact", c.handler)

	c.handler = ""
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodHead, "/foo", nil))
	assert.Equal(t, "wildcard-head", c.handler)
}

func TestRouterFirstRegistrationWins(t *testing.T) {
	t.Run("exact", func(t *testing.T) {
		r, c := newRouter(t)
		r.Handle("GET", "/foo", handlerNamed("first"))
		r.Handle("GET", "/foo", handlerNamed("second"))

		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/foo", nil))
		assert.Equal(t, "first", c.handler)
	})

	t.Run("wildcard", func(t *testing.T) {
		r, c := newRouter(t)
		r.Handle("GET", "/items/{id}", handlerNamed("first"))
		r.Handle("GET", "/items/{id}", handlerNamed("second"))

		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/items/42", nil))
		assert.Equal(t, "first", c.handler)
	})
}

func TestRouterFallback(t *testing.T) {
	t.Run("served when nothing else matches", func(t *testing.T) {
		r, c := newRouter(t)
		r.HandleFallback("GET", "/foo", handlerNamed("fallback"))

		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/foo", nil))
		assert.Equal(t, "fallback", c.handler)
	})

	t.Run("exact registered later wins", func(t *testing.T) {
		r, c := newRouter(t)
		r.HandleFallback("GET", "/foo", handlerNamed("fallback"))
		r.Handle("GET", "/foo", handlerNamed("exact"))

		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/foo", nil))
		assert.Equal(t, "exact", c.handler)
	})

	t.Run("wildcard registered later wins", func(t *testing.T) {
		r, c := newRouter(t)
		r.HandleFallback("GET", "/items/42", handlerNamed("fallback"))
		r.Handle("GET", "/items/{id}", handlerNamed("wildcard"))

		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/items/42", nil))
		assert.Equal(t, "wildcard", c.handler)
	})

	t.Run("other methods are not found", func(t *testing.T) {
		r, c := newRouter(t)
		r.HandleFallback("GET", "/foo", handlerNamed("fallback"))

		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/foo", nil))
		assert.True(t, c.notFound)
	})
}

func TestRouterNotFound(t *testing.T) {
	r, c := newRouter(t)
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/missing", nil))
	assert.True(t, c.notFound)
}

func TestRouterMethodNotAllowed(t *testing.T) {
	t.Run("exact", func(t *testing.T) {
		r, c := newRouter(t)
		r.Handle("GET", "/foo", handlerNamed("foo-get"))
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/foo", nil))
		assert.True(t, c.notFound, "wrong method on exact path should hit NotFound")
		assert.Empty(t, c.handler)
	})

	t.Run("wildcard", func(t *testing.T) {
		r, c := newRouter(t)
		r.Handle("GET", "/items/{id}", handlerNamed("item-get"))
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/items/42", nil))
		assert.True(t, c.notFound, "wrong method on wildcard path should hit NotFound")
		assert.Empty(t, c.handler)
	})
}

func TestRouterPercentEncodedSlash(t *testing.T) {
	r, c := newRouter(t)
	r.Handle("GET", "/files/{path...}", handlerNamed("files-get"))

	req := httptest.NewRequest(http.MethodGet, "/files/a%2Fb%2Fc", nil)
	r.ServeHTTP(httptest.NewRecorder(), req)
	assert.Equal(t, "files-get", c.handler)
	assert.Equal(t, "a/b/c", c.vars["path"])
}

// TestRouterSharedPatterns checks that routers with the same wildcard patterns, which share one
// mux, each serve with their own handlers.
func TestRouterSharedPatterns(t *testing.T) {
	r1, c1 := newRouter(t)
	r2, c2 := newRouter(t)
	r1.Handle("GET", "/shared/{id}", handlerNamed("one"))
	r2.Handle("GET", "/shared/{id}", handlerNamed("two"))
	r1.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/shared/1", nil))
	r2.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/shared/2", nil))
	assert.Equal(t, "one", c1.handler)
	assert.Equal(t, map[string]string{"id": "1"}, c1.vars)
	assert.Equal(t, "two", c2.handler)
	assert.Equal(t, map[string]string{"id": "2"}, c2.vars)
}

// TestRouterHandleAfterServe checks that a wildcard registered after the router served a request
// is matched.
func TestRouterHandleAfterServe(t *testing.T) {
	r, c := newRouter(t)
	r.Handle("GET", "/first/{id}", handlerNamed("first"))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/later/1", nil))
	assert.True(t, c.notFound)
	r.Handle("GET", "/later/{id}", handlerNamed("later"))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/later/1", nil))
	assert.Equal(t, "later", c.handler)
}

// TestRouterHandleRaw checks that a raw wildcard handler gets the request with its path values.
func TestRouterHandleRaw(t *testing.T) {
	r, _ := newRouter(t)
	var got string
	r.HandleRaw("GET", "/raw/{id}", func(w http.ResponseWriter, req *http.Request) {
		got = req.PathValue("id")
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/raw/7", nil))
	assert.Equal(t, "7", got)
}

// TestRouterHandleWhileServing registers wildcards while requests are served, for -race.
func TestRouterHandleWhileServing(t *testing.T) {
	r := testserver.NewRouter()
	r.Dispatch = func(w http.ResponseWriter, req *http.Request, h testserver.HandlerFunc, vars map[string]string) {}
	r.Handle("GET", "/items/{id}", handlerNamed("item"))
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 50 {
				r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/items/1", nil))
				if i == 0 {
					r.Handle("GET", fmt.Sprintf("/more/%d/{id}", j), handlerNamed("more"))
				}
			}
		})
	}
	wg.Wait()
}

// TestRouterConflictingPatterns checks that patterns that can't share a mux answer every request
// with a 500 naming the conflict, instead of a panic the server would swallow.
func TestRouterConflictingPatterns(t *testing.T) {
	r, c := newRouter(t)
	r.Handle("GET", "/conflict/{id}", handlerNamed("id"))
	r.Handle("GET", "/conflict/{name}", handlerNamed("name"))
	for range 2 {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/conflict/1", nil))
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Contains(t, w.Body.String(), "/conflict/{name}")
		assert.Empty(t, c.handler)
	}
}

// TestDefaultHandlersConflictPanics checks that a stub that conflicts with a default route fails
// when the defaults are added, as ServeMux registration did.
func TestDefaultHandlersConflictPanics(t *testing.T) {
	s := testserver.NewInMemory(t)
	s.Handle("GET", "/api/2.0/postgres/{other}", func(req testserver.Request) any { return nil })
	assert.Panics(t, func() { testserver.AddDefaultHandlers(s) })
}

// BenchmarkNewDefaultServer measures what each fake server costs before it answers its first
// wildcard request: the invariant crash suites build one per cut.
func BenchmarkNewDefaultServer(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		s := testserver.NewInMemory(b)
		testserver.AddDefaultHandlers(s)
		req := httptest.NewRequest(http.MethodPost, "/api/2.0/workspace-files/import-file/x", nil)
		req.Header.Set("Authorization", "Bearer "+testserver.UserNameTokenPrefix+"bench")
		s.ServeHTTP(httptest.NewRecorder(), req)
	}
}
