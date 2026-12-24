package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// pairSink writes one pair of a pair stream: k is the key and v the value, both compiled in the
// scope the stream's loops bind.
type pairSink func(k, v val) (string, error)

// pairStream compiles the statements that visit every pair of a stream expression, in order. A stream
// is absent or [] (no pairs), a pair [k, v] or a record {key: k, value: v}, to_map of a stream, a ternary
// of two streams, a function of the FUNCTIONS section whose body is a stream, and keys(P).map(v, stream)
// over the keys of a map. This is how a fill over a computed map (cloud_tags, tag_list) is written: each
// pair is visited in the order the spec gives it, which is the order Go's loops visit the tags.
func (c *compiler) pairStream(e dspec.Expr, sc *scope, sink pairSink) (string, error) {
	switch x := e.(type) {
	case *dspec.Lit:
		if x.Kind == dspec.LitAbsent {
			return "", nil
		}
	case *dspec.ListLit:
		if len(x.Elems) == 0 {
			return "", nil
		}
		if len(x.Elems) != 2 {
			return "", errors.New("a pair is [key, value]")
		}
		return c.pairOf(x.Elems[0], x.Elems[1], sc, sink)
	case *dspec.MapLit:
		ki, vi := -1, -1
		for i, k := range x.Keys {
			switch k {
			case "key":
				ki = i
			case "value":
				vi = i
			}
		}
		if len(x.Keys) != 2 || ki < 0 || vi < 0 {
			return "", errors.New("a record in a pair stream is {key: k, value: v}")
		}
		return c.pairOf(x.Vals[ki], x.Vals[vi], sc, sink)
	case *dspec.Ternary:
		cond, err := c.eval(x.C, sc)
		if err != nil {
			return "", err
		}
		a, err := c.pairStream(x.T, sc, sink)
		if err != nil {
			return "", err
		}
		b, err := c.pairStream(x.F, sc, sink)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("if %s {\n%s} else {\n%s}\n", c.truthy(cond), indent(a), indent(b)), nil
	case *dspec.Call:
		if x.Name == "to_map" && len(x.Args) == 1 {
			return c.pairStream(x.Args[0], sc, sink)
		}
		if d, ok := c.funcs[x.Name]; ok {
			if len(x.Args) != len(d.Params) {
				return "", fmt.Errorf("%s takes %d arguments", x.Name, len(d.Params))
			}
			body, err := dspec.ParseExpr(d.Expr, c.known)
			if err != nil {
				return "", fmt.Errorf("function %s: %w", x.Name, err)
			}
			vars := map[string]val{}
			maps.Copy(vars, sc.vars)
			for i, p := range d.Params {
				a, err := c.eval(x.Args[i], sc)
				if err != nil {
					return "", err
				}
				vars[p] = a
			}
			inner := *sc
			inner.vars = vars
			return c.pairStream(body, &inner, sink)
		}
	case *dspec.Macro:
		if x.Name != "map" {
			break
		}
		// the list is a list of strings: keys(P), or a filter or map over one (the keys of a map)
		keys, err := c.eval(x.X, sc)
		if err != nil {
			return "", err
		}
		if keys.ty != "[]string" || keys.path != nil {
			return "", errors.New("map in a pair stream is over a list of strings")
		}
		kv := fmt.Sprintf("kv%d", c.nextID)
		c.nextID++
		vars := map[string]val{}
		maps.Copy(vars, sc.vars)
		vars[x.Var] = val{opt: "rt.Some(" + kv + ")", ty: "string"}
		inner := *sc
		inner.vars = vars
		inner.locals = append(slices.Clone(sc.locals), kv+" string")
		body, err := c.pairStream(x.Body, &inner, sink)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("for _, %s := range %s.V {\n\t_ = %s\n%s}\n", kv, keys.opt, kv, indent(body)), nil
	}
	return "", fmt.Errorf("not a stream of pairs: %T", e)
}

// isMergeInto reports whether a rewrite writes pairs into its own map: merge(., stream), or a ternary of
// such merges and of `.` (the value unchanged). Go's loops over tags set entries in place (apply_presets.go).
func isMergeInto(e dspec.Expr) bool {
	switch x := e.(type) {
	case dspec.This:
		return true
	case *dspec.Call:
		if x.Name != "merge" || len(x.Args) != 2 {
			return false
		}
		_, ok := x.Args[0].(dspec.This)
		return ok
	case *dspec.Ternary:
		return isMergeInto(x.T) && isMergeInto(x.F)
	}
	return false
}

// mergeStmts compiles a rewrite that is isMergeInto: each pair of the merged stream overwrites its entry
// of the map at the rule's path (the map is created when the first pair is written).
func (c *compiler) mergeStmts(e dspec.Expr, sc *scope) (string, error) {
	switch x := e.(type) {
	case dspec.This:
		return "", nil
	case *dspec.Call:
		sink, err := c.scalarMapSetSink(sc)
		if err != nil {
			return "", err
		}
		return c.pairStream(x.Args[1], sc, sink)
	case *dspec.Ternary:
		cond, err := c.eval(x.C, sc)
		if err != nil {
			return "", err
		}
		a, err := c.mergeStmts(x.T, sc)
		if err != nil {
			return "", err
		}
		b, err := c.mergeStmts(x.F, sc)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("if %s {\n%s} else {\n%s}\n", c.truthy(cond), indent(a), indent(b)), nil
	}
	return "", fmt.Errorf("not a merge into the map: %T", e)
}

// scalarMapSetSink writes each pair into the map of scalars at the rule's path, overwriting an entry.
func (c *compiler) scalarMapSetSink(sc *scope) (pairSink, error) {
	p := sc.this.path
	sm, err := c.scalarMapOf(p)
	if err != nil {
		return nil, err
	}
	args := strings.Join(p.keyArgs(), ", ")
	sep := ""
	if args != "" {
		sep = ", "
	}
	return func(k, v val) (string, error) {
		return fmt.Sprintf("if kk := %s; kk.Ok {\n\ts.%s(%s%skk, %s)\n}\n", c.opt(k), sm.set, args, sep, c.opt(v)), nil
	}, nil
}

// pairOf compiles one pair: its key and value expressions in the scope, then the sink.
func (c *compiler) pairOf(ke, ve dspec.Expr, sc *scope, sink pairSink) (string, error) {
	k, err := c.eval(ke, sc)
	if err != nil {
		return "", err
	}
	v, err := c.eval(ve, sc)
	if err != nil {
		return "", err
	}
	return sink(k, v)
}

// scalarMapSink writes the pairs of a stream into the map of scalars at the rule's path, the way Go's
// `if _, ok := m[k]; !ok { m[k] = v }` does: a key already present keeps its value, and the first of
// two pairs with one key wins.
func (c *compiler) scalarMapSink(sc *scope) (pairSink, error) {
	p := sc.this.path
	sm, err := c.scalarMapOf(p)
	if err != nil {
		return nil, err
	}
	args := strings.Join(p.keyArgs(), ", ")
	sep := ""
	if args != "" {
		sep = ", "
	}
	return func(k, v val) (string, error) {
		return fmt.Sprintf("if kk := %s; kk.Ok && !s.%s(%s%skk) {\n\ts.%s(%s%skk, %s)\n}\n",
			c.opt(k), sm.has, args, sep, sm.set, args, sep, c.opt(v)), nil
	}, nil
}
