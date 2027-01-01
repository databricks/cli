package configsync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/notebook"
	"github.com/databricks/cli/libs/structs/structpath"
)

type FieldChange struct {
	FilePath string
	Change   *ConfigChangeDesc
	// WritePath addresses the field in the file at FilePath, so for an override block
	// it carries the targets.<target> prefix and its sequence indices are block-local.
	WritePath string
	// AltWritePath is tried when WritePath does not exist in the file. It is only set
	// when the change could not be routed to a block, i.e. when the scope had to be
	// guessed; a routed change has exactly one correct path.
	AltWritePath string
	// originalPath addresses the field in the original configuration, before deployment
	// replaced any ${var.X} reference with its value, so restoration can read the
	// reference back. That configuration is merged, so unlike WritePath this path is in
	// merged index space and has no prefix (see sequences.go). Deriving one from the
	// other reads a different element and restores a sibling's reference.
	originalPath string
}

// pendingChange is a change ResolveChanges is about to locate, with the list it is an element
// change of, if any.
type pendingChange struct {
	fieldPath string
	change    *ConfigChangeDesc
	list      *listGroup
}

// listGroup is a list written as changes to its elements. start and skipped are the result
// length and skip count before its first element change, so it can be left whole.
type listGroup struct {
	path           string
	change         *ConfigChangeDesc
	start, skipped int
}

// resolvedChange locates a change in the source YAML.
type resolvedChange struct {
	// path is relative to the block, with merged indices still in place.
	path  *structpath.PatternNode
	steps []sequenceStep
	// leaf is the merged value the change addresses, invalid for a new field.
	leaf dyn.Value
	// operation decides how many destinations the change needs: a removal has to
	// reach every definition, an edit only the one that wins the merge.
	operation OperationType
}

// resolveSelectors converts key-value selectors to the indices of the merged
// configuration and records the sequence elements traversed on the way, so the
// caller can map those positions onto the physical block that owns them.
// Example: "resources.jobs.foo.tasks[task_key='main'].name" -> "resources.jobs.foo.tasks[1].name"
// Returns a PatternNode because for Add operations, [*] may be used as a placeholder for new elements.
func resolveSelectors(pathStr string, b *bundle.Bundle, operation OperationType) (resolvedChange, error) {
	node, err := structpath.ParsePath(pathStr)
	if err != nil {
		return resolvedChange{}, fmt.Errorf("failed to parse path %s: %w", pathStr, err)
	}

	nodes := node.AsSlice()
	var result *structpath.PatternNode
	var steps []sequenceStep
	var currentPath dyn.Path
	currentValue := b.Config.Value()

	for component, n := range nodes {
		if key, ok := n.StringKey(); ok {
			result = structpath.NewPatternStringKey(result, key)
			currentPath = append(currentPath, dyn.Key(key))
			if currentValue.IsValid() {
				currentValue, _ = dyn.GetByPath(currentValue, dyn.Path{dyn.Key(key)})
			}
			continue
		}

		if idx, ok := n.Index(); ok {
			sequencePath := slices.Clone(currentPath)
			result = structpath.NewPatternIndex(result, idx)
			currentPath = append(currentPath, dyn.Index(idx))
			var element dyn.Value
			if currentValue.IsValid() {
				element, _ = dyn.GetByPath(currentValue, dyn.Path{dyn.Index(idx)})
				currentValue = element
			}
			step := sequenceStep{
				component:    component,
				sequencePath: sequencePath,
				element:      element,
				// A positional path can address one past the end of the sequence,
				// which is how an add to a positionally-diffed list arrives. There is
				// no element to route by, so it is placed like any other new element.
				newElement: !element.IsValid(),
			}
			// An add at a position inserts a new element before the one there.
			if operation == OperationAdd && component == len(nodes)-1 {
				step.before, step.element, step.newElement = element, dyn.Value{}, true
				currentValue = dyn.Value{}
			}
			steps = append(steps, step)
			continue
		}

		// Check for key-value selector: [key='value']
		if key, value, ok := n.KeyValue(); ok {
			if !currentValue.IsValid() || currentValue.Kind() != dyn.KindSequence {
				return resolvedChange{}, fmt.Errorf("cannot apply [%s='%s'] selector to non-array value in path %s", key, value, pathStr)
			}

			seq, _ := currentValue.AsSequence()
			foundIndex := -1

			for i, elem := range seq {
				keyValue, err := dyn.GetByPath(elem, dyn.Path{dyn.Key(key)})
				if err != nil {
					continue
				}

				if keyValue.Kind() == dyn.KindString && keyValue.MustString() == value {
					foundIndex = i
					break
				}
			}

			sequencePath := slices.Clone(currentPath)

			if foundIndex == -1 {
				if operation == OperationAdd {
					result = structpath.NewPatternBracketStar(result)
					steps = append(steps, sequenceStep{
						component:    component,
						sequencePath: sequencePath,
						newElement:   true,
					})
					// Can't navigate further into non-existent element
					currentValue = dyn.Value{}
					continue
				}
				return resolvedChange{}, fmt.Errorf("no array element found with %s='%s' in path %s", key, value, pathStr)
			}

			result = structpath.NewPatternIndex(result, foundIndex)
			currentPath = append(currentPath, dyn.Index(foundIndex))
			steps = append(steps, sequenceStep{
				component:    component,
				sequencePath: sequencePath,
				element:      seq[foundIndex],
			})
			currentValue = seq[foundIndex]
			continue
		}
	}

	return resolvedChange{path: result, steps: steps, leaf: currentValue, operation: operation}, nil
}

