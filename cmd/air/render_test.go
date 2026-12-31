package aircmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// asciiPalette returns a palette for a color-less target and a function that
// renders styled output the way it reaches that target (no escape codes). On
// lipgloss v2 styles always render full color and are stripped at write time,
// so tests assert on what reaches the target.
func asciiPalette(t *testing.T) (palette, func(string) string) {
	var b strings.Builder
	p, w, _ := newPalette(cmdio.MockDiscard(t.Context()), &b)
	return p, func(s string) string {
		b.Reset()
		_, _ = io.WriteString(w, s)
		return b.String()
	}
}

// Covers the contract callers rely on: styled text written through the
// helper's writer reaches a color-less target (NO_COLOR, pipe) without escapes.
func TestNewPaletteWriterStripsColor(t *testing.T) {
	var b strings.Builder
	p, w, colorOn := newPalette(cmdio.MockDiscard(t.Context()), &b)
	assert.False(t, colorOn)

	styled := p.Green.Render("Submitted workload")
	require.Contains(t, styled, "\x1b", "lipgloss v2 styles emit SGR regardless of target")

	_, err := io.WriteString(w, styled+"\n")
	require.NoError(t, err)
	assert.Equal(t, "Submitted workload\n", b.String())
}

// A local HTTP server exercises the SDK export path without a live workspace.
func configTestClient(t *testing.T, path, content string) *databricks.WorkspaceClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.0/workspace/export" {
			assert.Equal(t, path, r.URL.Query().Get("path"))
			assert.Equal(t, "true", r.URL.Query().Get("direct_download"))
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Empty(t, body)
			_, _ = io.WriteString(w, content)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	return newTestWorkspaceClient(t, srv.URL)
}

func TestConfigYAML(t *testing.T) {
	ctx := t.Context()

	t.Run("inline parameters include the command as a block literal", func(t *testing.T) {
		task := &jobs.GenAiComputeTask{
			YamlParameters: "experiment_name: my-exp\ncompute:\n  accelerator_type: a10\n  num_accelerators: 1\ncommand: \"for i in $(seq 1 3); do echo $i; done\\n\"\n",
		}
		got, _ := configYAML(ctx, mocks.NewMockWorkspaceClient(t).WorkspaceClient, task)
		assert.Contains(t, got, "experiment_name: my-exp")
		assert.Contains(t, got, "accelerator_type: a10")
		assert.Contains(t, got, "command: |")
		assert.Contains(t, got, "  for i in $(seq 1 3); do echo $i; done")
	})

	t.Run("downloads the parameters file when there are no inline parameters", func(t *testing.T) {
		w := configTestClient(t, "/Workspace/cfg.yaml", "experiment_name: from-file\n")
		task := &jobs.GenAiComputeTask{YamlParametersFilePath: "/Workspace/cfg.yaml"}
		got, raw := configYAML(ctx, w, task)
		assert.Equal(t, "experiment_name: from-file", got)
		assert.Equal(t, "experiment_name: from-file\n", string(raw))
	})

	t.Run("falls back to a synthesized config", func(t *testing.T) {
		task := &jobs.GenAiComputeTask{
			MlflowExperimentName: "/Users/me@example.com/exp",
			Compute:              &jobs.ComputeConfig{GpuType: "a10", NumGpus: 1},
		}
		got, _ := configYAML(ctx, mocks.NewMockWorkspaceClient(t).WorkspaceClient, task)
		assert.Contains(t, got, "experiment_name: exp")
		assert.NotContains(t, got, "command")
	})
}

func TestAiRuntimeEnvironment(t *testing.T) {
	tests := []struct {
		name        string
		spec        string
		wantVersion string
		wantBase    string
		wantLabel   string
	}{
		{
			name:        "numeric version is read from environment_version",
			spec:        `{"environment_version": "6"}`,
			wantVersion: "6",
			wantLabel:   "6",
		},
		{
			name:      "databricks_ai image is read from base_environment",
			spec:      `{"base_environment": "workspace-base-environments/databricks_ai_v6"}`,
			wantBase:  "workspace-base-environments/databricks_ai_v6",
			wantLabel: "databricks_ai_v6",
		},
		{
			name:      "custom workspace base environment is read from base_environment",
			spec:      `{"base_environment": "workspace-base-environments/dbe_b849b66e-b31a-4cb5-b161-1f2b10877fb7"}`,
			wantBase:  "workspace-base-environments/dbe_b849b66e-b31a-4cb5-b161-1f2b10877fb7",
			wantLabel: "dbe_b849b66e-b31a-4cb5-b161-1f2b10877fb7",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := runGetServer(t, `{"run_id": 5, "environments": [{"environment_key": "default", "spec": `+tt.spec+`}]}`)
			version, base := aiRuntimeEnvironment(t.Context(), newTestWorkspaceClient(t, srv.URL), 5, aiRuntimeEnvironmentKey)
			assert.Equal(t, tt.wantVersion, version)
			assert.Equal(t, tt.wantBase, base)
			assert.Equal(t, tt.wantLabel, environmentLabel(version, base))
		})
	}
}

func TestDownloadConfigSizeLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		size    int
		wantNil bool
	}{
		{"at limit", maxConfigYAMLBytes, false},
		{"above limit", maxConfigYAMLBytes + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := configTestClient(t, "/Workspace/cfg.yaml", strings.Repeat("a", tc.size))
			got := downloadConfig(withQuietEnrichment(t.Context()), w, "/Workspace/cfg.yaml")
			if tc.wantNil {
				assert.Nil(t, got)
			} else {
				assert.Len(t, got, tc.size)
			}
		})
	}
}

type configCountingReader struct {
	reader    io.Reader
	bytesRead int
}

func (r *configCountingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.bytesRead += n
	return n, err
}

func TestDownloadConfigLimitsSDKResponseReads(t *testing.T) {
	for _, contentType := range []string{"application/json", "application/octet-stream"} {
		t.Run(contentType, func(t *testing.T) {
			body := &configCountingReader{reader: strings.NewReader(strings.Repeat("x", 4*maxConfigYAMLBytes))}
			// The transport simulates a large workspace export without a live service.
			transport := validationRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/api/2.0/workspace/export" {
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(body), Request: req}, nil
			})
			w := validationTestWorkspaceClientWithTransport(t, transport)
			got := downloadConfig(withQuietEnrichment(t.Context()), w, "/Workspace/cfg.yaml")
			assert.Nil(t, got)
			assert.LessOrEqual(t, body.bytesRead, maxConfigYAMLBytes+1)
		})
	}
}

func TestResolveConfigYAML(t *testing.T) {
	ctx := t.Context()

	t.Run("downloads the training config path for new runs", func(t *testing.T) {
		w := configTestClient(t, "/Workspace/run/training_config.yaml", "experiment_name: from-air\n")
		run := &jobs.Run{Tasks: []jobs.RunTask{{}}}
		data := &getData{TrainingConfigPath: "/Workspace/run/training_config.yaml"}
		got, raw := resolveConfigYAML(ctx, w, run, data)
		assert.Equal(t, "experiment_name: from-air", got)
		assert.Equal(t, "experiment_name: from-air\n", string(raw))
	})

	t.Run("falls back to the legacy task when no path is set", func(t *testing.T) {
		run := &jobs.Run{Tasks: []jobs.RunTask{{GenAiComputeTask: &jobs.GenAiComputeTask{
			MlflowExperimentName: "/Users/me@example.com/exp",
		}}}}
		got, _ := resolveConfigYAML(ctx, mocks.NewMockWorkspaceClient(t).WorkspaceClient, run, &getData{})
		assert.Contains(t, got, "experiment_name: exp")
	})

	t.Run("empty when neither source is present", func(t *testing.T) {
		run := &jobs.Run{Tasks: []jobs.RunTask{{}}}
		got, raw := resolveConfigYAML(ctx, mocks.NewMockWorkspaceClient(t).WorkspaceClient, run, &getData{})
		assert.Empty(t, got)
		assert.Nil(t, raw)
	})
}

func TestSynthConfigYAML(t *testing.T) {
	task := &jobs.GenAiComputeTask{
		MlflowExperimentName: "/Users/me@example.com/stream-latency-test",
		Compute:              &jobs.ComputeConfig{GpuType: "a10", NumGpus: 1},
	}
	// The accelerator_type uses the raw GPU type; the command is omitted because
	// it lives only in the run parameters.
	want := "experiment_name: stream-latency-test\n" +
		"compute:\n" +
		"  accelerator_type: a10\n" +
		"  num_accelerators: 1"
	assert.Equal(t, want, synthConfigYAML(task))
	assert.Empty(t, synthConfigYAML(&jobs.GenAiComputeTask{}))
}

func TestColorizeConfigLine(t *testing.T) {
	p, plain := asciiPalette(t)
	// Colorization only adds styling, so each line is preserved verbatim
	// (indentation included) regardless of its role.
	for _, line := range []string{
		"experiment_name: stream-latency-test",
		"compute:",
		"  accelerator_type: a10",
		"  num_accelerators: 1",
		"command: |",
		`  for i in $(seq 1 10); do echo "step $i"; done`,
	} {
		assert.Equal(t, line, plain(colorizeConfigLine(p, line)))
	}
}

