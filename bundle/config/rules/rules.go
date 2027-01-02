// Package rules computes and checks configuration values with rules: plain Go functions, each of
// which gives one field (or one derived value) from the values it reads, or checks one. A
// function's name says what kind of rule it is, and the comment after each parameter
// says what it reads; bundle/internal/rulesgen reads them and generates rules_generated.go, which
// calls the rules in the order their inputs require, one function per stage. This file holds what
// the generated code uses, and is not read for rules. README.md describes the conventions.
package rules

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// placeAt gives the diagnostics of a check on path p the path and the locations they don't set:
// the path is p, the locations are those of the paths (a check of several entries names them
// all). A diagnostic that sets locations and no path keeps no path.
func placeAt(r *config.Root, p *structpath.PathNode, diags diag.Diagnostics) diag.Diagnostics {
	for i := range diags {
		if len(diags[i].Paths) == 0 && len(diags[i].Locations) == 0 {
			diags[i].Paths = []*structpath.PathNode{p}
		}
		if len(diags[i].Locations) == 0 {
			for _, path := range diags[i].Paths {
				diags[i].Locations = append(diags[i].Locations, r.GetLocationsOf(path)...)
			}
		}
	}
	return diags
}

// placeAtExact is placeAt with the locations of the first path itself: none when no file wrote
// it, rather than those of the nearest field above it that has some.
func placeAtExact(r *config.Root, p *structpath.PathNode, diags diag.Diagnostics) diag.Diagnostics {
	for i := range diags {
		if len(diags[i].Paths) == 0 && len(diags[i].Locations) == 0 {
			diags[i].Paths = []*structpath.PathNode{p}
		}
		if len(diags[i].Locations) == 0 {
			diags[i].Locations = r.GetLocationsOfExact(diags[i].Paths[0])
		}
	}
	return diags
}

// located gives the diagnostics of a rule that name a path and no location the locations of that
// path.
// placeAtEffective is placeAt with only the location of the value in effect: an override's, not
// also that of the definition it overrides.
func placeAtEffective(r *config.Root, p *structpath.PathNode, diags diag.Diagnostics) diag.Diagnostics {
	for i := range diags {
		if len(diags[i].Paths) == 0 && len(diags[i].Locations) == 0 {
			diags[i].Paths = []*structpath.PathNode{p}
		}
		if len(diags[i].Locations) == 0 {
			diags[i].Locations = []diag.Location{r.GetLocationOf(diags[i].Paths[0])}
		}
	}
	return diags
}

// sortDiagnostics orders the diagnostics of a stage by the path they are placed at, and puts those
// at no path last, keeping the order of those at the same path, or at none. The rules of a stage run over the entries of a map
// in any order, so without it the order of the diagnostics would change from run to run.
func sortDiagnostics(diags diag.Diagnostics) {
	if len(diags) < 2 {
		return
	}
	type keyed struct {
		key string
		d   diag.Diagnostic
	}
	all := make([]keyed, len(diags))
	for i, d := range diags {
		all[i].d = d
		if len(d.Paths) > 0 && d.Paths[0] != nil {
			all[i].key = d.Paths[0].String()
		}
	}
	slices.SortStableFunc(all, func(a, b keyed) int {
		switch {
		case a.key == "" && b.key != "":
			return 1
		case a.key != "" && b.key == "":
			return -1
		}
		return cmp.Compare(a.key, b.key)
	})
	for i := range all {
		diags[i] = all[i].d
	}
}

func located(r *config.Root, diags diag.Diagnostics) diag.Diagnostics {
	for i := range diags {
		if len(diags[i].Paths) > 0 && len(diags[i].Locations) == 0 {
			for _, p := range diags[i].Paths {
				diags[i].Locations = append(diags[i].Locations, r.GetLocationsOf(p)...)
			}
		}
	}
	return diags
}

// source is an argument of an effect: a value known when the effect is declared, or another
// effect.
type source[T any] interface {
	start()
	get() (T, error)
}

type value[T any] struct{ v T }

func (value[T]) start() {}

func (v value[T]) get() (T, error) { return v.v, nil }

func val[T any](v T) value[T] { return value[T]{v} }

// mergeByKey merges the elements of the list at path that have the same key (see
// [config.Root.MergeElementsByKey]), unless that changes nothing: the list is not a reference, and
// the keys of its elements (key) are set, distinct and, when sorted, in order. The merge reads the
// whole configuration, so it is skipped when it would not change it.
func mergeByKey[T any](r *config.Root, path *structpath.PathNode, elems []T, key func(T) string, keyField string, keyFn func(structvar.View) string, sorted bool) error {
	if !needsMerge(elems, key, sorted) && !r.IsReferenceAt(path) {
		return nil
	}
	return r.MergeElementsByKey(path, keyField, keyFn, sorted)
}