func pathDepth(pathStr string) int {
	node, err := structpath.ParsePath(pathStr)
	if err != nil {
		return 0
	}
	return len(node.AsSlice())
}

// adjustArrayIndex adjusts the index in a PatternNode based on previous operations.
// When operations are applied sequentially, removals and additions shift array indices.
// This function adjusts the index to account for those shifts.
func adjustArrayIndex(path *structpath.PatternNode, scope string, operations map[string][]struct {
	index     int
	operation OperationType
},
) *structpath.PatternNode {
	originalIndex, ok := path.Index()
	if !ok {
		return path
	}

	parentPath := path.Parent()
	ops := operations[scopedParent(scope, path)]

	// Each recorded index is where its operation was applied, i.e. already shifted by
	// the operations before it, so it is compared with the index shifted so far rather
	// than the original one. Otherwise two earlier removals push the index past an
	// element that is still there. An insertion at the element's own position moves
	// it forward too (e.g. a new task placed in a slot a removal freed); a removal
	// there removed a different element and does not.
	adjustedIndex := originalIndex
	for _, op := range ops {
		switch op.operation {
		case OperationRemove:
			if op.index < adjustedIndex {
				adjustedIndex--
			}
		case OperationAdd:
			if op.index <= adjustedIndex {
				adjustedIndex++
			}
		default:
		}
	}

	return structpath.NewPatternIndex(parentPath, adjustedIndex)
}

