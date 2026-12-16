package configsync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
	"go.yaml.in/yaml/v4"
)

// Write-back has to turn a position in the merged configuration into a position in a
// file, and the two do not correspond. That translation is what this file does.
//
// A sequence field of a resource may be defined in two physical regions: the top-level
// resources.<type>.<name>.<field> block and the targets.<target>.resources... override
// block, either of which may live in its own included file. Loading concatenates those
// regions into one sequence and sorts keyed ones by key, so a merged index addresses no
// single region. Crossing the two index spaces silently addresses a different element.
//
// Two questions have to be answered, in order:
//
//   - Which block receives the change? Its locations say where it was defined, and an
//     element assembled from two blocks has a part in each.
//   - Which position inside that block? Not just the block-local index, but the index the
//     sequence will have by the time this change is applied, since earlier changes in the
//     same run may already have moved it.
//
// Both apply equally to keyed and positional sequences; those differ only in how
// resolveSelectors arrives at a merged position.

// A block is (kind, file), because both kinds may occur in one file and one target's
// override may span several files, so neither identifies a block alone.
type sourceBlock struct {
	// override is false for the top-level block and true for the selected target's
	// override block.
	override bool
	file     string
}

// scopeKey identifies this block for index bookkeeping, so operations on one block
// cannot shift positions recorded for another.
func (b sourceBlock) scopeKey() string {
	if b.override {
		return "override\x00" + b.file + "\x00"
	}
	return "toplevel\x00" + b.file + "\x00"
}

// blockResolver answers which physical block a merged value came from, by location:
// merging accumulates them (libs/dyn/merge), so a value assembled from two blocks
// reports a location in each. Selecting a target folds its overrides into resources and
// drops the targets subtree, so the blocks are recovered by parsing the files again.
type blockResolver struct {
	// blocks holds one parsed file per contributing file, keyed by block, so a
	// path relative to a block can be looked up inside it.
	blocks map[sourceBlock]dyn.Value
	// sources holds each parsed file's YAML, which still tells a written key from one
	// inherited through a merge key.
	sources    map[string][]byte
	target     string
	byLocation map[diag.Location]sourceBlock
}

// newBlockResolver builds the location -> block mapping for the bundle's resources,
// returning nil when the source cannot be re-read so callers keep their existing
// single-block behavior.
//
// The contributing files are parsed directly rather than reloaded through the mutator
// pipeline, which would run the bundle's preinit script a second time.
func newBlockResolver(ctx context.Context, b *bundle.Bundle) *blockResolver {
	root := b.Config.Value()
	if !root.IsValid() {
		return nil
	}

	r := &blockResolver{
		blocks:     make(map[sourceBlock]dyn.Value),
		sources:    make(map[string][]byte),
		target:     b.Config.Bundle.Target,
		byLocation: make(map[diag.Location]sourceBlock),
	}

	sourceFiles := slices.Sorted(maps.Keys(referencedFiles(root)))
	for _, file := range sourceFiles {
		contents, err := os.ReadFile(file)
		if err != nil {
			log.Debugf(ctx, "config-remote-sync: cannot read %s, treating its sequences as unsplit: %v", file, err)
			continue
		}
		parsed, diags := config.LoadFromBytes(file, contents)
		if diags.HasError() {
			log.Debugf(ctx, "config-remote-sync: cannot parse %s, treating its sequences as unsplit: %v", file, diags.Error())
			continue
		}
		r.sources[file] = contents
		r.registerBlock(parsed.Value(), sourceBlock{file: file})
		if r.target != "" {
			r.registerBlock(parsed.Value(), sourceBlock{override: true, file: file})
		}
	}

	if len(r.byLocation) == 0 {
		return nil
	}
	return r
}

func referencedFiles(root dyn.Value) map[string]struct{} {
	files := map[string]struct{}{}
	_ = dyn.WalkReadOnly(root, func(_ dyn.Path, v dyn.Value) error {
		for _, location := range v.Locations() {
			if location.File != "" {
				files[location.File] = struct{}{}
			}
		}
		return nil
	})
	return files
}

