package rules

import "github.com/databricks/cli/bundle/config"

// The artifacts_dynamic_version preset gives every whl artifact a dynamic version. The other
// artifacts keep their setting, and so does every artifact when the preset is off.
//
//spec:rewrite artifacts.*.dynamic_version
//spec:arg artifactType artifacts.*.type
//spec:arg presetEnabled presets.artifacts_dynamic_version
func artifactDynamicVersion(value *bool, valuePresent bool, artifactType config.ArtifactType, presetEnabled bool) *bool {
	if !presetEnabled || artifactType != "whl" {
		return value
	}
	return new(true)
}