// ResolveChanges resolves selectors and computes field path candidates for each change.
//
// A change that cannot be attributed to a single source location, whose ancestor
// in the config is written as a variable reference, or that writes into one of
// unresolvedLibraries, the library fields a failed build left with a local path,
// or that DropRebuiltLibraries marks as holding a rebuilt library's deployed path,
// is left unapplied rather than written to a guessed or non-existent location. Such a change is marked as skip in
// configChanges and counted, and its resource is returned as a SkippedChange, so the caller can report it: the
// command runs unattended, so a change that silently disappears looks identical to one that was written. A change
// that would drop config-only fields is left out of the SkippedChanges, since ExtractChanges already reports it, and
// so is one whose remote value is still the deployed one, since leaving it unapplied loses no remote edit, unless
// DropRebuiltLibraries marks it.
// preResolved is the merged config with ${...} references still literal, used to
// detect variable-reference ancestors and to find fields a mutator cleared, which are
// replaced where the file declares them.
func ResolveChanges(ctx context.Context, b *bundle.Bundle, configChanges Changes, preResolved dyn.Value, unresolvedLibraries []dyn.Path) ([]FieldChange, []SkippedChange, int, error) {
	var result []FieldChange
	var skippedResources []SkippedChange
	skipped := 0
	targetName := b.Config.Bundle.Target
	blocks := newBlockResolver(ctx, b)
	docs := sourceDocs{}
	configFiles := loadedConfigFiles(b)

	resourceKeys := slices.Sorted(maps.Keys(configChanges))

	for _, resourceKey := range resourceKeys {
		resourceChanges := configChanges[resourceKey]
		resourceStart := len(result)
		resourcePath := resourceKeyPath(resourceKey)

		fieldPaths := make([]string, 0, len(resourceChanges))
		fieldPathsDepths := map[string]int{}
		for fieldPath := range resourceChanges {
			fieldPaths = append(fieldPaths, fieldPath)
			fieldPathsDepths[fieldPath] = pathDepth(fieldPath)
		}

		// Sort field paths by depth (deeper first), then operation type (removals before adds), then alphabetically
		slices.SortStableFunc(fieldPaths, func(a, b string) int {
			depthA := fieldPathsDepths[a]
			depthB := fieldPathsDepths[b]

			if depthA != depthB {
				return cmp.Compare(depthB, depthA)
			}

			opA := resourceChanges[a].Operation
			opB := resourceChanges[b].Operation

			if opA == OperationRemove && opB != OperationRemove {
				return -1
			}
			if opA != OperationRemove && opB == OperationRemove {
				return 1
			}

			return cmp.Compare(a, b)
		})

		// A key change on a keyed element arrives as a remove of the old key plus an
		// add of the new one, with nothing linking them. Pairing them back up lets a
		// rename be written as a key rewrite in every block that defines the element,
		// which keeps a split element split instead of collapsing it into one scope.
		renames := matchRenamingPairs(b, blocks, resourcePath.String(), resourceChanges, unresolvedLibraries)

		indices := newIndexTracker()
		var removedPaths []*structpath.PathNode
		var removedInheritedRunAs []string
		wroteRunAs := false
		// Removals from the target's override that cannot be written: the resource's other
		// changes can depend on one, such as a switch from schedule to continuous, so
		// unless a written removal of an ancestor covers it, none of them is written.
		var unwrittenRemovals []string

		var pending []pendingChange
		for _, fieldPath := range fieldPaths {
			change := resourceChanges[fieldPath]
			if change.elements == nil {
				pending = append(pending, pendingChange{fieldPath: fieldPath, change: change})
				continue
			}
			list := &listGroup{path: fieldPath, change: change}
			for _, element := range change.elements {
				pending = append(pending, pendingChange{fieldPath: element.path, change: element.change, list: list})
			}
		}

		// A list written as changes to its elements is applied whole or not at all, so the
		// file never holds only part of the remote's edits to it.
		var list *listGroup
		finishList := func() {
			if list == nil {
				return
			}
			for _, element := range list.change.elements {
				if element.change.Operation == OperationSkip {
					result = result[:list.start]
					skipped = list.skipped + 1
					leaveUnapplied(ctx, list.change, resourcePath.String()+"."+list.path, element.change.Reason)
					break
				}
			}
			list = nil
		}

		for _, p := range pending {
			if p.list != list {
				finishList()
				list = p.list
				if list != nil {
					list.start, list.skipped = len(result), skipped
				}
			}
			fieldPath, configChange := p.fieldPath, p.change
			fullPath := resourcePath.String() + "." + fieldPath

			if configChange.dropsConfigOnlyFields {
				leaveUnapplied(ctx, configChange, fullPath, errConfigOnlyFields.Error())
				skipped++
				continue
			}
			if configChange.holdsRebuiltLibrary {
				leaveUnapplied(ctx, configChange, fullPath, rebuiltLibraryReason)
				skipped++
				continue
			}

			// The add half of a rename carries no source location of its own; the
			// pair is written from the remove half, which does.
			if _, ok := renames.addPaths[fieldPath]; ok {
				continue
			}
			if reason, ok := renames.unpairedPaths[fieldPath]; ok {
				leaveUnapplied(ctx, configChange, fullPath, reason)
				skipped++
				continue
			}
			rename, isRename := renames.byRemovePath[fieldPath]

			resolved, err := resolveSelectors(fullPath, b, configChange.Operation)
			if err != nil {
				return nil, nil, 0, fmt.Errorf("failed to resolve selectors in path %s: %w", fullPath, err)
			}
			resolvedPath := resolved.path

			// Captured before routing rewrites indices to be block-local.
			mergedIndexPath := resolvedPath

			// The field is nested inside a value written as a variable reference (e.g.
			// spark_conf: ${var.spark_conf}), which is a scalar in the file with no node
			// to place the key or index under.
			if ancestorIsVariableReference(preResolved, mergedIndexPath.String()) {
				leaveUnapplied(ctx, configChange, fullPath, "ancestor is a variable reference")
				skipped++
				continue
			}

			// The plan compares the local path with the deployed one, so applying the change
			// would write the deployed path over the local one.
			if touchesFields(unresolvedLibraries, mergedIndexPath, configChange.Operation) {
				leaveUnapplied(ctx, configChange, fullPath, unresolvedLibraryReason)
				skipped++
				continue
			}

			// A value Python code defines or changes is located in a .py file or the virtual
			// __generated_by_python__.yml, and Python sets it again on the next load. Editing
			// that file as YAML would fail the whole sync, and writing the value into a YAML
			// block would not take effect, so the change is left unapplied.
			if definedOutsideConfig(b.Config.Value(), mergedIndexPath, configChange.Operation, configFiles) {
				leaveUnapplied(ctx, configChange, fullPath, outsideConfigReason)
				skipped++
				continue
			}

			// A mutator can clear or rebuild a field the file declares (OverrideCompute
			// drops job_cluster_key), leaving no source location. The pre-resolved config
			// still has it, so the change replaces it in the block it is declared in.
			// Only a key the block writes, with no anchor on or inside its value, counts: one
			// inherited through a YAML merge key has no key of its own to replace there, so it
			// is added as before.
			if blocks != nil && resolved.leaf.Location().File == "" && configChange.Operation != OperationRemove &&
				!slices.ContainsFunc(resolved.steps, func(s sequenceStep) bool { return s.newElement }) {
				if declared, ok := preResolvedValueAt(preResolved, mergedIndexPath.String()); ok {
					// A complex variable (new_cluster: ${var.cluster}) cannot take the remote
					// map or list without losing its reference, so it is left unapplied too.
					if ref, isString := declared.AsString(); isString && dynvar.ContainsVariableReference(ref) && isContainer(configChange.Value) {
						leaveUnapplied(ctx, configChange, fullPath, "the field is a variable reference")
						skipped++
						continue
					}
					replaced := resolved
					replaced.leaf = declared
					replaced.operation = OperationReplace
					if blocks.replacesKey(replaced) {
						resolved = replaced
						configChange.Operation = OperationReplace
					} else if !blocks.addReachesWinner(resolved, replaced, b.Config.GetLocationOf(resourcePath).File) {
						// The add would fail on the key, or write a copy that does not win,
						// which changes nothing for this target and changes what others deploy.
						leaveUnapplied(ctx, configChange, fullPath, "the key it wins with cannot be replaced")
						skipped++
						continue
					}
				}
			}

			destinations, err := routeChange(blocks, resolved, isRename)
			if err != nil {
				if !errors.Is(err, errAmbiguousBlock) && !errors.Is(err, errTopLevelStillApplies) {
					return nil, nil, 0, err
				}
				// Applying this change would mean guessing a location, or, for a field the
				// top level and the target's override both set, changing other targets. Leave
				// it unapplied; a later run can pick up the first, while the second stays
				// skipped until the configuration changes.
				leaveUnapplied(ctx, configChange, fullPath, err.Error())
				// A kept zero left where no single block can take it, such as a value an anchor
				// shares, holds back the rest as it does through a shared mapping.
				if errors.Is(err, errTopLevelStillApplies) || configChange.keptZero {
					unwrittenRemovals = append(unwrittenRemovals, fieldPath)
				}
				skipped++
				continue
			}
			if len(destinations) == 0 {
				// A rename whose element could not be attributed to a block: the whole
				// pair is left for a later run rather than half-applied.
				leaveUnapplied(ctx, configChange, fullPath, "the renamed element has no source location")
				skipped++
				continue
			}

			// Writing a kept zero anywhere along a shared path, such as into a task cluster an
			// anchor shares, would set it for whoever else uses the mapping too. Left unapplied
			// there for any reason, it holds back the resource's other changes, which a removal
			// does only for a field of the target's override outside any list. A field the config
			// does not declare is added, which writtenDestinations checks.
			zeroShared := configChange.keptZero && resolved.leaf.Location().File != "" &&
				sharedAlong(docs, blocks, targetName, resolved, configChange.Operation, b.Config.GetLocationOf(resourcePath).File, destinations)

			// A preset would turn the written zero into its own value on the next deploy, so the
			// file would say one thing and the workspace another.
			if configChange.keptZero && presetOverridesZero(b, resourceKey, fieldPath) {
				if zeroShared {
					unwrittenRemovals = append(unwrittenRemovals, fieldPath)
				}
				leaveUnapplied(ctx, configChange, fullPath, "a preset of the target sets the field on deploy")
				skipped++
				continue
			}

			// Decided for every destination before any index bookkeeping, so a change
			// that cannot be written everywhere is skipped as a whole and shifts nothing.
			addPaths, skipReason := writtenDestinations(docs, blocks, targetName, resolved, configChange.Operation, rename.keyField, b.Config.GetLocationOf(resourcePath).File, destinations)
			if skipReason == "" && configChange.Operation == OperationRemove && len(resolved.steps) == 0 && removesThroughAlias(docs, blocks, destinations) {
				// Removing the key from a mapping an alias shares would remove it for
				// whoever else uses the mapping, such as another target.
				skipReason = "the mapping it would be removed from is shared through a YAML anchor"
			}
			if skipReason == "" && zeroShared {
				skipReason = "the mapping it would be written to is shared through a YAML anchor"
			}
			if skipReason == "" && p.list != nil && sharedAlong(docs, blocks, targetName, resolved, configChange.Operation, b.Config.GetLocationOf(resourcePath).File, destinations) {
				// Editing it element by element would edit every resource that uses it.
				skipReason = "the list or its element is shared through a YAML anchor"
			}
			if skipReason != "" {
				if configChange.Operation == OperationRemove && len(resolved.steps) == 0 && routesToOverride(destinations) || zeroShared {
					unwrittenRemovals = append(unwrittenRemovals, fieldPath)
				}
				leaveUnapplied(ctx, configChange, fullPath, skipReason)
				skipped++
				if isRename {
					skipped++
				}
				continue
			}

			wroteRemoval := false
			removesDefault := false
			for i, destination := range destinations {
				block := destination.block
				resolvedPath := destination.path
				// Each destination gets its own copy: the operation and the value
				// are rewritten below per destination, and one block's rewrite must
				// not leak into the next.
				destChange := &ConfigChangeDesc{
					Operation: configChange.Operation,
					Value:     configChange.Value,
					LocalEdit: configChange.LocalEdit,
				}

				// Index bookkeeping is scoped to a block so that shifts caused by
				// operations on one block cannot move indices in another.
				scope := destination.scopeKey()

				if isRename {
					result = append(result, renameKeyChange(blocks, *block, scope, indices,
						resolvedPath, mergedIndexPath, rename, destChange))
					continue
				}

				resolvedPath = indices.place(scope, resolvedPath, destChange.Operation)

				writePath, altWritePath := writeAddress(blocks, block, targetName, resolvedPath)
				if addPaths[i] != "" {
					// Written next to the merge key, the key overrides the inherited value
					// for this mapping only.
					destChange.Operation = OperationAdd
					configChange.Operation = OperationAdd
					writePath, altWritePath = addPaths[i], ""
				}

				// A change routed to a block has a known destination file even when the leaf
				// itself is new, but "defined in the config" must still be decided by
				// the leaf: a field with no source location is added, not replaced.
				filePath := resolved.leaf.Location().File
				isDefinedInConfig := filePath != ""
				if block != nil && isDefinedInConfig {
					filePath = block.file
				}

				if !isDefinedInConfig {
					if destChange.Operation == OperationRemove {
						// If the field is not defined in the config and the operation is remove, it is more likely a CLI default
						// in this case we skip the change
						removesDefault = true
						continue
					}

					if destChange.Operation == OperationReplace {
						// If the field is not defined in the config and the operation is replace, it is more likely a CLI default
						// in this case we add it explicitly to the resource location.
						// The reclassification is also recorded on the shared change so
						// the command's output reports what was actually written.
						destChange.Operation = OperationAdd
						configChange.Operation = OperationAdd
					}

					if block != nil {
						// The enclosing element was resolved to a block, so a new field
						// on it belongs in that same block.
						filePath = block.file
					} else {
						resourceLocation := b.Config.GetLocationOf(resourcePath)
						filePath = resourceLocation.File
					}
					if filePath == "" {
						return nil, nil, 0, fmt.Errorf("failed to find location for resource %s for a field %s", resourceKey, fieldPath)
					}

					log.Debugf(ctx, "Field %s has no location, using %s", fullPath, filePath)
				}

				if (destChange.Operation == OperationAdd || destChange.Operation == OperationReplace) && b.SyncRootPath != "" {
					destChange = &ConfigChangeDesc{
						Operation: destChange.Operation,
						Value:     translateWorkspacePaths(destChange.Value, b.SyncRootPath, b.SyncRoot, filepath.Dir(filePath)),
					}
				}

				if destChange.Operation == OperationRemove {
					wroteRemoval = true
				} else if isInheritedRunAsPath(resourceKey, fieldPath) {
					wroteRunAs = true
				}
				result = append(result, FieldChange{
					FilePath:     filePath,
					Change:       destChange,
					WritePath:    writePath,
					AltWritePath: altWritePath,
					originalPath: mergedIndexPath.String(),
				})
			}
			if wroteRemoval {
				if parsed, err := structpath.ParsePath(fieldPath); err == nil {
					removedPaths = append(removedPaths, parsed)
				}
			}
			// The next deploy sets the field again, so the remote removal is lost. An inherited
			// run_as key is the exception, checked below once we know whether a
			// replacement run_as key was written.
			if removesDefault {
				if isInheritedRunAsPath(resourceKey, fieldPath) {
					removedInheritedRunAs = append(removedInheritedRunAs, fieldPath)
				} else {
					leaveUnapplied(ctx, configChange, fullPath, "the field is not written in the configuration")
					skipped++
				}
			}
		}

		finishList()

		if !wroteRunAs {
			for _, fieldPath := range removedInheritedRunAs {
				leaveUnapplied(ctx, resourceChanges[fieldPath], resourcePath.String()+"."+fieldPath, "the field is not written in the configuration")
				skipped++
			}
		}

		// The add half of a rename is written through its remove half, so it is left
		// unapplied with it. Done first, so the rollback below does not count it again.
		for removePath, rename := range renames.byRemovePath {
			if remove := resourceChanges[removePath]; remove.Operation == OperationSkip {
				add := resourceChanges[rename.addPath]
				add.Operation, add.Reason = OperationSkip, remove.Reason
			}
		}

		// A kept zero left unapplied for any reason, such as a preset, in a resource an anchor
		// shares would leave whoever shares it with the resource's other remote edits but not
		// the zero, so they are held back too.
		if slices.ContainsFunc(unwrittenRemovals, func(fieldPath string) bool { return !hasAncestor(fieldPath, removedPaths) }) ||
			leavesZeroUnapplied(resourceChanges, removedPaths) && resourceShared(docs, blocks, resourcePath, b.Config.GetLocationOf(resourcePath).File) {
			result = result[:resourceStart]
			removedPaths = nil
			for _, fieldPath := range slices.Sorted(maps.Keys(resourceChanges)) {
				if change := resourceChanges[fieldPath]; change.Operation != OperationSkip {
					leaveUnapplied(ctx, change, resourcePath.String()+"."+fieldPath, "another change to the resource is left unapplied")
					skipped++
				}
			}
		}

		if leavesRemoteEditUnapplied(resourceChanges, removedPaths) {
			skippedResources = append(skippedResources, SkippedChange{ResourceKey: resourceKey, Reason: SkipReasonUnappliedChanges})
		}
	}

	return result, skippedResources, skipped, nil
}