// registerBlock records that block exists and maps every location under its
// resources subtree back to it, so a merged value can later be traced to the
// region it was written in. Does nothing when the file has no such region, which
// is why r.blocks doubles as the set of blocks that exist.
func (r *blockResolver) registerBlock(parsed dyn.Value, block sourceBlock) {
	subtree, err := dyn.GetByPath(parsed, r.regionPath(block, dyn.NewPath(dyn.Key("resources"))))
	if err != nil {
		return
	}

	// Keep the parsed file: resolving a path inside this block needs the tree it
	// came from, and the entry also marks the block as present for sortedBlocks.
	r.blocks[block] = parsed
	_ = dyn.WalkReadOnly(subtree, func(_ dyn.Path, v dyn.Value) error {
		for _, location := range v.Locations() {
			// A file only carries locations of its own, so a location seen here
			// belongs to this block. First writer wins: an outer node accumulates
			// its children's locations, but the innermost node that owns a location
			// is the one walked last.
			if location.File != block.file {
				continue
			}
			if _, ok := r.byLocation[location]; !ok {
				r.byLocation[location] = block
			}
		}
		return nil
	})
}

// regionPath prefixes a resources-relative path with the region it belongs to.
func (r *blockResolver) regionPath(block sourceBlock, path dyn.Path) dyn.Path {
	if !block.override {
		return path
	}
	return append(dyn.NewPath(dyn.Key("targets"), dyn.Key(r.target)), path...)
}

// candidatePath renders a resolved path the way the patch layer addresses it,
// which for an override block includes the targets.<target> prefix.
//
// The prefix is built as path nodes rather than concatenated as text: a target name
// may contain a dot ("dev.eu" is a legal name), and the result is parsed back into
// segments, so text would split one name into two keys and address the wrong node.
func (r *blockResolver) candidatePath(block sourceBlock, path *structpath.PatternNode) string {
	if !block.override {
		return path.String()
	}
	return targetPrefixedPath(r.target, path)
}

// targetPrefixedPath prefixes path with targets.<target>, quoting the target name
// where necessary so the result parses back into the same segments.
func targetPrefixedPath(target string, path *structpath.PatternNode) string {
	prefixed := structpath.NewPatternStringKey(nil, "targets")
	prefixed = structpath.NewPatternStringKey(prefixed, target)
	for _, node := range path.AsSlice() {
		if key, ok := node.StringKey(); ok {
			prefixed = structpath.NewPatternStringKey(prefixed, key)
		} else if index, ok := node.Index(); ok {
			prefixed = structpath.NewPatternIndex(prefixed, index)
		} else {
			prefixed = structpath.NewPatternBracketStar(prefixed)
		}
	}
	return prefixed.String()
}

// sortedBlocks orders top-level blocks first, so a choice between blocks never depends
// on map iteration order.
func (r *blockResolver) sortedBlocks() []sourceBlock {
	blocks := slices.Collect(maps.Keys(r.blocks))
	slices.SortFunc(blocks, compareBlocks)
	return blocks
}

func compareBlocks(a, b sourceBlock) int {
	if a.override != b.override {
		if !a.override {
			return -1
		}
		return 1
	}
	return cmp.Compare(a.file, b.file)
}

// blocksOf returns the distinct blocks that contributed to value, sorted with the
// top-level block first. More than one result means the value is assembled from
// several regions and has no single source location.
func (r *blockResolver) blocksOf(value dyn.Value) []sourceBlock {
	var blocks []sourceBlock
	for _, location := range value.Locations() {
		block, ok := r.byLocation[location]
		if !ok {
			continue
		}
		if !slices.Contains(blocks, block) {
			blocks = append(blocks, block)
		}
	}
	// Total order, so declaringBlock's choice never depends on how locations
	// happened to accumulate.
	slices.SortFunc(blocks, compareBlocks)
	return blocks
}

// winningBlock returns the block whose definition the merged value took.
//
// Locations accumulate in merge order, so the first one that maps to a block is the
// winner and writing any other copy would leave the effective value unchanged. Load
// order is the only thing that distinguishes two blocks in the same scope.
func (r *blockResolver) winningBlock(value dyn.Value) (sourceBlock, bool) {
	for _, location := range value.Locations() {
		if block, ok := r.byLocation[location]; ok {
			return block, true
		}
	}
	return sourceBlock{}, false
}

