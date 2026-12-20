package main

import "fmt"

// The merge keeps, for every value, the place the merged value is reported at, and records the other
// places it was written at (Meta.also), as the old merge of dynamic values accumulates locations
// (libs/dyn/merge): a scalar takes the later place and keeps the earlier ones after it; an object, a
// list or a map stays at its first place and adds the later ones. The common case, a value written
// once, records nothing.

// replacedLocation is the statement that replaces a scalar's meta by the later file's. It stands
// where the plain assignment stood, which follows it and is then a no-op.
func replacedLocation(c string) string {
	return fmt.Sprintf("\t\tmm.replaced(&dm.F[%s], sm.F[%s])\n", c, c)
}

// keptLocation is the statement that gives a container field its meta after a merge: the first
// place it was written with a value stays, a null before it becomes one of the other places.
func keptLocation(c string) string {
	return fmt.Sprintf("\t\tmm.kept(&dm.F[%s], sm.F[%s])\n", c, c)
}

// mergeNull is the branch of a field the later file wrote with a null: the value stays, and the
// null is one more place of it, or the only one when nothing was written before.
func mergeNull(c string) string {
	return fmt.Sprintf(" else if sm.F[%s].Pres() == Null {\n\t\tmm.null(&dm.F[%s], sm.F[%s])\n\t}\n", c, c, c)
}

// keptEmptyList keeps a list that was written empty: appending nothing to a nil list leaves nil,
// which reads as a list that was not written.
func keptEmptyList(acc string) string {
	return fmt.Sprintf("\t\tif dst.%s == nil {\n\t\t\tdst.%s = src.%s\n\t\t}\n", acc, acc, acc)
}

// entryLocation records the later place of a map entry that two files wrote.
func entryLocation(name string) string {
	return fmt.Sprintf("\t\t\t\tif em := sm.%sMeta[k]; em != nil {\n\t\t\t\t\tmm.also(dm.%sMeta[k].Self.Pos(mm), em.Self.Pos(mm))\n\t\t\t\t}\n", name, name)
}

// keptNullEntry keeps a map entry that was written with a null and nowhere else: the entry is
// there, without a value.
func keptNullEntry(acc string) string {
	return fmt.Sprintf("\t\t\t\tif _, ok := dst.%s[k]; !ok {\n\t\t\t\t\tdst.%s[k] = nil\n\t\t\t\t}\n", acc, acc)
}
