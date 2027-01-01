package configsync

import (
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structpath"
)

// elementChange is a change to one element of a list, or to a field inside one, at path.
type elementChange struct {
	path   string
	change *ConfigChangeDesc
}

// elementEdits holds the changes that turn a config element into a remote one.
type elementEdits struct {
	changes []elementChange
	// dropsConfigOnlyFields marks edits that would drop fields only the config sets.
	dropsConfigOnlyFields bool
	// renamed marks edits that change the element's name: an element with another name is
	// another element, such as another env var, so it keeps none of the fields only the config
	// sets.
	renamed bool
}

// alignElements writes a list the config and the remote both hold, which the plan reports as
// a whole, as changes to its elements, so the fields only the config sets in them stay. It
// keeps as many elements as it can as the file writes them, those both sides hold, and then
// takes the fewest edits: an element changed in the UI is changed field by field, as the plan
// does for a list of the same length, when that takes fewer edits than removing it and adding
// the new one and it keeps its name, and the rest are removed, or added before the config
// element they precede. It reports false when the value is not a list, an element moved, or
// the remote cannot tell which element was removed, added or changed, or an added one cannot be
// written.
func alignElements(resourceKey, path string, cd *deployplan.ChangeDesc, owner, namePrefix string, gitSource bool) ([]elementChange, bool, error) {
	newValue, err := normalizeValue(cd.New)
	if err != nil {
		return nil, false, err
	}
	remoteValue, err := normalizeValue(cd.Remote)
	if err != nil {
		return nil, false, err
	}
	config, isList := newValue.([]any)
	remote, remoteIsList := remoteValue.([]any)
	if !isList || !remoteIsList {
		return nil, false, nil
	}
	listPath, err := structpath.ParsePath(path)
	if err != nil {
		return nil, false, err
	}

	edits := make([][]elementEdits, len(config))
	for i := range config {
		element := structpath.NewIndex(listPath, i)
		edits[i] = make([]elementEdits, len(remote))
		for j := range remote {
			edits[i][j], err = editElement(resourceKey, element, config[i], remote[j], owner, namePrefix, gitSource)
			if err != nil {
				return nil, false, err
			}
		}
	}

	// cost[i][j] is the cheapest way to turn config[i:] into remote[j:], and move[i][j] its first
	// step. Every element that is not left as it is costs perElement, more than all edits
	// together, so the cheapest way keeps the most elements. Then a field change costs one, and a
	// removed or added element its number of values.
	removeCost := make([]int, len(config))
	addCost := make([]int, len(remote))
	perElement := 1
	for i, value := range config {
		removeCost[i] = countValues(value)
		perElement += removeCost[i]
	}
	for j, value := range remote {
		addCost[j] = countValues(value)
		perElement += addCost[j]
	}
	const (
		moveAdd = iota
		moveRemove
		movePair
	)
	cost := make([][]int, len(config)+1)
	move := make([][]int, len(config)+1)
	for i := range cost {
		cost[i] = make([]int, len(remote)+1)
		move[i] = make([]int, len(remote)+1)
	}
	for i := len(config); i >= 0; i-- {
		for j := len(remote); j >= 0; j-- {
			if i == len(config) && j == len(remote) {
				continue
			}
			// A tie goes to a pair, then to a removal.
			best := math.MaxInt
			if j < len(remote) {
				best, move[i][j] = cost[i][j+1]+perElement+addCost[j], moveAdd
			}
			if i < len(config) && cost[i+1][j]+perElement+removeCost[i] <= best {
				best, move[i][j] = cost[i+1][j]+perElement+removeCost[i], moveRemove
			}
			if i < len(config) && j < len(remote) && !edits[i][j].dropsConfigOnlyFields && !edits[i][j].renamed {
				pair := 0
				if len(edits[i][j].changes) > 0 {
					pair = 2*perElement + len(edits[i][j].changes)
				}
				if cost[i+1][j+1]+pair <= best {
					best, move[i][j] = cost[i+1][j+1]+pair, movePair
				}
			}
			cost[i][j] = best
		}
	}

	// Edits inside elements come first, while the config indices still hold, then removals,
	// then additions in the remote's order.
	var fields, removed, added []elementChange
	var removedIndices, addedIndices []int
	kept := map[int]int{}
	edited := 0
	for i, j := 0, 0; i < len(config) || j < len(remote); {
		elementPath := structpath.NewIndex(listPath, i).String()
		switch move[i][j] {
		case movePair:
			fields = append(fields, edits[i][j].changes...)
			if len(edits[i][j].changes) > 0 {
				edited++
			}
			kept[j] = i
			i, j = i+1, j+1
		case moveRemove:
			removed = append(removed, elementChange{path: elementPath, change: &ConfigChangeDesc{Operation: OperationRemove}})
			removedIndices = append(removedIndices, i)
			i++
		default:
			addedIndices = append(addedIndices, j)
			if takesPlaintextCredential(resourceKey, structpath.NewIndex(listPath, i), remote[j]) {
				return nil, false, nil
			}
			change, err := convertPlanChange(resourceKey, elementPath, &deployplan.ChangeDesc{Action: deployplan.Update, Remote: remote[j]}, owner, namePrefix, gitSource)
			if err != nil {
				return nil, false, err
			}
			if change != nil && change.dropsConfigOnlyFields {
				return nil, false, nil
			}
			if change != nil {
				added = append(added, elementChange{path: elementPath, change: change})
			}
			j++
		}
	}
	// An element without a name has no identity: when the UI removed, added or changed more than
	// one kind of them, which config element a remote one is cannot be told.
	if !named(config) || !named(remote) {
		kinds := 0
		for _, count := range []int{len(removedIndices), len(addedIndices), edited} {
			if count > 0 {
				kinds++
			}
		}
		if kinds > 1 {
			return nil, false, nil
		}
	}
	// An element moved in the UI, one that is the same or has the same name, would be removed
	// and added again without the fields only the config sets.
	for _, i := range removedIndices {
		for _, j := range addedIndices {
			if sameElement(config[i], remote[j], edits[i][j]) {
				return nil, false, nil
			}
		}
	}
	// A removed element the remote cannot tell from a kept one, such as a trigger that differs
	// from it only in its condition, may be the one the UI kept.
	for _, i := range removedIndices {
		for j, keptIndex := range kept {
			if len(edits[i][j].changes) == 0 && !edits[i][j].dropsConfigOnlyFields && !reflect.DeepEqual(config[i], config[keptIndex]) {
				return nil, false, nil
			}
		}
	}
	// An added element the remote cannot tell from a kept one, such as a trigger added on the
	// same tables, may be the one the config element is, with the fields only the config sets.
	for _, j := range addedIndices {
		for _, i := range kept {
			if len(edits[i][j].changes) == 0 && !edits[i][j].dropsConfigOnlyFields {
				return nil, false, nil
			}
		}
	}
	return slices.Concat(fields, removed, added), true, nil
}