// locates reports whether a block defines value, as winningBlock finds it.
func (r *blockResolver) locates(value dyn.Value) bool {
	_, ok := r.winningBlock(value)
	return ok
}

// overrideSupplies reports whether the selected target's override, in any file, defines
// the field change addresses, merge keys included. That definition wins the target merge,
// so writing the field at the top level would leave its value unchanged.
func (r *blockResolver) overrideSupplies(change resolvedChange) bool {
	for block, parsed := range r.blocks {
		if !block.override {
			continue
		}
		path, err := r.pathWithinBlock(block, change)
		if err != nil {
			continue
		}
		if _, ok := preResolvedValueAt(parsed, r.candidatePath(block, path)); ok {
			return true
		}
	}
	return false
}

// replacesKey reports whether change routes to one block that writes the key it
// addresses, so it can be written there as a replace.
func (r *blockResolver) replacesKey(change resolvedChange) bool {
	destinations, err := routeChange(r, change, false)
	if err != nil || len(destinations) != 1 || destinations[0].block == nil {
		return false
	}
	return r.writesKey(*destinations[0].block, destinations[0].path)
}

// addReachesWinner reports whether add, for a field the file declares that replace
// could not replace, lands in the block whose definition wins while neither writes the
// key itself: the key is inherited through a merge key there, and adding it is what
// main does. Anywhere else the add would fail on the key or write a copy that does not
// win.
func (r *blockResolver) addReachesWinner(add, replace resolvedChange, resourceFile string) bool {
	adds, wins := r.candidates(add, resourceFile), r.candidates(replace, resourceFile)
	if len(adds) == 0 || len(adds) != len(wins) {
		return false
	}
	for i := range adds {
		if adds[i].block == nil || wins[i].block == nil || *adds[i].block != *wins[i].block {
			return false
		}
		if r.keyValue(*adds[i].block, adds[i].path) != nil || r.keyValue(*wins[i].block, wins[i].path) != nil {
			return false
		}
	}
	return true
}

// candidates returns where change would be written: its route, or for a path with no
// sequence the block its leaf comes from, else the override newFieldBlock picks, as
// routeChange does, else the resource file's top-level block, which an unrouted add is
// tried in first.
func (r *blockResolver) candidates(change resolvedChange, resourceFile string) []routeDestination {
	if len(change.steps) > 0 {
		destinations, err := routeChange(r, change, false)
		if err != nil {
			return nil
		}
		return destinations
	}
	block, ok := r.winningBlock(change.leaf)
	if !ok {
		block, ok = r.newFieldBlock(change)
	}
	if !ok {
		block = sourceBlock{file: resourceFile}
	}
	return []routeDestination{{block: &block, path: change.path}}
}

// writesKey reports whether block writes the key at path itself, with no anchor on or
// inside its value.
func (r *blockResolver) writesKey(block sourceBlock, path *structpath.PatternNode) bool {
	value := r.keyValue(block, path)
	return value != nil && !hasAnchor(value)
}

// keyValue returns the value block writes for the key at path, or nil.
func (r *blockResolver) keyValue(block sourceBlock, path *structpath.PatternNode) *yaml.Node {
	return yamlKeyValue(r.sources[block.file], r.candidatePath(block, path))
}

// indexWithinBlock returns the position of element inside block, where sequencePath is
// relative to the block. A block is one parsed file, so the sequence read here holds
// only that file's entries and a plain index into it is block-local.
func (r *blockResolver) indexWithinBlock(block sourceBlock, sequencePath dyn.Path, element dyn.Value) (int, bool) {
	parsed, ok := r.blocks[block]
	if !ok {
		return 0, false
	}
	sequence, err := dyn.GetByPath(parsed, r.regionPath(block, sequencePath))
	if err != nil {
		return 0, false
	}
	entries, ok := sequence.AsSequence()
	if !ok {
		return 0, false
	}

	locations := make(map[diag.Location]struct{}, len(element.Locations()))
	for _, location := range element.Locations() {
		locations[location] = struct{}{}
	}

	for local, entry := range entries {
		for _, location := range entry.Locations() {
			if _, ok := locations[location]; ok {
				return local, true
			}
		}
	}
	return 0, false
}

