package dresources

import (
	"encoding/json"
	"slices"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
)

// MLflow experiments and registered models take tags only on create; an existing resource's tags
// are changed one key per call (set, and for models delete). The tags slice is keyed by "key", so
// a changed tag shows up in the plan under tags[key='...'], and a change from or to no tags at all
// as a change of the whole tags field.

// skipUnmanagedTag leaves alone the tags the config doesn't declare: tags the backend adds
// (mlflow.ownerId and others on experiments) and tags users or MLflow clients set out of band.
// Such a tag shows up as a change with neither old nor new value; so does the whole tags field
// when the config has no tags.
func skipUnmanagedTag(path *structpath.PathNode, change *ChangeDesc) bool {
	if !path.HasPrefix(pathTags) {
		return false
	}
	if change.Action == deployplan.Skip || change.Old != nil || change.New != nil {
		return false
	}
	change.Action = deployplan.Skip
	change.Reason = deployplan.ReasonUnmanaged
	return true
}

// isTagRemoval reports whether the change removes a tag, or all tags, from the config.
func isTagRemoval(path *structpath.PathNode, change *ChangeDesc) bool {
	return path.HasPrefix(pathTags) && path.Len() <= 2 && change.Old != nil && change.New == nil
}

// hasTagChange reports whether the plan changes any tag.
func hasTagChange(changes deployplan.Changes) bool {
	for pathString, change := range changes {
		if change.Action != deployplan.Skip && parseTagPath(pathString) != nil {
			return true
		}
	}
	return false
}

// hasNonTagChange reports whether the plan changes any field other than tags.
func hasNonTagChange(changes deployplan.Changes) bool {
	for pathString, change := range changes {
		if change.Action != deployplan.Skip && parseTagPath(pathString) == nil {
			return true
		}
	}
	return false
}

// parseTagPath returns the parsed path if it is under tags, nil otherwise.
func parseTagPath(pathString string) *structpath.PathNode {
	path, err := structpath.ParsePath(pathString)
	if err != nil || !path.HasPrefix(pathTags) {
		return nil
	}
	return path
}

// removedTagKeys returns the sorted keys of the tags the plan removes from the config. Old holds
// one tag or the whole list; it is a typed value in a fresh plan and decoded JSON in a plan read
// from a file, so it is read back through JSON.
func removedTagKeys(changes deployplan.Changes) ([]string, error) {
	var keys []string
	for pathString, change := range changes {
		path := parseTagPath(pathString)
		if change.Action == deployplan.Skip || path == nil || !isTagRemoval(path, change) {
			continue
		}
		oldKeys, err := tagKeysOf(change.Old)
		if err != nil {
			return nil, err
		}
		for _, key := range oldKeys {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	slices.Sort(keys)
	return keys, nil
}

type tagKeyOnly struct {
	Key string `json:"key"`
}

func tagKeysOf(value any) ([]string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var tags []tagKeyOnly
	if len(raw) > 0 && raw[0] == '[' {
		err = json.Unmarshal(raw, &tags)
	} else {
		var tag tagKeyOnly
		err = json.Unmarshal(raw, &tag)
		tags = append(tags, tag)
	}
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(tags))
	for _, tag := range tags {
		keys = append(keys, tag.Key)
	}
	return keys, nil
}
