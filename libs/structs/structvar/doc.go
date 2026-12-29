// Package structvar holds configuration as a typed value with the two things a typed
// value cannot hold: the references (${...}) in fields that cannot hold a string, and the
// source locations of the values.
//
// Both are kept next to the value, keyed by position: [StructVar.Refs] by path string
// (tasks[0].timeout_seconds) and [StructVar.Locations] as a tree with one node per map
// key and sequence index. Under [View.Written], a location also decides whether a zero
// value counts as written: a zero that ForceSendFields cannot record is present only if
// it has one.
//
// So code that changes the value must keep both in step:
//   - Write through [StructVar.Set], [StructVar.Assign], [StructVar.Delete],
//     [StructVar.SetReference] or [StructVar.Merge], which update them. Append to a
//     sequence with Set at the index one past its end, which keeps a location slot for
//     the new element; a direct append leaves the sequence a slot short.
//   - After changing the value directly, record what moved: [StructVar.UpdateSequence]
//     after reordering, merging, splitting or dropping sequence elements,
//     [StructVar.MoveMetadata] or [StructVar.CopyMetadataAt] after moving or copying a
//     value within it, and [StructVar.CopyMetadata] after copying one from another
//     StructVar.
//
// A direct change that skips this leaves references and locations at the old positions:
// a reference lands in another element's field, and a written zero can appear or vanish.
package structvar