// errAmbiguousBlock reports a change that cannot be attributed to one physical
// block. Leaving such a change unapplied is preferable to writing it to a guessed
// location, since the sync runs unattended and a later run can retry.
var errAmbiguousBlock = errors.New("change cannot be attributed to a single source block")

// singleDestination maps a change onto the one block that owns it.
//
// The element the change addresses decides the block: an element defined in
// exactly one block is written there. When the addressed element is assembled from
// several blocks, the leaf field decides instead, because merging records the
// location of each field separately. If neither identifies a single block the
// change is ambiguous and is reported as such.
func (r *blockResolver) singleDestination(change resolvedChange) (routeDestination, error) {
	block, err := r.blockFor(change)
	if err != nil {
		return routeDestination{}, err
	}

	path, err := r.pathWithinBlock(block, change)
	if err != nil {
		return routeDestination{}, err
	}
	return routeDestination{block: &block, path: path}, nil
}

// routeDestination is one physical place a change has to be written. block is nil when
// the change was not routed to a block, i.e. it is written at its resolved path in
// whichever file the resource was found in.
type routeDestination struct {
	block *sourceBlock
	path  *structpath.PatternNode
}

// scopeKey identifies the destination for index bookkeeping, so operations on one
// block cannot shift positions recorded for another. An unrouted destination shares
// one scope, which is the behavior before blocks were known.
func (d routeDestination) scopeKey() string {
	if d.block == nil {
		return ""
	}
	return d.block.scopeKey()
}

// routeDestinations returns one destination for an edit, since only the definition that
// wins the merge decides the deployed value, and one per definition for a removal, since
// the value is gone only once every copy is.
func (r *blockResolver) routeDestinations(change resolvedChange) ([]routeDestination, error) {
	// The value whose definitions have to be reached: the element itself when the
	// change addresses one, otherwise the field being removed.
	var target dyn.Value
	if addressesWholeElement(change) {
		target = change.steps[len(change.steps)-1].element
	} else if change.operation == OperationRemove {
		target = change.leaf
	}

	if !target.IsValid() {
		destination, err := r.singleDestination(change)
		if err != nil {
			return nil, err
		}
		return []routeDestination{destination}, nil
	}

	blocks := r.blocksOf(target)
	if len(blocks) == 0 {
		return nil, fmt.Errorf("%w: no source location for the value being changed", errAmbiguousBlock)
	}

	destinations := make([]routeDestination, 0, len(blocks))
	for _, block := range blocks {
		path, err := r.pathWithinBlock(block, change)
		if err != nil {
			return nil, err
		}
		destinations = append(destinations, routeDestination{block: &block, path: path})
	}
	return destinations, nil
}