func TestIsConfigKey(t *testing.T) {
	assert.True(t, isConfigKey("experiment_name"))
	assert.True(t, isConfigKey("num_accelerators"))
	assert.False(t, isConfigKey(""))
	assert.False(t, isConfigKey("for i in $(seq 1 10); do echo "))
	assert.False(t, isConfigKey("Command"))
}

func TestRenderBox(t *testing.T) {
	p, plain := asciiPalette(t)
	out := plain(renderBox(p, configBoxTitle, "experiment_name: stream-latency-test\ncompute:"))
	lines := strings.Split(out, "\n")

	// Title sits in the top border; corners are rounded; every row is the same width.
	assert.Contains(t, lines[0], "╭─ "+configBoxTitle+" ")
	assert.True(t, strings.HasSuffix(lines[0], "╮"))
	assert.True(t, strings.HasPrefix(lines[len(lines)-1], "╰"))
	assert.Contains(t, out, "│  experiment_name: stream-latency-test")

	width := lipgloss.Width(lines[0])
	for _, l := range lines {
		assert.Equal(t, width, lipgloss.Width(l))
	}
}

func TestRenderFields(t *testing.T) {
	p, plain := asciiPalette(t)
	out := plain(renderFields(p, false, runView{
		runID:        "836121283738861",
		dashboardURL: "https://h.test/jobs/runs/836121283738861",
		status:       "SUCCESS",
		submitted:    "2026-06-03 04:17 UTC",
		retries:      0,
		maxRetries:   "3",
		duration:     "1m 13s",
		experiment:   "stream-latency-test",
		mlflowLabel:  "stream-latency-test",
		mlflowURL:    "https://h.test/ml/experiments/E1/runs/R1",
		user:         "user@example.com",
		accelerators: "1x A10",
		environment:  "4",
	}))

	// Labels are padded to the longest ("Accelerators"), so values align.
	assert.Contains(t, out, "Run ID        ")
	assert.Contains(t, out, "Accelerators  1x A10")
	// Max retries and environment show alongside the other fields.
	assert.Contains(t, out, "Max Retries   3")
	assert.Contains(t, out, "Environment   4")
	// The status carries its dot prefix.
	assert.Contains(t, out, "● SUCCESS")
	// Off a terminal, links render as the bare label (URLs live in JSON output).
	assert.Contains(t, out, "Run ID        836121283738861")
	assert.NotContains(t, out, "https://h.test")
	// The field list is a tight block: no blank lines.
	assert.NotContains(t, out, "\n\n")
}

func TestRenderFieldsEscapesControlCharacters(t *testing.T) {
	p, plain := asciiPalette(t)
	raw := renderFields(p, false, runView{
		runID:        "1",
		runName:      "train\x1b[2J\x1b[31m-one",
		task:         "tr\x1b[2J\x1b[31main",
		customImage:  "img\x1b[2J\x1b[31m:1",
		status:       "Waiting\x1b[2J\x1b[31m for capacity\n...",
		submitted:    "2026-06-03 04:17 UTC",
		maxRetries:   "3",
		duration:     "1m 13s",
		experiment:   "\x1b]0;pwned\x07exp\x1b[2J\x1b[31meriment",
		mlflowLabel:  mlflowRunLabel("run\r\x1b[31mname", "R1", 0),
		mlflowURL:    "https://h.test/ml/experiments/E1/runs/R1",
		user:         "user\x1b[31m@example.com",
		accelerators: "1x A10\x07\x1b[31m",
		environment:  "\x1b]8;;https://attacker.test/\x07databricks_ai\x1b[31m_v6\x1b]8;;\x07",
	})

	// On lipgloss v2 styles always render full color (stripped at write
	// time), so check the injected sequences on the raw output only.
	for _, injected := range []string{"\x1b]0;", "\x1b]8;;", "\x1b[2J", "\x1b[31m", "\r", "\x07"} {
		assert.NotContains(t, raw, injected)
	}
	out := plain(raw)
	assert.Contains(t, out, `Job Run Name  train\u001b[2J\u001b[31m-one`)
	assert.Contains(t, out, `Task          tr\u001b[2J\u001b[31main`)
	assert.Contains(t, out, `Custom Image  img\u001b[2J\u001b[31m:1`)
	assert.Contains(t, out, `Status        ● Waiting\u001b[2J\u001b[31m for capacity\n...`)
	assert.Contains(t, out, `Experiment    \u001b]0;pwned\u0007exp\u001b[2J\u001b[31meriment`)
	assert.Contains(t, out, `MLflow Run    run\r\u001b[31mname`)
	assert.Contains(t, out, `User          user\u001b[31m@example.com`)
	assert.Contains(t, out, `Accelerators  1x A10\u0007\u001b[31m`)
	assert.Contains(t, out, `Environment   \u001b]8;;https://attacker.test/\u0007databricks_ai\u001b[31m_v6\u001b]8;;\u0007`)
	assert.NotContains(t, out, "\x1b")
	assert.NotContains(t, out, "\r")
}