// resourceKeyPath returns the path of a plan resource key. Plan keys are unquoted; only the
// first two dots separate resource components.
func resourceKeyPath(resourceKey string) *structpath.PathNode {
	var path *structpath.PathNode
	for _, key := range strings.SplitN(resourceKey, ".", 3) {
		path = structpath.NewStringKey(path, key)
	}
	return path
}

// routesToOverride reports whether a destination is in the target's override.
func routesToOverride(destinations []routeDestination) bool {
	return slices.ContainsFunc(destinations, func(d routeDestination) bool { return d.block != nil && d.block.override })
}

// removesThroughAlias reports whether a removal routed to a block goes through a node an
// alias in its file refers to.
func removesThroughAlias(docs sourceDocs, blocks *blockResolver, destinations []routeDestination) bool {
	for _, destination := range destinations {
		if destination.block != nil && docs.aliased(destination.block.file, blocks.candidatePath(*destination.block, destination.path.Parent())) {
			return true
		}
	}
	return false
}

// isInheritedRunAsPath reports whether fieldPath is run_as or one of its keys on a resource type
// that inherits bundle-level run_as (pipelines ignore remote run_as changes).
func isInheritedRunAsPath(resourceKey, fieldPath string) bool {
	parts := strings.SplitN(resourceKey, ".", 3)
	if len(parts) != 3 || parts[0] != "resources" || (parts[1] != "jobs" && parts[1] != "alerts" && parts[1] != "zero_ops_agents") {
		return false
	}
	return fieldPath == runAsField || strings.HasPrefix(fieldPath, runAsField+".")
}

