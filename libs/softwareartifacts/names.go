package softwareartifacts

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/cmdio"
)

const (
	maxImageRepositoryLength = 255
	maxImageTagLength        = 128
)

var (
	// DAR uses the OCI repository-component grammar without dots or slashes,
	// which are forbidden in Unity Catalog names.
	artifactNamePattern = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z0-9]+((_|__|-+)[a-z0-9]+)*$`) })
	imageTagPattern     = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`) })
)

// NameOptions holds the source image and the destination names as the user gave them.
type NameOptions struct {
	Source  string
	Catalog string
	Schema  string
	// Artifact is ARTIFACT[:TAG]. When empty, it defaults to the name and tag of Source.
	Artifact string
}

// Names holds a source image and a destination that follow the DAR naming rules.
type Names struct {
	Source   string
	Catalog  string
	Schema   string
	Artifact string
	Tag      string
}

// ResolveNames fills in missing inputs and validates the full Unity Catalog destination.
func ResolveNames(ctx context.Context, opts NameOptions) (Names, error) {
	source, err := promptValue(ctx, opts.Source, "Source image", "", "--source")
	if err != nil {
		return Names{}, err
	}
	catalog, err := promptValue(ctx, opts.Catalog, "Unity Catalog catalog", "", "--catalog")
	if err != nil {
		return Names{}, err
	}
	if !artifactNamePattern().MatchString(catalog) {
		return Names{}, fmt.Errorf("invalid catalog %q: use lowercase letters and digits separated by one or two underscores or one or more hyphens", catalog)
	}
	schema, err := promptValue(ctx, opts.Schema, "Unity Catalog schema", "", "--schema")
	if err != nil {
		return Names{}, err
	}
	if !artifactNamePattern().MatchString(schema) {
		return Names{}, fmt.Errorf("invalid schema %q: use lowercase letters and digits separated by one or two underscores or one or more hyphens", schema)
	}

	defaultArtifact, defaultTag := sourceImageDefaults(source)
	artifact, tag, err := resolveArtifactAndTag(ctx, opts.Artifact, defaultArtifact, defaultTag)
	if err != nil {
		return Names{}, err
	}
	// Docker limits the repository path, including both dots but excluding the registry and tag.
	if len(catalog)+len(schema)+len(artifact)+2 > maxImageRepositoryLength {
		return Names{}, fmt.Errorf("invalid image repository name: catalog.schema.artifact must be %d characters or less", maxImageRepositoryLength)
	}

	return Names{
		Source:   source,
		Catalog:  catalog,
		Schema:   schema,
		Artifact: artifact,
		Tag:      tag,
	}, nil
}

// promptValue prompts for a missing value or uses its default when prompting is unavailable.
func promptValue(ctx context.Context, value, label, defaultValue, flag string) (string, error) {
	if value != "" {
		return value, nil
	}
	if !cmdio.IsPromptSupported(ctx) {
		if defaultValue != "" {
			return defaultValue, nil
		}
		return "", fmt.Errorf("%s is required when prompting is unavailable", flag)
	}
	value, err := cmdio.Ask(ctx, label, defaultValue)
	if err != nil {
		return "", err
	}
	if value == "" {
		return "", fmt.Errorf("%s is required", flag)
	}
	return value, nil
}

// resolveArtifactAndTag resolves the destination artifact and tag, then validates their naming rules.
func resolveArtifactAndTag(ctx context.Context, image, defaultArtifact, defaultTag string) (string, string, error) {
	artifact := image
	tag := defaultTag
	if image == "" {
		var err error
		artifact, err = promptValue(ctx, "", "Artifact name", defaultArtifact, "--artifact")
		if err != nil {
			return "", "", err
		}
		if cmdio.IsPromptSupported(ctx) {
			tag, err = cmdio.Ask(ctx, "Tag", defaultTag)
			if err != nil {
				return "", "", err
			}
		}
	} else if before, after, found := strings.Cut(image, ":"); found {
		artifact = before
		tag = after
	}

	if !artifactNamePattern().MatchString(artifact) {
		return "", "", fmt.Errorf("invalid artifact name %q: use lowercase letters and digits separated by one or two underscores or one or more hyphens", artifact)
	}
	if tag == "" {
		tag = "latest"
	}
	if len(tag) > maxImageTagLength {
		return "", "", fmt.Errorf("invalid image tag: must be %d characters or less", maxImageTagLength)
	}
	if !imageTagPattern().MatchString(tag) {
		return "", "", fmt.Errorf("invalid image tag %q", tag)
	}
	return artifact, tag, nil
}

// sourceImageDefaults extracts artifact/tag defaults, leaving the artifact empty when its name is invalid.
func sourceImageDefaults(source string) (string, string) {
	source, _, _ = strings.Cut(source, "@")
	repository := source
	tag := "latest"
	lastSlash := strings.LastIndex(source, "/")
	if lastColon := strings.LastIndex(source, ":"); lastColon > lastSlash {
		repository = source[:lastColon]
		tag = source[lastColon+1:]
	}
	artifact := repository[strings.LastIndex(repository, "/")+1:]
	if !artifactNamePattern().MatchString(artifact) {
		artifact = ""
	}
	return artifact, tag
}