// routeChange returns every physical place a change has to be written: one per block
// that defines the addressed element, since an element split across blocks has a part in
// each.
//
// Returns no destinations when the change has to be left for a later run,
// errAmbiguousBlock when applying it would mean guessing a location, and
// errTopLevelStillApplies when a removal from the target's override would not take
// effect.
func routeChange(blocks *blockResolver, resolved resolvedChange, isRename bool) ([]routeDestination, error) {
	// Without a resolver, or with no sequence on the path, the resolved path is written
	// as-is in whichever file the resource was found in, except for a removal or a new
	// field that the target's override decides. An edit of a located field still
	// goes to its winning definition, or a target override that also declares it would
	// keep the old value. When that definition cannot be replaced safely, writing another
	// copy would change nothing.
	if blocks == nil || len(resolved.steps) == 0 {
		if blocks != nil && resolved.operation == OperationRemove {
			return blocks.removeDestinations(resolved)
		}
		if blocks != nil && !blocks.locates(resolved.leaf) {
			// A field no file defines, new or set by a preset, goes where its resource is
			// defined, so one defined only in the target's override does not get a
			// top-level copy that every target deploys.
			if block, ok := blocks.newFieldBlock(resolved); ok {
				return []routeDestination{{block: &block, path: resolved.path}}, nil
			}
		}
		if blocks != nil {
			if block, ok := blocks.winningBlock(resolved.leaf); ok {
				// An alias carries its anchor's location, which can be in the top-level
				// block while the target's override writes the key, and so wins.
				override := sourceBlock{override: true, file: block.file}
				if !block.override && blocks.target != "" && !blocks.writesKey(block, resolved.path) && blocks.writesKey(override, resolved.path) {
					block = override
				}
				// A key inherited through a merge key has no node of its own: writtenDestinations
				// adds it next to the merge key of the scope that wins.
				if blocks.keyValue(block, resolved.path) != nil {
					if !blocks.writesKey(block, resolved.path) {
						return nil, fmt.Errorf("%w: the winning definition's value holds an anchor", errAmbiguousBlock)
					}
					return []routeDestination{{block: &block, path: resolved.path}}, nil
				}
			}
		}
		return []routeDestination{{path: resolved.path}}, nil
	}

	destinations, err := blocks.routeDestinations(resolved)
	if isRename && errors.Is(err, errAmbiguousBlock) {
		// A rename is a pair, so an element that cannot be attributed to a block leaves
		// both halves for a later run instead of failing the resource.
		return nil, nil
	}
	return destinations, err
}

// errTopLevelStillApplies reports a removal of a field the target's override sets
// that the top-level configuration sets too: removing the override leaves the top-level
// value in effect, and removing the top-level value changes what other targets deploy.
var errTopLevelStillApplies = errors.New("the field is also set at the top level, which other targets use")

// removeDestinations returns where a removal of a field outside any sequence is
// written. A field the selected target's override sets is removed from the override
// only; when the top level sets it too, the removal is left unapplied. Any other field is
// not routed, as before blocks were known.
func (r *blockResolver) removeDestinations(change resolvedChange) ([]routeDestination, error) {
	// Each block's own file decides, not the value's locations: an alias carries its
	// anchor's location, which can be anywhere.
	var overrides []sourceBlock
	topLevel := false
	for block := range r.blocks {
		value, ok := r.valueAt(block, change.path)
		switch {
		case !ok:
		case block.override:
			overrides = append(overrides, block)
		case value.Kind() != dyn.KindNil:
			// A top-level null sets nothing that would apply once the override is gone.
			topLevel = true
		}
	}
	if len(overrides) == 0 {
		return []routeDestination{{path: change.path}}, nil
	}
	if topLevel {
		return nil, errTopLevelStillApplies
	}
	slices.SortFunc(overrides, compareBlocks)
	destinations := make([]routeDestination, 0, len(overrides))
	for _, block := range overrides {
		destinations = append(destinations, routeDestination{block: &block, path: change.path})
	}
	return destinations, nil
}

// defines reports whether block's file defines the value at path, through an alias or a
// merge key included.
func (r *blockResolver) defines(block sourceBlock, path *structpath.PatternNode) bool {
	_, ok := r.valueAt(block, path)
	return ok
}

// valueAt returns the value block's file defines at path.
func (r *blockResolver) valueAt(block sourceBlock, path *structpath.PatternNode) (dyn.Value, bool) {
	return preResolvedValueAt(r.blocks[block], r.candidatePath(block, path))
}

// newFieldBlock returns the target's override block for a field no block defines yet
// when an override file holds more of the field's path than any top-level block, such
// as when only the override defines the resource. When several override files hold as
// much, preferredOver picks one. Otherwise it returns false and the field is
// added at the top level, as before blocks were known.
func (r *blockResolver) newFieldBlock(change resolvedChange) (sourceBlock, bool) {
	var best sourceBlock
	bestDepth, topLevelDepth := 0, 0
	for block := range r.blocks {
		depth := 0
		for n := change.path.Len(); n > 0; n-- {
			if r.defines(block, change.path.Prefix(n)) {
				depth = n
				break
			}
		}
		switch {
		case !block.override:
			topLevelDepth = max(topLevelDepth, depth)
		case depth > bestDepth, depth == bestDepth && depth > 0 && r.preferredOver(block, best, change.path.Prefix(depth)):
			best, bestDepth = block, depth
		}
	}
	return best, bestDepth > topLevelDepth
}