// leavesZeroUnapplied reports whether a 0 or false the remote sets is left unapplied outside a
// written removal, as a field or in a list element.
func leavesZeroUnapplied(changes ResourceChanges, removedPaths []*structpath.PathNode) bool {
	for fieldPath, change := range changes {
		if change.keptZero && change.Operation == OperationSkip && !hasAncestor(fieldPath, removedPaths) {
			return true
		}
		for _, element := range change.elements {
			if element.change.keptZero && (element.change.Operation == OperationSkip || change.Operation == OperationSkip) && !hasAncestor(element.path, removedPaths) {
				return true
			}
		}
	}
	return false
}

// resourceShared reports whether a YAML anchor shares the resource's mapping, or one it is
// written through, in a block that defines the resource: the top level or the target's
// override.
func resourceShared(docs sourceDocs, blocks *blockResolver, resourcePath *structpath.PathNode, resourceFile string) bool {
	path := (*structpath.PatternNode)(resourcePath)
	if blocks == nil {
		return resourceFile != "" && docs.aliased(resourceFile, path.String())
	}
	for block := range blocks.blocks {
		if blocks.defines(block, path) && docs.aliased(block.file, blocks.candidatePath(block, path)) {
			return true
		}
	}
	return false
}

// leavesRemoteEditUnapplied reports whether a change left unapplied loses a remote edit that
// ExtractChanges does not already report as config-only fields. A skipped change under a path
// whose removal was written is deleted with its ancestor, so it does not count.
func leavesRemoteEditUnapplied(changes ResourceChanges, removedPaths []*structpath.PathNode) bool {
	for fieldPath, change := range changes {
		if change.Operation != OperationSkip || change.dropsConfigOnlyFields || change.remoteUnchanged {
			continue
		}
		if hasAncestor(fieldPath, removedPaths) {
			continue
		}
		return true
	}
	return false
}

