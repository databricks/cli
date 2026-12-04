package configsync

import (
	"maps"
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle/deployplan"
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
}

// alignElements writes a list the config and the remote both hold, which the plan reports as
// a whole, as changes to its elements, so the fields only the config sets in them stay. It
// keeps as many elements as it can as the file writes them, those both sides hold, and then
// takes the fewest edits: an element changed in the UI is changed field by field, as the plan
// does for a list of the same length, when that takes fewer edits than removing it and adding
// the new one, and the rest are removed, or added before the config element they precede. It
// reports false when the value is not a list.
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
		edits[i] = make([]elementEdits, len(remote))
		for j := range remote {
			edits[i][j], err = editElement(resourceKey, structpath.NewIndex(listPath, i), config[i], remote[j], owner, namePrefix, gitSource)
			if err != nil {
				return nil, false, err
			}
		}
	}

	// cost[i][j] is the cheapest way to turn config[i:] into remote[j:]. Every element that is
	// not left as it is costs perElement, more than all edits together, so the cheapest way
	// keeps the most elements. Then a field change costs one, and a removed or added element
	// its number of values.
	perElement := 1
	for _, value := range slices.Concat(config, remote) {
		perElement += countValues(value)
	}
	removeCost := func(i int) int { return perElement + countValues(config[i]) }
	addCost := func(j int) int { return perElement + countValues(remote[j]) }
	pairCost := func(i, j int) (int, bool) {
		switch {
		case edits[i][j].dropsConfigOnlyFields:
			return 0, false
		case len(edits[i][j].changes) == 0:
			return 0, true
		default:
			return 2*perElement + len(edits[i][j].changes), true
		}
	}
	cost := make([][]int, len(config)+1)
	for i := range cost {
		cost[i] = make([]int, len(remote)+1)
	}
	for i := len(config); i >= 0; i-- {
		for j := len(remote); j >= 0; j-- {
			switch {
			case i == len(config) && j == len(remote):
			case i == len(config):
				cost[i][j] = cost[i][j+1] + addCost(j)
			case j == len(remote):
				cost[i][j] = cost[i+1][j] + removeCost(i)
			default:
				cost[i][j] = min(cost[i+1][j]+removeCost(i), cost[i][j+1]+addCost(j))
				if pair, ok := pairCost(i, j); ok {
					cost[i][j] = min(cost[i][j], cost[i+1][j+1]+pair)
				}
			}
		}
	}
	paired := func(i, j int) bool {
		if i == len(config) || j == len(remote) {
			return false
		}
		pair, ok := pairCost(i, j)
		return ok && cost[i][j] == cost[i+1][j+1]+pair
	}

	// Edits inside elements come first, while the config indices still hold, then removals,
	// then additions in the remote's order.
	var fields, removed, added []elementChange
	i, j := 0, 0
	for i < len(config) || j < len(remote) {
		switch {
		case paired(i, j):
			fields = append(fields, edits[i][j].changes...)
			i++
			j++
		case i < len(config) && cost[i][j] == cost[i+1][j]+removeCost(i):
			removed = append(removed, elementChange{
				path:   structpath.NewIndex(listPath, i).String(),
				change: &ConfigChangeDesc{Operation: OperationRemove},
			})
			i++
		default:
			elementPath := structpath.NewIndex(listPath, i).String()
			change, err := convertPlanChange(resourceKey, elementPath, &deployplan.ChangeDesc{Action: deployplan.Update, Remote: remote[j]}, owner, namePrefix, gitSource)
			if err != nil {
				return nil, false, err
			}
			if change != nil {
				added = append(added, elementChange{path: elementPath, change: change})
			}
			j++
		}
	}
	return slices.Concat(fields, removed, added), true, nil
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
	err := diffNormalized(path, config, remote, func(path *structpath.PathNode, config, remote any) error {
		change, err := convertPlanChange(resourceKey, path.String(), &deployplan.ChangeDesc{Action: deployplan.Update, Old: config, New: config, Remote: remote}, owner, namePrefix, gitSource)
		switch {
		case err != nil:
			return err
		case change == nil:
		case change.dropsConfigOnlyFields:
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
// normalized values at path. Like the plan, it compares maps by key and lists of the same
// length by position.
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