// needsMerge reports whether the keys of elems are not all set and distinct or, with sorted, not
// in increasing order.
func needsMerge[T any](elems []T, key func(T) string, sorted bool) bool {
	if sorted {
		prev := ""
		for _, e := range elems {
			k := key(e)
			if k == "" || k <= prev {
				return true
			}
			prev = k
		}
		return false
	}
	if len(elems) <= 16 {
		for i, e := range elems {
			k := key(e)
			if k == "" {
				return true
			}
			for _, o := range elems[:i] {
				if key(o) == k {
					return true
				}
			}
		}
		return false
	}
	seen := make(map[string]struct{}, len(elems))
	for _, e := range elems {
		k := key(e)
		if _, dup := seen[k]; dup || k == "" {
			return true
		}
		seen[k] = struct{}{}
	}
	return false
}

// stringKey is the key of a list element: its field, a string (absent is the empty string).
func stringKey(field string) func(structvar.View) string {
	return func(v structvar.View) string {
		switch v.Kind() {
		case structvar.KindInvalid, structvar.KindNil:
			return ""
		case structvar.KindString:
			s, _ := v.AsString()
			return s
		default:
			panic(field + " must be a string")
		}
	}
}

// lowercaseKey is a key compared in lowercase; an absent one is "default" (a pipeline cluster's
// label).
func lowercaseKey(v structvar.View) string {
	switch v.Kind() {
	case structvar.KindInvalid, structvar.KindNil:
		return "default"
	case structvar.KindString:
		s, _ := v.AsString()
		return strings.ToLower(s)
	default:
		panic("label must be a string")
	}
}

// lowercaseOnly is a key that merging leaves as it is: one that is lowercase already.
func lowercaseOnly(key string) string {
	if key != strings.ToLower(key) {
		return ""
	}
	return key
}

// forceSend records in fields (an SDK struct's ForceSendFields) whether the field name is set, so
// that a zero it holds is sent or not.
func forceSend(fields *[]string, name string, set bool) {
	i := slices.Index(*fields, name)
	switch {
	case set && i < 0:
		*fields = append(*fields, name)
	case !set && i >= 0:
		*fields = slices.Delete(*fields, i, i+1)
	}
}

// isWritten reports whether the user wrote the value at path (a rule's `written` parameter).
func isWritten(r *config.Root, path *structpath.PathNode) bool {
	return r.IsWrittenAt(path)
}

// deref is the value a pointer points to, the zero value for nil: a *T field read into a T.
func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// effects are the effects a generated function started; it waits for them before it returns, so
// that none runs on after the bundle moves on.
type effects struct {
	mu      sync.Mutex
	started []chan struct{}
}

func (g *effects) add(done chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.started = append(g.started, done)
}

func (g *effects) wait() {
	g.mu.Lock()
	started := slices.Clone(g.started)
	g.mu.Unlock()
	for _, done := range started {
		<-done
	}
}

// effect is a value that takes I/O to get. It runs once, from its first start: in the background,
// or, when sync, right there on the caller's goroutine (for an effect that reads the configuration
// the rules write). Its arguments that are effects start with it.
type effect[T any] struct {
	group *effects
	sync  bool
	args  []interface{ start() }
	run   func() (T, error)
	once  func()
	done  chan struct{}
	v     T
	err   error
}

func (e *effect[T]) begin() {
	for _, a := range e.args {
		a.start()
	}
	if e.sync {
		e.v, e.err = e.run()
		close(e.done)
		return
	}
	e.group.add(e.done)
	go func() {
		defer close(e.done)
		e.v, e.err = e.run()
	}()
}

func (e *effect[T]) start() {
	e.once()
}

func (e *effect[T]) get() (T, error) {
	e.start()
	<-e.done
	return e.v, e.err
}

func newEffect[T any](g *effects, onCaller bool, args []interface{ start() }, run func() (T, error)) *effect[T] {
	e := &effect[T]{group: g, sync: onCaller, args: args, run: run, done: make(chan struct{})}
	e.once = sync.OnceFunc(e.begin)
	return e
}

func effect2[A, B, T any](g *effects, onCaller bool, fn func(A, B) (T, error), a source[A], b source[B]) *effect[T] {
	return newEffect(g, onCaller, []interface{ start() }{a, b}, func() (T, error) {
		av, err := a.get()
		if err != nil {
			var zero T
			return zero, err
		}
		bv, err := b.get()
		if err != nil {
			var zero T
			return zero, err
		}
		return fn(av, bv)
	})
}

func effect3[A, B, C, T any](g *effects, onCaller bool, fn func(A, B, C) (T, error), a source[A], b source[B], c source[C]) *effect[T] {
	return newEffect(g, onCaller, []interface{ start() }{a, b, c}, func() (T, error) {
		av, err := a.get()
		if err != nil {
			var zero T
			return zero, err
		}
		bv, err := b.get()
		if err != nil {
			var zero T
			return zero, err
		}
		cv, err := c.get()
		if err != nil {
			var zero T
			return zero, err
		}
		return fn(av, bv, cv)
	})
}
