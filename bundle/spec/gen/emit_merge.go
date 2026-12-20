package main

import (
	"fmt"
	"strings"
)

// unitPathPrefix is the path of a unit's fields relative to the config root, for merge classes.
var unitPathPrefix = map[string]string{
	"config.Root":      "",
	"config.Target":    "targets.x.",
	"config.Bundle":    "bundle.",
	"config.Workspace": "workspace.",
	"config.Sync":      "sync.",
	"config.Presets":   "presets.",
	"config.Resources": "resources.",
	"resources.Job":    "jobs.x.",
}

// fieldClass is the merge class of a list field of a unit.
func fieldClass(unitName string, f *Field) string {
	return mergeClass(unitPathPrefix[unitName] + f.JSON)
}

// keyAccess returns the Go selector of the key field of a keyed list element, from the class
// keyed(k) where k is a JSON key of the element.
func keyAccess(elem *Unit, class string) (string, error) {
	key := strings.TrimSuffix(strings.TrimPrefix(class, "keyed("), ")")
	for _, f := range elem.Fields {
		if f.JSON == key {
			if f.Kind != KString {
				return "", fmt.Errorf("key %s of %s is not a string", key, elem.Name)
			}
			return f.Access, nil
		}
	}
	return "", fmt.Errorf("key %s is not a decoded field of %s", key, elem.Name)
}

// emitMerge writes merge<Unit>: dst takes src's values where src has them, later wins (spec §4).
func (e *emitter) emitMerge(u *Unit) error {
	id := e.id(u)
	fmt.Fprintf(&e.merge, "// merge%s merges src, a later file or target, into dst (spec §4: maps per key, scalars later-wins,\n", id)
	fmt.Fprintf(&e.merge, "// lists by their merge class). Locations follow the value that is kept.\n")
	fmt.Fprintf(&e.merge, "func merge%s(mm *Meta, dst *%s, dm *%sMeta, src *%s, sm *%sMeta) {\n", id, u.GoType, id, u.GoType, id)
	for _, f := range u.Fields {
		c := e.constName(u, f)
		acc := f.Access
		switch f.Kind {
		case KString, KBool, KInt, KFloat, KAny:
			fmt.Fprintf(&e.merge, "\tif sm.F[%s].Pres() == Set {\n\t\tdst.%s = src.%s\n%s", c, acc, acc, replacedLocation(c))
			// the later value decides whether the field is sent as a zero
			if sendsWrittenZero(f) {
				fmt.Fprintf(&e.merge, "\t\tif src.%s == %s {\n\t\t\trt.AddForceSend(&dst.%s, %q)\n\t\t} else {\n\t\t\trt.RemoveForceSend(&dst.%s, %q)\n\t\t}\n",
					acc, zeroOf(f), f.ForceSend, f.Name, f.ForceSend, f.Name)
			}
			e.merge.WriteString("\t}" + mergeNull(c))
		case KObj:
			child := e.id(f.Unit)
			fmt.Fprintf(&e.merge, "\tif sm.%sMeta != nil {\n", f.Name)
			fmt.Fprintf(&e.merge, "\t\tif dm.%sMeta == nil {\n\t\t\tdm.%sMeta = &%sMeta{}\n\t\t}\n", f.Name, f.Name, child)
			if f.Ptr {
				fmt.Fprintf(&e.merge, "\t\tif dst.%s == nil {\n\t\t\tdst.%s = new(%s)\n\t\t}\n", acc, acc, valType(f))
				fmt.Fprintf(&e.merge, "\t\tmerge%s(mm, dst.%s, dm.%sMeta, src.%s, sm.%sMeta)\n", child, acc, f.Name, acc, f.Name)
			} else {
				fmt.Fprintf(&e.merge, "\t\tmerge%s(mm, &dst.%s, dm.%sMeta, &src.%s, sm.%sMeta)\n", child, acc, f.Name, acc, f.Name)
			}
			fmt.Fprintf(&e.merge, "%s\t}%s", keptLocation(c), mergeNull(c))
		case KList:
			if err := e.emitMergeList(u, f, c, acc); err != nil {
				return err
			}
		case KMap:
			if err := e.emitMergeMap(f, c, acc); err != nil {
				return err
			}
		}
	}
	e.merge.WriteString("}\n\n")
	return nil
}

