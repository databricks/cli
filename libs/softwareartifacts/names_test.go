package softwareartifacts

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveNamesRequiresFlagsWithoutPrompt(t *testing.T) {
	_, err := resolveNames(cmdio.MockDiscard(t.Context()), Options{})
	assert.ErrorContains(t, err, "--source is required when prompting is unavailable")
}

func TestResolveNamesDefaults(t *testing.T) {
	tests := []struct {
		name    string
		opts    Options
		want    names
		wantErr string
	}{
		{
			name: "artifact and tag from source",
			opts: Options{Source: "registry.example.test:5000/nvidia/cuda:13.4.1", Catalog: "main", Schema: "training"},
			want: names{source: "registry.example.test:5000/nvidia/cuda:13.4.1", catalog: "main", schema: "training", artifact: "cuda", tag: "13.4.1"},
		},
		{
			name: "untagged source",
			opts: Options{Source: "nvidia/cuda", Catalog: "main", Schema: "training"},
			want: names{source: "nvidia/cuda", catalog: "main", schema: "training", artifact: "cuda", tag: "latest"},
		},
		{
			name: "tag from artifact",
			opts: Options{Source: "nvidia/cuda:13.4.1", Catalog: "main", Schema: "training", Artifact: "trainer:1.4"},
			want: names{source: "nvidia/cuda:13.4.1", catalog: "main", schema: "training", artifact: "trainer", tag: "1.4"},
		},
		{
			name: "tag from source when artifact has none",
			opts: Options{Source: "nvidia/cuda:13.4.1", Catalog: "main", Schema: "training", Artifact: "trainer"},
			want: names{source: "nvidia/cuda:13.4.1", catalog: "main", schema: "training", artifact: "trainer", tag: "13.4.1"},
		},
		{
			name:    "missing catalog",
			opts:    Options{Source: "nvidia/cuda:13.4.1", Schema: "training"},
			wantErr: "--catalog is required when prompting is unavailable",
		},
		{
			name:    "missing schema",
			opts:    Options{Source: "nvidia/cuda:13.4.1", Catalog: "main"},
			wantErr: "--schema is required when prompting is unavailable",
		},
		{
			name:    "invalid default artifact",
			opts:    Options{Source: "team/image.with-dot:v1", Catalog: "main", Schema: "training"},
			wantErr: "--artifact is required when prompting is unavailable",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveNames(cmdio.MockDiscard(t.Context()), tt.opts)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestResolveNamesValidatesCatalogAndSchema(t *testing.T) {
	tests := []struct {
		name    string
		catalog string
		schema  string
		want    string
	}{
		{name: "hyphens", catalog: "my-catalog", schema: "my-schema"},
		{name: "double underscores", catalog: "my__catalog", schema: "my__schema"},
		{name: "repeated hyphens", catalog: "my---catalog", schema: "my---schema"},
		{name: "uppercase catalog", catalog: "Main", schema: "training", want: "invalid catalog"},
		{name: "leading hyphen", catalog: "-catalog", schema: "training", want: "invalid catalog"},
		{name: "mixed separators", catalog: "main", schema: "team_-training", want: "invalid schema"},
		{name: "triple underscore", catalog: "main", schema: "team___training", want: "invalid schema"},
		{name: "uppercase schema", catalog: "main", schema: "Training", want: "invalid schema"},
		{name: "dotted schema", catalog: "main", schema: "team.training", want: "invalid schema"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveNames(cmdio.MockDiscard(t.Context()), Options{
				Source:   "example/image:v1",
				Catalog:  tt.catalog,
				Schema:   tt.schema,
				Artifact: "artifact:v1",
			})
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func TestResolveNamesRepositoryLength(t *testing.T) {
	for _, tt := range []struct {
		name      string
		catalog   string
		schema    string
		artifact  string
		wantError bool
	}{
		{name: "255 character repository", catalog: "main", schema: "training", artifact: strings.Repeat("a", 241)},
		{name: "256 character repository", catalog: "main", schema: "training", artifact: strings.Repeat("a", 242), wantError: true},
		{name: "255 character artifact exceeds repository limit", catalog: "main", schema: "training", artifact: strings.Repeat("a", 255), wantError: true},
		{name: "catalog counts toward limit", catalog: strings.Repeat("c", 255), schema: "s", artifact: "a", wantError: true},
		{name: "schema counts toward limit", catalog: "c", schema: strings.Repeat("s", 255), artifact: "a", wantError: true},
		{name: "tag excluded from repository length", catalog: "main", schema: "training", artifact: strings.Repeat("a", 241) + ":" + strings.Repeat("t", 128)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveNames(cmdio.MockDiscard(t.Context()), Options{
				Source:   "example/image:v1",
				Catalog:  tt.catalog,
				Schema:   tt.schema,
				Artifact: tt.artifact,
			})
			if tt.wantError {
				require.ErrorContains(t, err, "catalog.schema.artifact must be 255 characters or less")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestResolveArtifactAndTagValidation(t *testing.T) {
	tests := []struct {
		name  string
		image string
		want  string
	}{
		{name: "slash", image: "team/artifact:v1", want: "invalid artifact name"},
		{name: "dot", image: "artifact.name:v1", want: "invalid artifact name"},
		{name: "uppercase artifact", image: "Artifact:v1", want: "invalid artifact name"},
		{name: "leading separator", image: "_artifact:v1", want: "invalid artifact name"},
		{name: "trailing separator", image: "artifact-:v1", want: "invalid artifact name"},
		{name: "three underscores", image: "artifact___name:v1", want: "invalid artifact name"},
		{name: "space", image: "artifact:bad tag", want: "invalid image tag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := resolveArtifactAndTag(cmdio.MockDiscard(t.Context()), tt.image, "", "latest")
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func TestResolveArtifactAndTagLength(t *testing.T) {
	tests := []struct {
		name      string
		image     string
		wantError string
	}{
		{name: "128 character tag", image: "artifact:" + strings.Repeat("a", 128)},
		{name: "129 character tag", image: "artifact:" + strings.Repeat("a", 129), wantError: "invalid image tag: must be 128 characters or less"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := resolveArtifactAndTag(cmdio.MockDiscard(t.Context()), tt.image, "", "latest")
			if tt.wantError == "" {
				require.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantError)
		})
	}
}

func TestSourceImageDefaults(t *testing.T) {
	tests := []struct {
		source       string
		wantArtifact string
		wantTag      string
	}{
		{source: "nvidia/cuda:13.4.1", wantArtifact: "cuda", wantTag: "13.4.1"},
		{source: "registry.example.test:5000/team/image", wantArtifact: "image", wantTag: "latest"},
		{source: "team/image.with-dot:v1", wantArtifact: "", wantTag: "v1"},
		{source: "team/image@sha256:abc123", wantArtifact: "image", wantTag: "latest"},
		{source: "team/image:v1@sha256:abc123", wantArtifact: "image", wantTag: "v1"},
	}
	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			artifact, tag := sourceImageDefaults(tt.source)
			assert.Equal(t, tt.wantArtifact, artifact)
			assert.Equal(t, tt.wantTag, tag)
		})
	}
}

func TestResolveArtifactAndTagAcceptsSupportedSeparators(t *testing.T) {
	for _, artifact := range []string{"artifact_name", "artifact__name", "artifact---name"} {
		t.Run(artifact, func(t *testing.T) {
			gotArtifact, gotTag, err := resolveArtifactAndTag(cmdio.MockDiscard(t.Context()), artifact+":Tag_1.2-rc", "", "latest")
			require.NoError(t, err)
			assert.Equal(t, artifact, gotArtifact)
			assert.Equal(t, "Tag_1.2-rc", gotTag)
		})
	}
}

func TestResolveNamesPrompts(t *testing.T) {
	tests := []struct {
		name        string
		opts        Options
		stdin       string
		want        names
		wantPrompts string
		wantErr     string
	}{
		{
			name:  "missing values are asked and defaults accepted",
			stdin: "nvidia/cuda:13.4.1\nmain\ntraining\n\n\n",
			want: names{
				source:   "nvidia/cuda:13.4.1",
				catalog:  "main",
				schema:   "training",
				artifact: "cuda",
				tag:      "13.4.1",
			},
			wantPrompts: "Source image: Unity Catalog catalog: Unity Catalog schema: Artifact name [cuda]: Tag [13.4.1]: ",
		},
		{
			name: "answers replace the defaults",
			opts: Options{
				Source:  "nvidia/cuda:13.4.1",
				Catalog: "main",
				Schema:  "training",
			},
			stdin: "trainer\nv2\n",
			want: names{
				source:   "nvidia/cuda:13.4.1",
				catalog:  "main",
				schema:   "training",
				artifact: "trainer",
				tag:      "v2",
			},
			wantPrompts: "Artifact name [cuda]: Tag [13.4.1]: ",
		},
		{
			name: "invalid default artifact is asked with no default",
			opts: Options{
				Source:  "team/image.with-dot:v1",
				Catalog: "main",
				Schema:  "training",
			},
			stdin: "image\n\n",
			want: names{
				source:   "team/image.with-dot:v1",
				catalog:  "main",
				schema:   "training",
				artifact: "image",
				tag:      "v1",
			},
			wantPrompts: "Artifact name: Tag [v1]: ",
		},
		{
			name: "values from flags are not asked",
			opts: Options{
				Source:   "nvidia/cuda:13.4.1",
				Catalog:  "main",
				Schema:   "training",
				Artifact: "trainer:v2",
			},
			want: names{
				source:   "nvidia/cuda:13.4.1",
				catalog:  "main",
				schema:   "training",
				artifact: "trainer",
				tag:      "v2",
			},
		},
		{
			name:        "empty answer for a required value",
			stdin:       "\n",
			wantPrompts: "Source image: ",
			wantErr:     "--source is required",
		},
		{
			name: "empty answer for an invalid default artifact",
			opts: Options{
				Source:  "team/image.with-dot:v1",
				Catalog: "main",
				Schema:  "training",
			},
			stdin:       "\n",
			wantPrompts: "Artifact name: ",
			wantErr:     "--artifact is required",
		},
		{
			name: "answers follow the naming rules",
			opts: Options{
				Source: "nvidia/cuda:13.4.1",
			},
			stdin:       "Main\n",
			wantPrompts: "Unity Catalog catalog: ",
			wantErr:     `invalid catalog "Main": use lowercase letters and digits separated by one or two underscores or one or more hyphens`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(tt.stdin), io.Discard, &stderr, cmdio.TestOptions{PromptSupported: true}))
			got, err := resolveNames(ctx, tt.opts)
			assert.Equal(t, tt.wantPrompts, stderr.String())
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestResolveNamesPromptsOnlyWhenStdinAndStderrAreTerminals(t *testing.T) {
	tests := []struct {
		name string
		opts cmdio.TestOptions
	}{
		{
			name: "stdin only",
			opts: cmdio.TestOptions{StdinTTY: true},
		},
		{
			name: "stderr only",
			opts: cmdio.TestOptions{StderrTTY: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader("nvidia/cuda:13.4.1\n"), io.Discard, &stderr, tt.opts))
			_, err := resolveNames(ctx, Options{})
			assert.EqualError(t, err, "--source is required when prompting is unavailable")
			assert.Empty(t, stderr.String())
		})
	}
}

func TestResolveNamesReturnsWhenContextIsCanceledDuringPrompt(t *testing.T) {
	for _, tt := range []struct {
		name     string
		opts     Options
		answers  string
		cancelAt string
	}{
		{
			name:     "value prompt",
			cancelAt: "Source image",
		},
		{
			name:     "tag prompt",
			opts:     Options{Source: "nvidia/cuda:13.4.1", Catalog: "main", Schema: "training"},
			answers:  "trainer\n",
			cancelAt: "Tag",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdin, stdinWriter := io.Pipe()
			t.Cleanup(func() { assert.NoError(t, stdinWriter.Close()) })
			ctx, cancel := context.WithCancel(t.Context())
			// The prompt cancels the context when it is written, while the read of the answer still waits.
			stderr := cancelOnWrite{prefix: tt.cancelAt, cancel: cancel}
			ctx = cmdio.InContext(ctx, cmdio.NewTestIOWith(io.MultiReader(strings.NewReader(tt.answers), stdin), io.Discard, stderr, cmdio.TestOptions{PromptSupported: true}))

			_, err := resolveNames(ctx, tt.opts)
			assert.ErrorIs(t, err, context.Canceled)
		})
	}
}

type cancelOnWrite struct {
	prefix string
	cancel context.CancelFunc
}

func (c cancelOnWrite) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte(c.prefix)) {
		c.cancel()
	}
	return len(p), nil
}