// sameElement reports whether config and remote, two normalized elements with edits between
// them, are one element: equal, or with the same name.
func sameElement(config, remote any, edits elementEdits) bool {
	if !edits.dropsConfigOnlyFields && len(edits.changes) == 0 {
		return true
	}
	configMap, _ := config.(map[string]any)
	remoteMap, _ := remote.(map[string]any)
	return configMap["name"] != nil && reflect.DeepEqual(configMap["name"], remoteMap["name"])
}

// takesPlaintextCredential reports whether value, the remote value at path, is in or holds an
// object that takes a credential in a *_plaintext field, such as an external model's
// openai_config. The API never returns such a field, and which credentials the object needs
// depends on how it authenticates, so whether it can be deployed as the API returns it cannot be
// told.
func takesPlaintextCredential(resourceKey string, path *structpath.PathNode, value any) bool {
	resourceType := config.GetResourceTypeFromKey(resourceKey)
	for _, rc := range []*dresources.ResourceLifecycleConfig{
		dresources.GetResourceConfig(resourceType),
		dresources.GetGeneratedResourceConfig(resourceType),
	} {
		for _, rule := range rc.IgnoreRemoteChanges {
			key, ok := rule.Field.StringKey()
			if !ok || !strings.HasSuffix(key, "_plaintext") {
				continue
			}
			parent := rule.Field.Parent()
			if path.HasPatternPrefix(parent) {
				return true
			}
			if !isNestedPattern(path, parent) {
				continue
			}
			for _, object := range valuesAt(value, parent.AsSlice()[path.Len():]) {
				if _, ok := object.(map[string]any); ok {
					return true
				}
			}
		}
	}
	return false
}