func (e *emitter) emitMergeList(u *Unit, f *Field, c, acc string) error {
	class := fieldClass(u.Name, f)
	w := &e.merge
	if f.Elem.Kind != KObj {
		fmt.Fprintf(w, "\tif sm.F[%s].Pres() == Set {\n", c)
		withMeta := hasElemMetas(f)
		switch class {
		case "":
			fmt.Fprintf(w, "\t\tdst.%s = append(dst.%s, src.%s...)\n", acc, acc, acc)
			if withMeta {
				fmt.Fprintf(w, "\t\tdm.%sMeta = append(dm.%sMeta, sm.%sMeta...)\n", f.Name, f.Name, f.Name)
			}
		case "set":
			if !isScalar(f.Elem) || f.Elem.Kind == KAny {
				return fmt.Errorf("%s.%s: class set needs a list of comparable scalars", u.Name, f.JSON)
			}
			if withMeta {
				// an element already present keeps the meta of the first one
				fmt.Fprintf(w, "\t\tfor j, x := range src.%s {\n\t\t\tif !slices.Contains(dst.%s, x) {\n\t\t\t\tdst.%s = append(dst.%s, x)\n\t\t\t\tdm.%sMeta = append(dm.%sMeta, sm.%sMeta[j])\n\t\t\t}\n\t\t}\n", acc, acc, acc, acc, f.Name, f.Name, f.Name)
			} else {
				fmt.Fprintf(w, "\t\tfor _, x := range src.%s {\n\t\t\tif !slices.Contains(dst.%s, x) {\n\t\t\t\tdst.%s = append(dst.%s, x)\n\t\t\t}\n\t\t}\n", acc, acc, acc, acc)
			}
		default:
			return fmt.Errorf("%s.%s: class %s is not for a plain list", u.Name, f.JSON, class)
		}
		fmt.Fprintf(w, "%s%s\t}%s", keptEmptyList(acc), keptLocation(c), mergeNull(c))
		return nil
	}
	child := e.id(f.Elem.Unit)
	ptr := f.Elem.Ptr
	fmt.Fprintf(w, "\tif sm.F[%s].Pres() == Set {\n", c)
	switch {
	case class == "":
		fmt.Fprintf(w, "\t\tdst.%s = append(dst.%s, src.%s...)\n\t\tdm.%sMeta = append(dm.%sMeta, sm.%sMeta...)\n", acc, acc, acc, f.Name, f.Name, f.Name)
	case class == "set":
		eq, err := e.equalFor(f.Elem.Unit)
		if err != nil {
			return err
		}
		_ = eq
		fmt.Fprintf(w, "\t\tfor j := range src.%s {\n\t\t\tfound := false\n\t\t\tfor q := range dst.%s {\n", acc, acc)
		if ptr {
			fmt.Fprintf(w, "\t\t\t\tif equal%s(dst.%s[q], src.%s[j]) {\n", child, acc, acc)
		} else {
			fmt.Fprintf(w, "\t\t\t\tif equal%s(&dst.%s[q], &src.%s[j]) {\n", child, acc, acc)
		}
		fmt.Fprintf(w, "\t\t\t\t\tfound = true\n\t\t\t\t\tbreak\n\t\t\t\t}\n\t\t\t}\n")
		fmt.Fprintf(w, "\t\t\tif !found {\n\t\t\t\tdst.%s = append(dst.%s, src.%s[j])\n\t\t\t\tdm.%sMeta = append(dm.%sMeta, sm.%sMeta[j])\n\t\t\t}\n\t\t}\n", acc, acc, acc, f.Name, f.Name, f.Name)
	case strings.HasPrefix(class, "keyed("):
		key, err := keyAccess(f.Elem.Unit, class)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", u.Name, f.JSON, err)
		}
		fmt.Fprintf(w, "\t\tfor j := range src.%s {\n\t\t\tidx := -1\n\t\t\tfor q := range dst.%s {\n", acc, acc)
		fmt.Fprintf(w, "\t\t\t\tif dst.%s[q].%s == src.%s[j].%s {\n\t\t\t\t\tidx = q\n\t\t\t\t\tbreak\n\t\t\t\t}\n\t\t\t}\n", acc, key, acc, key)
		fmt.Fprintf(w, "\t\t\tif idx >= 0 {\n")
		if ptr {
			fmt.Fprintf(w, "\t\t\t\tmerge%s(mm, dst.%s[idx], &dm.%sMeta[idx], src.%s[j], &sm.%sMeta[j])\n", child, acc, f.Name, acc, f.Name)
		} else {
			fmt.Fprintf(w, "\t\t\t\tmerge%s(mm, &dst.%s[idx], &dm.%sMeta[idx], &src.%s[j], &sm.%sMeta[j])\n", child, acc, f.Name, acc, f.Name)
		}
		fmt.Fprintf(w, "\t\t\t\tmm.also(dm.%sMeta[idx].Self.Pos(mm), sm.%sMeta[j].Self.Pos(mm))\n", f.Name, f.Name)
		fmt.Fprintf(w, "\t\t\t} else {\n\t\t\t\tdst.%s = append(dst.%s, src.%s[j])\n\t\t\t\tdm.%sMeta = append(dm.%sMeta, sm.%sMeta[j])\n\t\t\t}\n\t\t}\n", acc, acc, acc, f.Name, f.Name, f.Name)
	default:
		return fmt.Errorf("%s.%s: unknown merge class %q", u.Name, f.JSON, class)
	}
	fmt.Fprintf(w, "%s%s\t}%s", keptEmptyList(acc), keptLocation(c), mergeNull(c))
	return nil
}