// preferredOver breaks a tie between two override files that hold the same part of a
// new field's path: the one that writes it itself, not through an anchor or a merge key,
// then a YAML file over a JSON one, then the first in file order.
func (r *blockResolver) preferredOver(block, other sourceBlock, path *structpath.PatternNode) bool {
	if writes, otherWrites := r.writesItself(block, path), r.writesItself(other, path); writes != otherWrites {
		return writes
	}
	// The edit is saved as YAML, which a .json include would not stay.
	if isJSON, otherIsJSON := strings.EqualFold(filepath.Ext(block.file), ".json"), strings.EqualFold(filepath.Ext(other.file), ".json"); isJSON != otherIsJSON {
		return !isJSON
	}
	return compareBlocks(block, other) < 0
}

// writesItself reports whether block writes the value at path as its own node: not an
// alias, not anchored, not inherited through a merge key.
func (r *blockResolver) writesItself(block sourceBlock, path *structpath.PatternNode) bool {
	value := r.keyValue(block, path)
	return value != nil && value.Kind != yaml.AliasNode && !hasAnchor(value)
}

// writeAddress renders the path to write, plus a fallback to try when the first does not
// exist in the file.
//
// A change routed to a block has exactly one correct path, so it needs no fallback. One
// that was not routed has a guessed scope: the top-level path is tried first and the
// target override second.
func writeAddress(blocks *blockResolver, block *sourceBlock, target string, path *structpath.PatternNode) (writePath, altWritePath string) {
	if block != nil {
		return blocks.candidatePath(*block, path), ""
	}
	if target == "" {
		return path.String(), ""
	}
	return path.String(), targetPrefixedPath(target, path)
}

// addressesWholeElement reports whether the change targets an existing sequence
// element itself rather than something inside it. Only such a change can need more
// than one destination, since only it can span the blocks the element is built
// from. A new element is excluded: it exists in no block yet, so it has no parts to
// span and is placed by blockForNewElement instead.
func addressesWholeElement(change resolvedChange) bool {
	if len(change.steps) == 0 {
		return false
	}
	for _, step := range change.steps {
		if step.newElement {
			return false
		}
	}
	last := change.steps[len(change.steps)-1]
	return len(change.path.AsSlice()) == last.component+1
}

func (r *blockResolver) blockFor(change resolvedChange) (sourceBlock, error) {
	// A new element has no source of its own; it is placed relative to the
	// sequence that receives it.
	for _, step := range change.steps {
		if step.newElement {
			return r.blockForNewElement(change)
		}
	}

	element := change.steps[len(change.steps)-1].element
	blocks := r.blocksOf(element)
	if len(blocks) == 0 {
		return sourceBlock{}, fmt.Errorf("%w: no source location for the addressed element", errAmbiguousBlock)
	}
	if len(blocks) == 1 {
		return blocks[0], nil
	}

	// The element is assembled from several blocks. A field of it is not: it is
	// written in one block, or written in both and one of them wins, so a
	// field-level change routes by the field's own location.
	if block, ok := r.winningBlock(change.leaf); ok {
		return block, nil
	}

	// The field has no source location: either it is absent from the config, or a
	// mutator inserted it (e.g. OverrideCompute setting existing_cluster_id), which
	// builds a fresh value carrying no location. Either way no block declares it, so
	// writing it is an addition; it goes to the block declaring the resource rather
	// than into a target-specific scope the user did not choose.
	if !addressesWholeElement(change) {
		return declaringBlock(blocks), nil
	}

	// A change addressing the element itself never reaches here: routeDestinations sends
	// it to every defining block instead of asking for one.
	return declaringBlock(blocks), nil
}

// declaringBlock relies on blocksOf and sortedBlocks ordering top-level first.
func declaringBlock(blocks []sourceBlock) sourceBlock {
	for _, block := range blocks {
		if !block.override {
			return block
		}
	}
	return blocks[0]
}