// valuesAt returns the values that pattern, the components of a pattern below value, names in
// value, a normalized value.
func valuesAt(value any, pattern []*structpath.PatternNode) []any {
	if len(pattern) == 0 {
		return []any{value}
	}
	var values []any
	switch v := value.(type) {
	case map[string]any:
		if key, ok := pattern[0].StringKey(); ok {
			if child, ok := v[key]; ok {
				values = valuesAt(child, pattern[1:])
			}
		}
	case []any:
		if pattern[0].BracketStar() {
			for _, element := range v {
				values = append(values, valuesAt(element, pattern[1:])...)
			}
		}
	}
	return values
}

// named reports whether every element of list, a normalized list, has a name.
func named(list []any) bool {
	for _, element := range list {
		if m, _ := element.(map[string]any); m["name"] == nil {
			return false
		}
	}
	return true
}

// countValues returns how many values value, a normalized value, holds, and at least one.
func countValues(value any) int {
	count := 0
	switch v := value.(type) {
	case map[string]any:
		for _, val := range v {
			count += countValues(val)
		}
	case []any:
		for _, val := range v {
			count += countValues(val)
		}
	}
	return max(count, 1)
}

// editElement returns the changes that turn config, a config element at path, into remote,
// with the lifecycle rules applied to each, as the plan would report them.
func editElement(resourceKey string, path *structpath.PathNode, config, remote any, owner, namePrefix string, gitSource bool) (elementEdits, error) {
	var edits elementEdits
	namePath := structpath.NewStringKey(path, "name").String()
	err := diffNormalized(path, config, remote, func(path *structpath.PathNode, config, remote any) error {
		change, err := convertPlanChange(resourceKey, path.String(), &deployplan.ChangeDesc{Action: deployplan.Update, Old: config, New: config, Remote: remote}, owner, namePrefix, gitSource)
		// remote is normalized, which keeps a zero only where the remote sets it.
		if err == nil && change != nil && change.Operation == OperationRemove && isZeroScalar(remote) {
			err = keepZero(change, resourceKey, path, remote, gitSource)
		}
		if change != nil && change.Operation == OperationReplace && path.String() == namePath {
			edits.renamed = true
		}
		switch {
		case err != nil:
			return err
		case change == nil:
		case change.dropsConfigOnlyFields, takesPlaintextCredential(resourceKey, path, change.Value):
			edits.dropsConfigOnlyFields = true
		case change.elements != nil:
			edits.changes = append(edits.changes, change.elements...)
		default:
			edits.changes = append(edits.changes, elementChange{path: path.String(), change: change})
		}
		return nil
	})
	return edits, err
}

// diffNormalized calls report for each value that differs between config and remote, two
// normalized values at path. It compares maps by key and lists of the same length by
// position, as the plan does for a list it has no key for.
func diffNormalized(path *structpath.PathNode, config, remote any, report func(path *structpath.PathNode, config, remote any) error) error {
	configMap, isMap := config.(map[string]any)
	remoteMap, remoteIsMap := remote.(map[string]any)
	if isMap && remoteIsMap {
		keys := maps.Clone(configMap)
		maps.Copy(keys, remoteMap)
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			if err := diffNormalized(structpath.NewStringKey(path, key), configMap[key], remoteMap[key], report); err != nil {
				return err
			}
		}
		return nil
	}
	configList, isList := config.([]any)
	remoteList, remoteIsList := remote.([]any)
	if isList && remoteIsList && len(configList) == len(remoteList) {
		for i := range configList {
			if err := diffNormalized(structpath.NewIndex(path, i), configList[i], remoteList[i], report); err != nil {
				return err
			}
		}
		return nil
	}
	if reflect.DeepEqual(config, remote) {
		return nil
	}
	return report(path, config, remote)
}
