package aircmd

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/common/environment"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordedImageCommand struct {
	executable string
	args       []string
}

func newImagePushTestCommand(t *testing.T, profile string) (*cobra.Command, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, strings.NewReader(""), stdout, stderr, "", ""))
	ctx = cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{Config: &config.Config{Profile: profile}})
	cmd := &cobra.Command{Use: "push"}
	cmd.SetContext(ctx)
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	return withOutput(cmd, flags.OutputText), stdout, stderr
}

func TestRunImagePushTagsAndPushesLocalImage(t *testing.T) {
	cmd, stdout, stderr := newImagePushTestCommand(t, "workspace")
	var commands []recordedImageCommand
	deps := imagePushDeps{
		configureDocker: func(_ context.Context, profile string) (string, error) {
			assert.Equal(t, "workspace", profile)
			return "123.container.us-west-2.cloud.databricks.test", nil
		},
		lookPath: func(name string) (string, error) {
			assert.Equal(t, "docker", name)
			return "/usr/bin/docker", nil
		},
		runCommand: func(_ context.Context, _ io.Reader, out, _ io.Writer, executable string, args ...string) error {
			commands = append(commands, recordedImageCommand{executable: executable, args: args})
			switch strings.Join(args[:2], " ") {
			case "image ls":
				_, err := io.WriteString(out, "image-id\n")
				return err
			case "image inspect":
				_, err := io.WriteString(out, fakeImageInspect("7140000000"))
				return err
			}
			return nil
		},
	}

	err := runImagePush(cmd, &imagePushOptions{
		source:   "nvidia/cuda:13.4.1",
		catalog:  "main",
		schema:   "training",
		artifact: "cuda",
	}, deps)
	require.NoError(t, err)

	target := "123.container.us-west-2.cloud.databricks.test/main.training.cuda:13.4.1"
	assert.Equal(t, []recordedImageCommand{
		{executable: "/usr/bin/docker", args: []string{"image", "ls", "--quiet", "nvidia/cuda:13.4.1"}},
		{executable: "/usr/bin/docker", args: []string{"image", "inspect", "--format", "{{.Os}}/{{.Architecture}}|{{.Size}}|{{with .Config}}{{.WorkingDir}}{{end}}", "nvidia/cuda:13.4.1"}},
		{executable: "/usr/bin/docker", args: []string{"tag", "nvidia/cuda:13.4.1", target}},
		{executable: "/usr/bin/docker", args: []string{"push", target}},
		{executable: "/usr/bin/docker", args: []string{"manifest", "inspect", "--verbose", target}},
	}, commands)
	assert.Equal(t,
		"Now you can set `environment.unity_catalog_image = main.training.cuda:13.4.1` in your YAML config and create a workload with `databricks air run -f config.yaml`.\n",
		stdout.String(),
	)
	assert.NotContains(t, stderr.String(), "Preview")
	assert.Contains(t, stderr.String(), "Pushed image")
}

// fakeImageInspect answers the docker image inspect format runImagePush uses for a linux/amd64 image.
func fakeImageInspect(sizeBytes string) string {
	return "linux/amd64|" + sizeBytes + "|\n"
}

func TestFormatImageSize(t *testing.T) {
	assert.Equal(t, "7.6 MB", formatImageSize(7_600_000))
	assert.Equal(t, "999.0 MB", formatImageSize(999_000_000))
	assert.Equal(t, "7.1 GB", formatImageSize(7_140_000_000))
}

func TestCompressedImageSize(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		size     int64
		layers   int
		platform string
		wantErr  string
	}{
		{
			name:   "image manifest",
			output: `{"Descriptor":{"platform":{"architecture":"amd64","os":"linux"}},"OCIManifest":{"layers":[{"size":2900000000},{"size":240000000}]}}`,
			size:   3_140_000_000, layers: 2,
		},
		{
			name:   "schema2 manifest without platform",
			output: `{"Descriptor":{},"SchemaV2Manifest":{"layers":[{"size":7600000}]}}`,
			size:   7_600_000, layers: 1,
		},
		{
			name: "index uses the linux/amd64 entry",
			output: `[{"Descriptor":{"platform":{"architecture":"arm64","os":"linux"}},"OCIManifest":{"layers":[{"size":1}]}},
				{"Descriptor":{"platform":{"architecture":"amd64","os":"linux"}},"OCIManifest":{"layers":[{"size":5},{"size":6},{"size":7}]}},
				{"Descriptor":{"platform":{"architecture":"unknown","os":"unknown"}},"OCIManifest":{"layers":[{"size":9}]}}]`,
			size: 18, layers: 3,
		},
		{
			name: "index uses the requested platform",
			output: `[{"Descriptor":{"platform":{"architecture":"amd64","os":"linux"}},"OCIManifest":{"layers":[{"size":5}]}},
				{"Descriptor":{"platform":{"architecture":"arm64","os":"linux"}},"OCIManifest":{"layers":[{"size":1},{"size":2}]}}]`,
			platform: "linux/arm64",
			size:     3, layers: 2,
		},
		{
			name:    "index without linux/amd64",
			output:  `[{"Descriptor":{"platform":{"architecture":"arm64","os":"linux"}},"OCIManifest":{"layers":[{"size":1}]}}]`,
			wantErr: "no linux/amd64 image manifest with layers",
		},
		{name: "not JSON", output: "no such manifest", wantErr: "invalid character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			size, layers, err := compressedImageSize([]byte(tt.output), cmp.Or(tt.platform, "linux/amd64"))
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.size, size)
			assert.Equal(t, tt.layers, layers)
		})
	}
}