// blockForNewElement chooses where an element that exists in no source block
// should be written: the block that defines the sequence, or when several do, the
// block that declares the resource. Adding to the resource's own block keeps a new
// element out of a target-specific scope the user did not ask for.
func (r *blockResolver) blockForNewElement(change resolvedChange) (sourceBlock, error) {
	step := change.steps[len(change.steps)-1]

	// A nested sequence is reached through the enclosing elements, which are
	// already placed: route by the innermost one that exists in the source, since
	// a new element belongs in the same block as its parent.
	for i := len(change.steps) - 2; i >= 0; i-- {
		enclosing := change.steps[i]
		if enclosing.newElement {
			continue
		}
		if blocks := r.blocksOf(enclosing.element); len(blocks) == 1 {
			return blocks[0], nil
		}
	}

	blocks := r.blocksDefiningSequence(change, step.sequencePath)
	if len(blocks) == 0 {
		return sourceBlock{}, fmt.Errorf("%w: no block defines the sequence receiving the new element", errAmbiguousBlock)
	}
	return declaringBlock(blocks), nil
}

// blocksDefiningSequence returns the blocks that write the sequence at sequencePath.
// This is for a value that does not exist yet, where only the receiving sequence is
// known; an existing value is traced through its own locations instead.
func (r *blockResolver) blocksDefiningSequence(change resolvedChange, sequencePath dyn.Path) []sourceBlock {
	var blocks []sourceBlock
	for _, block := range r.sortedBlocks() {
		blockPath, ok := r.sequencePathWithinBlock(block, change, sequencePath)
		if !ok {
			continue
		}
		sequence, err := dyn.GetByPath(r.blocks[block], r.regionPath(block, blockPath))
		if err != nil {
			continue
		}
		if slices.ContainsFunc(sequence.Locations(), func(l diag.Location) bool { return l.File == block.file }) {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

// sequencePathWithinBlock rewrites sequencePath's enclosing indices from merged
// positions to block's own, reporting false when an enclosing element is not in this
// block. This is the one place merged indices become block-local ones.
//
// change.steps is ordered outermost first, so each translated index is already known
// by the time a deeper step needs it.
func (r *blockResolver) sequencePathWithinBlock(block sourceBlock, change resolvedChange, sequencePath dyn.Path) (dyn.Path, bool) {
	result := slices.Clone(sequencePath)
	for _, step := range change.steps {
		at := len(step.sequencePath)
		if step.newElement || at >= len(sequencePath) {
			continue
		}
		// The step's own path is a prefix of sequencePath, so the indices translated
		// so far already apply to it.
		index, ok := r.indexWithinBlock(block, result[:at], step.element)
		if !ok {
			return nil, false
		}
		result[at] = dyn.Index(index)
	}
	return result, true
}

// pathWithinBlock rewrites a change's path so every sequence index addresses the
// element's position inside block rather than its position in the merged list.
func (r *blockResolver) pathWithinBlock(block sourceBlock, change resolvedChange) (*structpath.PatternNode, error) {
	nodes := change.path.AsSlice()
	indices := make([]int, len(change.steps))
	for i, step := range change.steps {
		if _, positional := nodes[step.component].Index(); step.newElement && positional {
			index, err := r.insertIndexWithinBlock(block, change, step)
			if err != nil {
				return nil, err
			}
			indices[i] = index
			continue
		}
		if step.newElement {
			// Keeps the [*] placeholder; the edit appends to the block's
			// sequence.
			indices[i] = -1
			continue
		}
		sequencePath, ok := r.sequencePathWithinBlock(block, change, step.sequencePath)
		if !ok {
			return nil, fmt.Errorf("%w: enclosing element has no position in %s", errAmbiguousBlock, block.file)
		}
		index, ok := r.indexWithinBlock(block, sequencePath, step.element)
		if !ok {
			return nil, fmt.Errorf("%w: element has no position in %s", errAmbiguousBlock, block.file)
		}
		indices[i] = index
	}

	var result *structpath.PatternNode
	next := 0
	for component, node := range nodes {
		if next < len(change.steps) && change.steps[next].component == component {
			if indices[next] < 0 {
				result = structpath.NewPatternBracketStar(result)
			} else {
				result = structpath.NewPatternIndex(result, indices[next])
			}
			next++
			continue
		}
		key, ok := node.StringKey()
		if !ok {
			return nil, fmt.Errorf("%w: unsupported path component in %s", errAmbiguousBlock, change.path.String())
		}
		result = structpath.NewPatternStringKey(result, key)
	}
	return result, nil
}

// insertIndexWithinBlock returns where in block a new element of a positional sequence goes:
// at the position of the element it goes before, or at the end of the block's sequence, or -1
// to append when the block does not write the sequence yet.
func (r *blockResolver) insertIndexWithinBlock(block sourceBlock, change resolvedChange, step sequenceStep) (int, error) {
	sequencePath, ok := r.sequencePathWithinBlock(block, change, step.sequencePath)
	if !ok {
		return 0, fmt.Errorf("%w: enclosing element has no position in %s", errAmbiguousBlock, block.file)
	}
	if step.before.IsValid() {
		index, ok := r.indexWithinBlock(block, sequencePath, step.before)
		if !ok {
			return 0, fmt.Errorf("%w: the element a new one goes before has no position in %s", errAmbiguousBlock, block.file)
		}
		return index, nil
	}
	// The merged sequence holds the other blocks' elements after this block's, so the end of
	// this block is not the end of the list.
	if len(r.blocksDefiningSequence(change, step.sequencePath)) > 1 {
		return 0, fmt.Errorf("%w: a new element at the end of a sequence several blocks write has no position in %s", errAmbiguousBlock, block.file)
	}
	sequence, _ := dyn.GetByPath(r.blocks[block], r.regionPath(block, sequencePath))
	entries, ok := sequence.AsSequence()
	if !ok {
		return -1, nil
	}
	return len(entries), nil
}

// sequenceStep records a sequence element that a change path navigated through.
// The element's index inside a physical block is only known once the block has
// been chosen, so the merged position is kept until then.
type sequenceStep struct {
	// component is how many path components precede this sequence's index.
	component int
	// sequencePath is the sequence itself, e.g. resources.jobs.j.tasks.
	sequencePath dyn.Path
	element      dyn.Value
	// newElement marks an Add whose key is not in the merged sequence yet.
	newElement bool
	// before is the element a new element addressed by index goes before; invalid for one
	// that goes at the end.
	before dyn.Value
}

// scopedParent keys index bookkeeping by the sequence a path addresses, per block.
func scopedParent(scope string, path *structpath.PatternNode) string {
	return scope + path.Parent().String()
}

// indexTracker keeps the positions already spoken for while a resource's changes are
// applied one after another: removing an element shifts everything after it, and adding
// one can reuse a position a removal just freed. Keyed per block, so operations on one
// block cannot move positions in another.
type indexTracker struct {
	// freed holds positions left by a removal, so an addition can reuse one instead of
	// appending. That keeps a recreated element in place, which matters for a rename
	// that could not be paired.
	freed map[string][]int
	// operations lets adjustArrayIndex shift a later index past earlier ones.
	operations map[string][]struct {
		index     int
		operation OperationType
	}
}

func newIndexTracker() *indexTracker {
	return &indexTracker{
		freed: map[string][]int{},
		operations: map[string][]struct {
			index     int
			operation OperationType
		}{},
	}
}

// place accounts for earlier operations in the same block, and records this one for the
// operations that follow.
func (t *indexTracker) place(scope string, path *structpath.PatternNode, operation OperationType) *structpath.PatternNode {
	parent := scopedParent(scope, path)
	switch {
	case operation == OperationRemove:
		if freeIndex, ok := path.Index(); ok {
			t.freed[parent] = append(t.freed[parent], freeIndex)
		}
	case operation == OperationAdd && path.BracketStar():
		if reusable := t.freed[parent]; len(reusable) > 0 {
			t.freed[parent] = reusable[1:]
			path = structpath.NewPatternIndex(path.Parent(), reusable[0])
		}
	}

	path = adjustArrayIndex(path, scope, t.operations)
	if index, ok := path.Index(); ok {
		key := scopedParent(scope, path)
		t.operations[key] = append(t.operations[key], struct {
			index     int
			operation OperationType
		}{index, operation})
	}
	return path
}