func (e *emitter) emitMergeMap(f *Field, c, acc string) error {
	w := &e.merge
	metaType := e.childMetaType(f)
	fmt.Fprintf(w, "\tif sm.F[%s].Pres() == Set {\n", c)
	fmt.Fprintf(w, "\t\tif dst.%s == nil {\n\t\t\tdst.%s = make(%s, len(src.%s))\n\t\t}\n", acc, acc, valType(f), acc)
	switch {
	case isScalar(f.Elem):
		fmt.Fprintf(w, "\t\tif dm.%sMeta == nil {\n\t\t\tdm.%sMeta = make(%s, len(src.%s))\n\t\t}\n", f.Name, f.Name, metaType, acc)
		fmt.Fprintf(w, "\t\tfor k, v := range src.%s {\n\t\t\tdst.%s[k] = v\n\t\t\tif was, ok := dm.%sMeta[k]; ok {\n\t\t\t\tmm.also(sm.%sMeta[k].Pos(mm), was.Pos(mm))\n\t\t\t}\n\t\t\tdm.%sMeta[k] = sm.%sMeta[k]\n\t\t}\n", acc, acc, f.Name, f.Name, f.Name, f.Name)
	case f.Elem.Kind != KObj:
		// a map of lists or maps: its entries are replaced whole, and carry no meta of their own
		fmt.Fprintf(w, "\t\tfor k, v := range src.%s {\n\t\t\tdst.%s[k] = v\n\t\t}\n", acc, acc)
	default:
		fmt.Fprintf(w, "\t\tif dm.%sMeta == nil {\n\t\t\tdm.%sMeta = make(%s, len(src.%s))\n\t\t}\n", f.Name, f.Name, metaType, acc)
		child := e.id(f.Elem.Unit)
		if f.Elem.Ptr {
			// A null entry stays, without a value (keptNullEntry). A target written with no value is a
			// target that can be selected and changes nothing: it gets an empty meta, so the rules
			// list its key.
			keep := keptNullEntry(acc)
			if f.Elem.GoType == "*config.Target" {
				keep = fmt.Sprintf("\t\t\t\tif _, ok := dst.%s[k]; !ok {\n\t\t\t\t\tdst.%s[k] = nil\n\t\t\t\t\tdm.%sMeta[k] = &%sMeta{}\n\t\t\t\t}\n", acc, acc, f.Name, child)
			}
			fmt.Fprintf(w, "\t\tfor k, sv := range src.%s {\n\t\t\tif sv == nil {\n%s\t\t\t\tcontinue\n\t\t\t}\n", acc, keep)
			fmt.Fprintf(w, "\t\t\tif dv, ok := dst.%s[k]; ok && dv != nil {\n", acc)
			fmt.Fprintf(w, "\t\t\t\tif dm.%sMeta[k] == nil {\n\t\t\t\t\tdm.%sMeta[k] = &%sMeta{}\n\t\t\t\t}\n", f.Name, f.Name, child)
			fmt.Fprintf(w, "\t\t\t\tmerge%s(mm, dv, dm.%sMeta[k], sv, sm.%sMeta[k])\n%s", child, f.Name, f.Name, entryLocation(f.Name))
			fmt.Fprintf(w, "\t\t\t} else {\n\t\t\t\tdst.%s[k] = sv\n\t\t\t\tdm.%sMeta[k] = sm.%sMeta[k]\n\t\t\t}\n\t\t}\n", acc, f.Name, f.Name)
		} else {
			// a struct value is copied out of the map, merged, and stored back
			fmt.Fprintf(w, "\t\tfor k, sv := range src.%s {\n\t\t\tif dv, ok := dst.%s[k]; ok {\n", acc, acc)
			fmt.Fprintf(w, "\t\t\t\tif dm.%sMeta[k] == nil {\n\t\t\t\t\tdm.%sMeta[k] = &%sMeta{}\n\t\t\t\t}\n", f.Name, f.Name, child)
			fmt.Fprintf(w, "\t\t\t\tmerge%s(mm, &dv, dm.%sMeta[k], &sv, sm.%sMeta[k])\n\t\t\t\tdst.%s[k] = dv\n%s", child, f.Name, f.Name, acc, entryLocation(f.Name))
			fmt.Fprintf(w, "\t\t\t} else {\n\t\t\t\tdst.%s[k] = sv\n\t\t\t\tdm.%sMeta[k] = sm.%sMeta[k]\n\t\t\t}\n\t\t}\n", acc, f.Name, f.Name)
		}
	}
	fmt.Fprintf(w, "%s\t}%s", keptLocation(c), mergeNull(c))
	return nil
}

// equalFor writes equal<Unit>, the element equality of the set class. Only flat units (scalar
// fields) can be compared this way.
func (e *emitter) equalFor(u *Unit) (string, error) {
	id := e.id(u)
	if e.eqDone[u.Name] {
		return id, nil
	}
	e.eqDone[u.Name] = true
	var conds []string
	for _, f := range u.Fields {
		if f.Kind != KString && f.Kind != KBool && f.Kind != KInt && f.Kind != KFloat || f.Ptr {
			return "", fmt.Errorf("set class needs a flat element: %s.%s is not a plain scalar", u.Name, f.JSON)
		}
		conds = append(conds, fmt.Sprintf("a.%s == b.%s", f.Access, f.Access))
	}
	if len(conds) == 0 {
		conds = []string{"true"}
	}
	fmt.Fprintf(&e.equal, "// equal%s reports whether two elements of a set list are the same.\n", id)
	fmt.Fprintf(&e.equal, "func equal%s(a, b *%s) bool {\n\treturn %s\n}\n\n", id, u.GoType, strings.Join(conds, " && "))
	return id, nil
}
