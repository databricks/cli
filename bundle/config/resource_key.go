package config

import "strings"

// ResourceKey wraps a resource key (e.g. "resources.jobs.my_job" or
// "resources.jobs.my_job.permissions") for use as an error argument. It formats
// as the full key, so error messages are unchanged, but it reports only its
// resource type to telemetry — the resource name is user-authored and therefore
// PII, while the type is a value the CLI itself defines.
//
// Pass it wherever a resource key is interpolated into a safeerr error:
//
//	safeerr.Errorf("%s: SaveState: %w", config.ResourceKey(node), err)
//	  message:  resources.jobs.my_job: SaveState: ...
//	  template: jobs.*: SaveState: %w
type ResourceKey string

func (k ResourceKey) String() string {
	return string(k)
}

// SafeString implements safeerr.SafeStringer, standing in for the key with its
// name replaced by "*". A key this package cannot parse reports nothing beyond
// the redaction marker, since an unrecognized shape may be anything at all.
func (k ResourceKey) SafeString() string {
	resourceType := GetResourceTypeFromKey(string(k))
	if resourceType == "" {
		return "*"
	}

	// GetResourceTypeFromKey collapses a sub-resource into "<group>.<kind>"
	// (e.g. "jobs.permissions"), but in the key itself the kind trails the
	// name. Rebuild the key's own shape so the stand-in reads like the value.
	// The "resources." prefix is dropped: every key carries it, so it is noise.
	group, kind, hasKind := strings.Cut(resourceType, ".")

	// GetResourceTypeFromKey reads the group straight out of the key without
	// checking it, so a key of an unexpected shape would put its second segment
	// in a telemetry field. Report only a group this package defines.
	if _, ok := SupportedResources()[group]; !ok {
		return "*"
	}

	if hasKind {
		return group + ".*." + kind
	}
	return group + ".*"
}

// ResourceGroupName wraps a resource group (e.g. "jobs") taken from user input, such
// as a ${resources.<group>...} reference, for use as an error argument. It
// formats as itself but reports only a group this package defines to telemetry.
type ResourceGroupName string

func (g ResourceGroupName) String() string {
	return string(g)
}

// SafeString implements safeerr.SafeStringer.
func (g ResourceGroupName) SafeString() string {
	if _, ok := SupportedResources()[string(g)]; !ok {
		return "*"
	}
	return string(g)
}