func TestDARLimitationsURL(t *testing.T) {
	tests := []struct {
		cloud environment.Cloud
		want  string
	}{
		{
			cloud: environment.CloudAWS,
			want:  "https://docs.databricks.com/aws/en/artifact-registry/index.md#limitations",
		},
		{
			cloud: environment.CloudAzure,
			want:  "https://learn.microsoft.com/azure/databricks/artifact-registry/?accept=text/markdown#limitations",
		},
		{
			cloud: environment.CloudGCP,
			want:  "https://docs.databricks.com/gcp/en/artifact-registry/index.md#limitations",
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.cloud), func(t *testing.T) {
			assert.Equal(t, tt.want, darLimitationsURL(&config.Config{Cloud: tt.cloud}))
		})
	}
}

func TestRegistryHostFromDockerConfigureOutput(t *testing.T) {
	output := `Configured Docker credential helper for 123.container.us-west-2.cloud.databricks.test
Updated Docker config: /tmp/docker/config.json
Installed Docker credential helper: /tmp/bin/docker-credential-databricks`

	host, err := registryHostFromDockerConfigureOutput(output)
	require.NoError(t, err)
	assert.Equal(t, "123.container.us-west-2.cloud.databricks.test", host)

	_, err = registryHostFromDockerConfigureOutput("Docker authentication configured")
	assert.ErrorContains(t, err, "did not report an Artifact Registry host")
}

func TestRunImagePushPullsMissingImage(t *testing.T) {
	cmd, _, _ := newImagePushTestCommand(t, "workspace")
	var commands []recordedImageCommand
	deps := imagePushDeps{
		configureDocker: func(context.Context, string) (string, error) {
			return "123.container.us-west-2.cloud.databricks.test", nil
		},
		lookPath: func(string) (string, error) { return "docker", nil },
		runCommand: func(_ context.Context, _ io.Reader, out, _ io.Writer, executable string, args ...string) error {
			commands = append(commands, recordedImageCommand{executable: executable, args: args})
			if args[0] == "image" && args[1] == "inspect" {
				_, err := io.WriteString(out, fakeImageInspect("7140000000"))
				return err
			}
			return nil
		},
	}

	err := runImagePush(cmd, &imagePushOptions{
		source:   "example/image:v1",
		catalog:  "main",
		schema:   "training",
		artifact: "artifact:v2",
	}, deps)
	require.NoError(t, err)

	require.Len(t, commands, 6)
	assert.Equal(t, []string{"pull", "--platform", "linux/amd64", "example/image:v1"}, commands[1].args)
}

func TestRunImagePushRequiresWorkspaceProfile(t *testing.T) {
	cmd, _, _ := newImagePushTestCommand(t, "")
	deps := imagePushDeps{}

	err := runImagePush(cmd, &imagePushOptions{
		source:   "example/image:v1",
		catalog:  "main",
		schema:   "training",
		artifact: "artifact:v1",
	}, deps)
	assert.ErrorContains(t, err, "air images push requires a workspace profile")
}

func TestImageExistsLocally(t *testing.T) {
	for _, tt := range []struct {
		name      string
		source    string
		wantQuery string
		output    string
		err       error
		want      bool
	}{
		{name: "missing", source: "team/image:v1", wantQuery: "team/image:v1"},
		{name: "present", source: "team/image:v1", wantQuery: "team/image:v1", output: "image-id\n", want: true},
		{name: "implicit latest", source: "team/image", wantQuery: "team/image:latest"},
		{name: "registry port", source: "registry.example.test:5000/team/image", wantQuery: "registry.example.test:5000/team/image:latest"},
		{name: "digest", source: "team/image@sha256:abc123", wantQuery: "team/image@sha256:abc123"},
		{name: "daemon error", source: "team/image:v1", wantQuery: "team/image:v1", err: errors.New("daemon unavailable")},
		{name: "canceled", source: "team/image:v1", wantQuery: "team/image:v1", err: context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := func(_ context.Context, _ io.Reader, out, _ io.Writer, executable string, args ...string) error {
				assert.Equal(t, "docker", executable)
				assert.Equal(t, []string{"image", "ls", "--quiet", tt.wantQuery}, args)
				_, err := io.WriteString(out, tt.output)
				require.NoError(t, err)
				return tt.err
			}
			got, err := imageExistsLocally(t.Context(), run, "docker", tt.source, io.Discard)
			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