func hasAncestor(fieldPath string, ancestors []*structpath.PathNode) bool {
	if len(ancestors) == 0 {
		return false
	}
	parsed, err := structpath.ParsePath(fieldPath)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(ancestors, parsed.HasPrefix)
}

// sharedAlong reports whether a destination's path, in the file it is written to, goes through
// a node shared through a YAML anchor. A new element only goes through its sequence.
func sharedAlong(docs sourceDocs, blocks *blockResolver, target string, resolved resolvedChange, operation OperationType, resourceFile string, destinations []routeDestination) bool {
	for _, destination := range destinations {
		path := destination.path
		if operation == OperationAdd && path.Parent() != nil {
			if _, isKey := path.StringKey(); !isKey {
				path = path.Parent()
			}
		}
		file := resolved.leaf.Location().File
		if destination.block != nil {
			file = destination.block.file
		}
		if file == "" {
			file = resourceFile
		}
		writePath, altWritePath := writeAddress(blocks, destination.block, target, path)
		// As in writtenDestinations: where the target's override supplies the key, a write
		// to the top-level copy would not take effect, so it goes to the override.
		_, addressesKey := path.StringKey()
		shadowed := addressesKey && operation == OperationReplace && (destination.block == nil || !destination.block.override) &&
			blocks != nil && blocks.overrideSupplies(resolved)
		if shadowed && destination.block != nil && len(resolved.steps) == 0 {
			altWritePath = targetPrefixedPath(target, path)
		}
		if altWritePath != "" {
			if landing := docs.landing(file, writePath, altWritePath, shadowed); landing != "" {
				writePath, altWritePath = landing, ""
			}
		}
		if docs.aliased(file, writePath) || altWritePath != "" && docs.aliased(file, altWritePath) {
			return true
		}
	}
	return false
}