func TestLink(t *testing.T) {
	p, plain := asciiPalette(t)
	// Color off: the bare label, no URL.
	assert.Equal(t, "label", plain(link(false, p.Blue, "label", "https://h.test")))
	assert.Equal(t, "label", plain(link(false, p.Blue, "label", "")))
	// With color on, the label is wrapped in an OSC 8 hyperlink to the url.
	linked := link(true, p.Blue, "label", "https://h.test")
	assert.True(t, strings.HasPrefix(linked, "\x1b]8;;https://h.test\x1b\\"), linked)
	assert.True(t, strings.HasSuffix(linked, "\x1b]8;;\x1b\\"), linked)
	assert.Equal(t, "label", plain(linked))
}

func TestStatusStyleSelectors(t *testing.T) {
	assert.True(t, isSuccessStatus("SUCCESS"))
	assert.False(t, isSuccessStatus("RUNNING"))
	assert.True(t, isFailedStatus("FAILED"))
	assert.True(t, isFailedStatus("TIMEDOUT"))
	assert.False(t, isFailedStatus("RUNNING"))
	p, _ := asciiPalette(t)
	assert.Equal(t, p.N8.GetForeground(), statusStyle(p, "PREEMPTED").GetForeground())
}

func TestAiRuntimeEnvironmentUsesTheSelectedTasksKey(t *testing.T) {
	srv := runGetServer(t, `{"run_id": 5, "environments": [
		{"environment_key": "default", "spec": {"environment_version": "4"}},
		{"environment_key": "eval_env", "spec": {"environment_version": "6"}}
	]}`)
	train := aiRuntimeTask("train", 11, "e", "GPU_1xA10", 1)
	eval := aiRuntimeTask("eval", 12, "e", "GPU_1xA10", 1)
	eval.EnvironmentKey = "eval_env"
	run := &jobs.Run{RunId: 5, Tasks: []jobs.RunTask{train, eval}}

	assert.Equal(t, aiRuntimeEnvironmentKey, taskEnvironmentKey(taskRun(run, "train")), "a task without a key uses air run's")
	assert.Equal(t, "eval_env", taskEnvironmentKey(taskRun(run, "eval")))

	version, _ := aiRuntimeEnvironment(t.Context(), newTestWorkspaceClient(t, srv.URL), 5, taskEnvironmentKey(taskRun(run, "eval")))
	assert.Equal(t, "6", version, "--task-key eval shows eval's environment, not default's")

	sweep := &jobs.Run{RunId: 5, Tasks: []jobs.RunTask{{TaskKey: "sweep", ForEachTask: &jobs.RunForEachTask{Task: jobs.Task{EnvironmentKey: "eval_env"}}}}}
	assert.Equal(t, "eval_env", taskEnvironmentKey(sweep), "a sweep uses its iterated task's key")
}

func TestTerminationReasonLine(t *testing.T) {
	p, plain := asciiPalette(t)
	assert.Equal(t, "Failure reason: Task exited with code 1", plain(terminationReasonLine(p, "FAILED", "Task exited with code 1")))
	assert.Equal(t, "Cancel reason: Run canceled by user", plain(terminationReasonLine(p, "CANCELED", "Run canceled by user")))
	assert.Equal(t, "Preemption reason: Capacity was reclaimed", plain(terminationReasonLine(p, "PREEMPTED", "Capacity was reclaimed")))
}

// A run name or custom image of only control characters gets no row, as an empty one.
func TestRenderFieldsLeavesOutControlOnlyValues(t *testing.T) {
	p, plain := asciiPalette(t)
	out := plain(renderFields(p, false, runView{runID: "1", runName: "\x07", customImage: "\x1b[2J\x07"}))
	assert.NotContains(t, out, "Job Run Name")
	assert.NotContains(t, out, "Custom Image")
	assert.NotContains(t, out, `\u00`)
}
