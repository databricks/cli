package dresources

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// MLflow experiments and registered models take tags only on create; an existing resource's tags
// are changed one key per call (set, and for models delete). The tags slice is keyed by "key", so
// a changed tag shows up in the plan under tags[key='...'], and a change from or to no tags at all
// as a change of the whole tags field.

// skipUnmanagedTag leaves alone the tags the config doesn't declare: tags the backend adds
// (mlflow.ownerId and others on experiments) and tags users or MLflow clients set out of band.
// Such a tag shows up as a change with neither old nor new value.
//
// It also drops the change of the whole tags field when the state has no tags and the remote
// has some: the per-key changes then carry the real actions, and the whole-field change would
// only repeat them (or, with "tags: []" or a tag already on the resource, ask for an update that
// has nothing to do).
func skipUnmanagedTag(path *structpath.PathNode, change *ChangeDesc) bool {
	if !path.HasPrefix(pathTags) || change.Action == deployplan.Skip {
		return false
	}
	switch path.Len() {
	case 1:
		if !isEmptyList(change.Old) {
			return false
		}
		if isEmptyList(change.New) {
			change.Action = deployplan.Skip
			change.Reason = deployplan.ReasonUnmanaged
			return true
		}
		if !isEmptyList(change.Remote) {
			change.Reason = deployplan.ReasonDrop
			return true
		}
	case 2:
		// Deeper paths are fields of a declared tag: tags[key='x'].value is nil on both sides
		// when the config sets value "" (dropped as empty), and drift on it is not unmanaged.
		if change.Old == nil && change.New == nil {
			change.Action = deployplan.Skip
			change.Reason = deployplan.ReasonUnmanaged
			return true
		}
	}
	return false
}

func isEmptyList(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	return v.Kind() == reflect.Slice && v.Len() == 0
}

// skipTagRemoval leaves an experiment tag removed from the config, or all of them, on the
// experiment and warns about it: on Databricks, experiments/delete-experiment-tag returns "No API
// found", and the Go SDK has no call to delete an experiment tag.
func skipTagRemoval(ctx context.Context, path *structpath.PathNode, change *ChangeDesc, resource func() string) bool {
	if change.Action == deployplan.Skip || !isTagRemoval(path, change) {
		return false
	}
	change.Action = deployplan.Skip
	change.Reason = deployplan.ReasonKeptOnResource
	what := "Tags removed from the config stay"
	if _, key, ok := path.KeyValue(); ok {
		what = fmt.Sprintf("Tag %q was removed from the config but stays", key)
	}
	logdiag.LogDiag(ctx, diag.Warningf("%s on %s: the API has no call to delete experiment tags", what, resource())[0])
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

// setChangedTags calls set for every desired tag whose value differs from the remote one. When the
// config repeats a key, the last value wins, so successive deploys don't alternate between them.
func setChangedTags[T any](desired, remote []T, keyValue func(T) (string, string), set func(key, value string) error) error {
	remoteValues := make(map[string]string, len(remote))
	for _, tag := range remote {
		key, value := keyValue(tag)
		remoteValues[key] = value
	}
	desiredValues := make(map[string]string, len(desired))
	var keys []string
	for _, tag := range desired {
		key, value := keyValue(tag)
		if _, ok := desiredValues[key]; !ok {
			keys = append(keys, key)
		}
		desiredValues[key] = value
	}
	for _, key := range keys {
		if value, ok := remoteValues[key]; ok && value == desiredValues[key] {
			continue
		}
		err := set(key, desiredValues[key])
		if err != nil {
			return err
		}
	}
	return nil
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