const outsideConfigReason = "defined outside the YAML configuration, such as by Python code"

const unresolvedLibraryReason = "the bundle build failed, so library paths in it were not resolved"

const rebuiltLibraryReason = "libraries were changed in the workspace next to one the bundle builds, and writing the change would replace its local path"

// touchesFields reports whether a change at path, a merged-index path, writes into one of
// fields or replaces a value that contains one. Removing such a value writes nothing back,
// and a new element is not one of them, so neither counts.
func touchesFields(fields []dyn.Path, path *structpath.PatternNode, operation OperationType) bool {
	prefix, wildcard := dynPrefix(path)
	return slices.ContainsFunc(fields, func(field dyn.Path) bool {
		return prefix.HasPrefix(field) || !wildcard && operation != OperationRemove && field.HasPrefix(prefix)
	})
}

// dynPrefix returns the keys and indices path starts with, and whether a wildcard follows them.
func dynPrefix(path *structpath.PatternNode) (dyn.Path, bool) {
	nodes := path.AsSlice()
	var prefix dyn.Path
	for _, n := range nodes {
		if key, ok := n.StringKey(); ok {
			prefix = append(prefix, dyn.Key(key))
		} else if index, ok := n.Index(); ok {
			prefix = append(prefix, dyn.Index(index))
		} else {
			break
		}
	}
	return prefix, len(prefix) < len(nodes)
}

// leaveUnapplied marks a change that is left for a later run as skip, so the output
// does not list it under an operation that was never written.
func leaveUnapplied(ctx context.Context, change *ConfigChangeDesc, fullPath, reason string) {
	log.Debugf(ctx, "config-remote-sync: skipping %s: %s", fullPath, reason)
	change.Operation = OperationSkip
	change.Reason = reason
}

// writtenDestinations checks each destination against the file it is written to. The
// merged config can locate a key the file does not write at that path, e.g. one
// inherited through a merge key ('<<: *anchor'), which an edit cannot reach. Such a
// replaced key can still be added next to the merge key: addPaths holds where, per
// destination. Anything else unwritten, or an add that would change more than what it
// adds, returns why the change is skipped instead. renameKey is the key field a rename
// rewrites, empty for any other change. resourceFile is where an unrouted new key is added.
func writtenDestinations(docs sourceDocs, blocks *blockResolver, target string, resolved resolvedChange, operation OperationType, renameKey, resourceFile string, destinations []routeDestination) (addPaths []string, skipReason string) {
	addPaths = make([]string, len(destinations))
	for i, destination := range destinations {
		block := destination.block
		file := resolved.leaf.Location().File
		isDefinedInConfig := file != ""
		path := destination.path
		_, addressesKey := path.StringKey()
		switch {
		case isDefinedInConfig && (operation == OperationRemove || operation == OperationReplace):
			if block != nil {
				file = block.file
			}
		case !isDefinedInConfig && operation == OperationAdd && !addressesKey && block != nil:
			// A new element goes into its sequence, which the block has to write.
			file = block.file
		case !isDefinedInConfig && addressesKey && operation != OperationRemove:
			// A new key is added, also for a replace of a field the file does not declare.
			file = resourceFile
			if block != nil {
				file = block.file
			}
			writePath, altWritePath := writeAddress(blocks, block, target, path)
			if reason := docs.addSkipReason(file, writePath, altWritePath); reason != "" {
				return nil, reason
			}
			continue
		default:
			continue
		}
		if !addressesKey {
			// An element is never inherited on its own, but its sequence can be.
			path = path.Parent()
		}
		writePath, altWritePath := writeAddress(blocks, block, target, path)
		if !isDefinedInConfig && !addressesKey && docs.aliased(file, writePath) {
			// A new element would show up wherever an alias shares its sequence.
			return nil, "the list it would be added to is shared through a YAML anchor"
		}
		// The target override wins the target merge, so a top-level key it also supplies
		// would not take effect.
		shadowed := addressesKey && operation == OperationReplace && (block == nil || !block.override) &&
			blocks != nil && blocks.overrideSupplies(resolved)
		if shadowed && block != nil && len(resolved.steps) == 0 {
			// Routed to the top-level copy: the target can take the key instead.
			altWritePath = targetPrefixedPath(target, path)
		}
		key, parentPath := docs.written(file, writePath, altWritePath, shadowed)
		if key && renameKey != "" {
			// The element can be written while the key it is renamed by is inherited.
			keyPath, altKeyPath := writeAddress(blocks, block, target, structpath.NewPatternStringKey(destination.path, renameKey))
			key, _ = docs.written(file, keyPath, altKeyPath, false)
		}
		switch {
		case key:
		case addressesKey && operation == OperationReplace && parentPath != "":
			addPaths[i] = parentPath
		default:
			return nil, "the file does not write it where it is defined"
		}
	}
	return addPaths, ""
}

// translateWorkspacePaths recursively converts absolute workspace paths to relative
// paths when they fall within the bundle's sync root. Paths are made relative to
// targetDir (the directory of the YAML file being patched). For notebook paths
// where the extension was stripped by translate_paths, it restores the extension
// by checking the local filesystem.
func translateWorkspacePaths(value any, syncRootPath string, syncRoot fs.FS, targetDir string) any {
	switch v := value.(type) {
	case string:
		after, ok := strings.CutPrefix(v, syncRootPath+"/")
		if !ok {
			return v
		}
		after = resolveNotebookExtension(syncRoot, after)
		fullPath := filepath.Join(syncRootPath, after)
		relPath, err := filepath.Rel(targetDir, fullPath)
		if err != nil {
			return "./" + after
		}
		relPathSlash := filepath.ToSlash(relPath)
		if !strings.HasPrefix(relPathSlash, "..") {
			relPathSlash = "./" + relPathSlash
		}
		return relPathSlash
	case map[string]any:
		for key, val := range v {
			v[key] = translateWorkspacePaths(val, syncRootPath, syncRoot, targetDir)
		}
		return v
	case []any:
		for i, val := range v {
			v[i] = translateWorkspacePaths(val, syncRootPath, syncRoot, targetDir)
		}
		return v
	default:
		return value
	}
}

// resolveNotebookExtension checks if a relative path refers to a notebook whose
// extension was stripped by translate_paths. If the file doesn't exist as-is but
// exists with a notebook extension, the extension is appended.
func resolveNotebookExtension(syncRoot fs.FS, relPath string) string {
	if syncRoot == nil {
		return relPath
	}
	if _, err := fs.Stat(syncRoot, relPath); err == nil {
		return relPath
	}
	for _, ext := range notebook.Extensions {
		if _, err := fs.Stat(syncRoot, relPath+ext); err == nil {
			return relPath + ext
		}
	}
	return relPath
}

// writePaths lists the paths to try, in order: the addressed one, then the fallback
// for a change whose scope had to be guessed.
func (c FieldChange) writePaths() []string {
	if c.AltWritePath == "" {
		return []string{c.WritePath}
	}
	return []string{c.WritePath, c.AltWritePath}
}

func isContainer(value any) bool {
	switch value.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

// loadedConfigFiles returns the files the configuration was loaded from, named the way
// their locations name them: the root file and the included files. After
// ProcessRootIncludes, Include starts with the expanded root includes, followed by the
// include entries of included files, which are not loaded. Those can name no location
// unless they also name a loaded file, and only YAML or JSON ones are kept, so a .py
// entry there cannot make a Python file count as configuration.
func loadedConfigFiles(b *bundle.Bundle) map[string]bool {
	files := map[string]bool{}
	if root, err := config.FileNames.FindInPath(b.BundleRootPath); err == nil {
		files[root] = true
	}
	for _, include := range b.Config.Include {
		switch filepath.Ext(include) {
		case ".yml", ".yaml", ".json":
			files[filepath.Join(b.BundleRootPath, include)] = true
		}
	}
	return files
}

// definedOutsideConfig reports whether the value at path, or anything under it, comes from
// a file the configuration was not loaded from. A map or list a Python mutator changes
// inside keeps its YAML location, so its own location alone would send a replace to YAML,
// where the mutator overrides it again. A removal is still written: removing the YAML
// definition, such as a task whose fields a mutator changes, removes what the mutator
// would have changed. Locations cannot tell that from a value the mutator sets again
// whatever YAML holds, such as a list it always replaces; removing that one is written
// too, and the next deploy brings the value back.
func definedOutsideConfig(root dyn.Value, path *structpath.PatternNode, operation OperationType, configFiles map[string]bool) bool {
	if file := sourceFile(root, path, operation); file != "" && !configFiles[file] {
		return true
	}
	if operation != OperationReplace {
		return false
	}
	value, ok := preResolvedValueAt(root, path.String())
	if !ok {
		return false
	}
	outside := false
	_ = dyn.WalkReadOnly(value, func(_ dyn.Path, v dyn.Value) error {
		if file := v.Location().File; file != "" && !configFiles[file] {
			outside = true
		}
		return nil
	})
	return outside
}

// sourceFile returns the file the value at path was written in: its own location, or for
// a value no file writes, such as a field or element the change adds, that of the nearest
// ancestor that has one. A removal of a value no file writes, such as a CLI default,
// writes nothing, so it has no source file.
func sourceFile(root dyn.Value, path *structpath.PatternNode, operation OperationType) string {
	for node := path; node != nil; node = node.Parent() {
		if value, ok := preResolvedValueAt(root, node.String()); ok {
			if file := value.Location().File; file != "" {
				return file
			}
		}
		if operation == OperationRemove {
			return ""
		}
	}
	return ""
}
