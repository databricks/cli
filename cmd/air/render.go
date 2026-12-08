package aircmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"go.yaml.in/yaml/v4"
)

// Box titles, rendered into the top border of each box.
const (
	configBoxTitle   = "Configuration"
	metadataBoxTitle = "Metadata"
)

// jobsRunsGetPath is the Jobs GetRun endpoint, called with a raw request to read
// the run's environments[] block, which the typed SDK Run does not expose.
const jobsRunsGetPath = "/api/2.2/jobs/runs/get"

// minBoxInnerWidth keeps all boxes a uniform, comfortable width; boxHPad and
// boxVPad are the horizontal and vertical padding inside each box.
const (
	minBoxInnerWidth = 60
	boxHPad          = 2
	boxVPad          = 1
)

// palette holds the lipgloss styles for the single-run view. Two layers: a
// neutral ramp for chrome and text, and an accent palette for syntax and data.
// Styles always render full color; the writer newPalette returns alongside
// them strips or downsamples that for the target, so styled text must go
// through it.
type palette struct {
	n7  lipgloss.Style // dim: block indicator, empty progress, command-block "|"
	n8  lipgloss.Style // muted: field labels
	n12 lipgloss.Style // content: config and metadata values, percent

	border lipgloss.Style // box borders and titles

	blue  lipgloss.Style // yaml keys and hyperlinks
	green lipgloss.Style // success status and progress fill
	amber lipgloss.Style // in-progress status
	red   lipgloss.Style // failed status
}

// newPalette returns the styles for output to out, the writer to send them
// through, and whether out supports color (for decisions the writer can't make,
// such as whether to emit hyperlinks). Callers must write styled text through
// the returned writer rather than out: lipgloss v2 styles always emit SGR, and
// only the writer strips them under --no-color / NO_COLOR / piped stdout.
func newPalette(ctx context.Context, out io.Writer) (palette, io.Writer, bool) {
	r, colorOn := cmdio.NewRenderer(ctx, out)
	fg := func(hex string) lipgloss.Style { return r.NewStyle().Foreground(lipgloss.Color(hex)) }
	return palette{
		n7:     fg("#6E6E70"),
		n8:     fg("#8C8A86"),
		n12:    fg("#F9F7F4"), // Oat Light
		border: fg("#B7A8E8"), // light purple (box borders and titles)
		blue:   fg("#8FB3DC"),
		green:  fg("#74C39A"),
		amber:  fg("#DCAA5C"),
		red:    fg("#D9756B"),
	}, r.Writer(out), colorOn
}

// runView is the resolved, display-ready data the renderer draws. It is built
// from getData plus the MLflow enrichment, so the renderer itself does no API
// calls or formatting decisions.
type runView struct {
	runID        string
	dashboardURL string
	// task is the selected AI runtime task's key, shown only when the run has
	// several AI runtime tasks to tell apart.
	task         string
	status       string
	submitted    string
	retries      int
	retryUnknown bool
	preemptions  int
	maxRetries   string
	duration     string
	progress     string
	experiment   string
	mlflowLabel  string
	mlflowURL    string
	user         string
	accelerators string
	priority     string
	environment  string
}

// renderRunText writes the styled single-run view: a training-config box, a
// completed progress bar, and a field list, separated by blank lines. It is a
// one-shot renderer — it builds the full string and writes it once, with no
// streaming, spinner, or redraw.
func renderRunText(ctx context.Context, out io.Writer, w *databricks.WorkspaceClient, run *jobs.Run, data *getData, ids *mlflowIdentifiers) {
	p, out, colorOn := newPalette(ctx, out)

	// The list detail pane (list_detail.go) renders through here without going
	// through `air get`, which resolves these up front.
	if !data.detailsResolved {
		enrichRunDetails(ctx, w, run, data, ids, true)
	}

	view := runView{
		runID:        data.RunID,
		dashboardURL: data.DashboardURL,
		task:         data.TaskDisplay,
		status:       data.Status,
		submitted:    data.SubmittedDisplay,
		retries:      data.AttemptNumber,
		retryUnknown: data.retryCountUnknown,
		preemptions:  data.Preemptions,
		maxRetries:   maxRetriesDisplay(data.MaxRetries),
		duration:     data.DurationDisplay,
		progress:     data.ProgressDisplay,
		experiment:   data.ExperimentDisplay,
		mlflowLabel:  na,
		user:         data.UserDisplay,
		accelerators: data.AcceleratorsDisplay,
		environment:  data.EnvironmentDisplay,
	}
	if data.DisplayStatus != "" {
		view.status = data.DisplayStatus
	}
	if data.Retries != nil {
		view.retries = *data.Retries
	}
	if data.PriorityClass != nil {
		view.priority = *data.PriorityClass
	}

	if ids != nil {
		name := ""
		if data.MLflowRunName != nil {
			name = *data.MLflowRunName
		}
		// The box grows to fit its fields, so the label is shown whole.
		view.mlflowLabel = mlflowRunLabel(name, ids.RunID, 0) + ids.retryNote()
		view.mlflowURL = mlflowRunURL(w.Config.Host, ids)
	}

	var sections []string
	if body := colorizeConfig(p, data.configBody); body != "" {
		sections = append(sections, renderBox(p, configBoxTitle, body))
	}
	sections = append(sections, renderBox(p, metadataBoxTitle, renderFields(p, colorOn, view)))
	if data.TerminationReason != nil {
		sections = append(sections, terminationReasonLine(p, data.Status, *data.TerminationReason))
	}

	// A single write: a blank line before the first box and after the last, and
	// one between each box.
	fmt.Fprintf(out, "\n%s\n\n", strings.Join(sections, "\n\n"))

	// Bare-URL footer so the job run / MLflow links remain reachable when
	// stdout is not a hyperlink-capable terminal (piped, redirected, NO_COLOR).
	// In that case the OSC 8 hyperlinks on the Run ID / MLflow Run cells
	// degrade to plain labels and the URLs would otherwise disappear from text
	// output, breaking workflows like `air get X > out.txt` or
	// `NO_COLOR=1 air get X` that the previous `Job Link:` line supported.
	if view.dashboardURL != "" {
		fmt.Fprintf(out, "Run URL:    %s\n", view.dashboardURL)
	}
	if view.mlflowURL != "" {
		fmt.Fprintf(out, "MLflow URL: %s\n", view.mlflowURL)
	}
}

// genAIComputeTask returns the run's first AI runtime task's GenAI-compute
// task, or nil.
func genAIComputeTask(run *jobs.Run) *jobs.GenAiComputeTask {
	t := firstTask(run)
	if t == nil {
		return nil
	}
	return t.GenAiComputeTask
}

// aiRuntimeEnvironment returns the serverless environment an ai_runtime task
// used, read from the Jobs GetRun response's environments[] entry keyed by
// envKey (see taskEnvironmentKey): a version (e.g. "4") or, for Databricks AI
// runtimes, a base environment. The typed SDK Run has no environments field, so the value is
// fetched with a raw request. Best-effort: returns empty strings (logged) on any
// error or when the run declares no environment.
func aiRuntimeEnvironment(ctx context.Context, w *databricks.WorkspaceClient, runID int64, envKey string) (version, baseEnvironment string) {
	apiClient, err := newBoundedAirClient(w)
	if err != nil {
		enrichmentWarnf(ctx, "air get: could not create client to read environment: %v", err)
		return "", ""
	}
	var resp rawRunErrorStatus
	// For a GET the SDK serializes the request value into query parameters, so
	// run_id is passed as the request, mirroring the other raw calls in this package.
	query := map[string]any{"run_id": runID}
	if err := apiClient.Do(ctx, http.MethodGet, jobsRunsGetPath, auth.WorkspaceIDHeaders(w.Config), nil, query, &resp); err != nil {
		enrichmentWarnf(ctx, "air get: could not read environment for run %d: %v", runID, err)
		return "", ""
	}
	return environmentFromRunDetails(&resp, envKey)
}

func environmentFromRunDetails(resp *rawRunErrorStatus, envKey string) (version, baseEnvironment string) {
	for _, e := range resp.Environments {
		if e.EnvironmentKey == envKey {
			return e.Spec.EnvironmentVersion, e.Spec.BaseEnvironment
		}
	}
	return "", ""
}

// taskEnvironmentKey returns the environment key of the run's lead task (the
// selected AI runtime task once the run is narrowed, see taskRun; a sweep's
// iterated task, see firstTask). It falls back to aiRuntimeEnvironmentKey, the
// key `air run` submits, when the task names none.
func taskEnvironmentKey(run *jobs.Run) string {
	if t := firstTask(run); t != nil && t.EnvironmentKey != "" {
		return t.EnvironmentKey
	}
	return aiRuntimeEnvironmentKey
}

// environmentLabel is the text shown for the Environment cell: the environment
// version, else the ID of a workspace base environment, or "" for neither.
// buildRunEnvironment submits a databricks_ai_v* image as a base environment
// instead of an environment_version. Any other workspace base environment, such
// as a custom dbe_<uuid>, shows its ID too.
func environmentLabel(version, baseEnvironment string) string {
	if version != "" {
		return version
	}
	if id, ok := strings.CutPrefix(baseEnvironment, workspaceBaseEnvironmentPrefix); ok {
		return id
	}
	return ""
}

// resolveConfigYAML returns the config box body: from the downloaded config file
// when we have its path, else from the legacy task. It also returns the raw
// config the body came from, or nil when the body is synthesized or empty.
func resolveConfigYAML(ctx context.Context, w *databricks.WorkspaceClient, run *jobs.Run, data *getData) (string, []byte) {
	if data.TrainingConfigPath != "" {
		if raw := downloadConfig(ctx, w, data.TrainingConfigPath); len(raw) > 0 {
			return strings.TrimRight(reformatYAMLForDisplay(raw), "\n"), raw
		}
	}
	if task := genAIComputeTask(run); task != nil {
		return configYAML(ctx, w, task)
	}
	return "", nil
}

// configYAML returns the run's resolved training config as YAML for the box. The
// full config (including the command/script) lives in the run's parameters, not
// the structured task fields, so we prefer the inline parameters, then the
// parameters file, and only synthesize a minimal config as a last resort.
func configYAML(ctx context.Context, w *databricks.WorkspaceClient, task *jobs.GenAiComputeTask) (string, []byte) {
	if task.YamlParameters != "" {
		raw := []byte(task.YamlParameters)
		return strings.TrimRight(reformatYAMLForDisplay(raw), "\n"), raw
	}
	if task.YamlParametersFilePath != "" {
		if raw := downloadConfig(ctx, w, task.YamlParametersFilePath); len(raw) > 0 {
			return strings.TrimRight(reformatYAMLForDisplay(raw), "\n"), raw
		}
	}
	return synthConfigYAML(task), nil
}

// configDownloadTransport limits the body before SDK response handling, which
// otherwise buffers JSON responses and Workspace.Download buffers every response.
type configDownloadTransport struct{ base http.RoundTripper }

func (t configDownloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, maxConfigYAMLBytes+1), resp.Body}
	return resp, nil
}

// downloadConfig fetches at most 1 MiB; oversized and unreadable configs are omitted.
func downloadConfig(ctx context.Context, w *databricks.WorkspaceClient, path string) []byte {
	cfg, err := config.HTTPClientConfigFromConfig(w.Config)
	if err != nil {
		enrichmentWarnf(ctx, "air get: could not create client to download config: %v", err)
		return nil
	}
	transport := cfg.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	cfg.Transport = configDownloadTransport{base: transport}
	apiClient := httpclient.NewApiClient(cfg)
	var r io.ReadCloser
	err = apiClient.Do(ctx, http.MethodGet, "/api/2.0/workspace/export",
		httpclient.WithRequestHeaders(auth.WorkspaceIDHeaders(w.Config)),
		httpclient.WithRequestHeader("Content-Type", "application/json"),
		httpclient.WithRequestData(map[string]any{"path": path, "direct_download": true}),
		httpclient.WithResponseUnmarshal(&r))
	if err != nil {
		enrichmentWarnf(ctx, "air get: could not download training config %s: %v", path, err)
		return nil
	}
	defer r.Close()
	content, err := io.ReadAll(r)
	if err != nil {
		enrichmentWarnf(ctx, "air get: could not read training config %s: %v", path, err)
		return nil
	}
	if len(content) > maxConfigYAMLBytes {
		enrichmentWarnf(ctx, "air get: training config %s exceeds the %d-byte limit", path, maxConfigYAMLBytes)
		return nil
	}
	return content
}

// configBox describes the synthesized config we marshal when the run exposes no
// parameters, in the order the fields are shown.
type configBox struct {
	ExperimentName string         `yaml:"experiment_name,omitempty"`
	Compute        *configCompute `yaml:"compute,omitempty"`
}

type configCompute struct {
	AcceleratorType string `yaml:"accelerator_type,omitempty"`
	NumAccelerators int    `yaml:"num_accelerators,omitempty"`
}

// synthConfigYAML builds a minimal config from the structured task fields. It
// omits the command, which is only available in the run parameters.
func synthConfigYAML(task *jobs.GenAiComputeTask) string {
	cfg := configBox{}
	if task.MlflowExperimentName != "" {
		cfg.ExperimentName = stripExperimentUserPrefix(task.MlflowExperimentName)
	}
	if task.Compute != nil && task.Compute.NumGpus > 0 {
		cfg.Compute = &configCompute{
			AcceleratorType: task.Compute.GpuType,
			NumAccelerators: task.Compute.NumGpus,
		}
	}
	if cfg.ExperimentName == "" && cfg.Compute == nil {
		return ""
	}
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return ""
	}
	return strings.TrimRight(reformatYAMLForDisplay(b), "\n")
}

// colorizeConfig styles a YAML config block line by line.
func colorizeConfig(p palette, body string) string {
	if body == "" {
		return ""
	}
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		lines[i] = colorizeConfigLine(p, line)
	}
	return strings.Join(lines, "\n")
}

// colorizeConfigLine colors one YAML line: keys blue, the `|` block indicator
// dim, and every value (and the command body that isn't a `key:` pair) in the
// neutral content color.
func colorizeConfigLine(p palette, line string) string {
	indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
	trimmed := strings.TrimLeft(line, " ")

	if i := strings.IndexByte(trimmed, ':'); i > 0 && isConfigKey(trimmed[:i]) {
		key := trimmed[:i]
		value := strings.TrimSpace(trimmed[i+1:])
		styled := indent + p.blue.Render(key+":")
		switch value {
		case "":
			// A mapping parent such as "compute:" has no value of its own.
		case "|":
			styled += " " + p.n7.Render(value)
		default:
			styled += " " + p.n12.Render(value)
		}
		return styled
	}
	return indent + p.n12.Render(trimmed)
}

// isConfigKey reports whether s is a bare YAML key (lowercase, digits, and
// underscores). It guards against treating a colon inside a command body as a
// key/value separator.
func isConfigKey(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r != '_' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// renderBox draws a rounded-border box around body, with title rendered into the
// top border in the border color. body lines are padded to the widest one (or
// minBoxInnerWidth), with boxHPad columns and boxVPad rows of padding inside.
// terminationReasonLine labels why a run ended. A cancel or preemption isn't a
// failure, so it gets a muted label rather than the red "Failure reason".
func terminationReasonLine(p palette, status, reason string) string {
	label := p.red.Render("Failure reason: ")
	switch status {
	case "CANCELED":
		label = p.n8.Render("Cancel reason: ")
	case string(resultStatePreempted):
		label = p.n8.Render("Preemption reason: ")
	}
	return label + p.n12.Render(reason)
}

func renderBox(p palette, title, body string) string {
	border := lipgloss.RoundedBorder()
	lines := strings.Split(body, "\n")
	pad := strings.Repeat(" ", boxHPad)

	titleWidth := lipgloss.Width(title)
	inner := max(minBoxInnerWidth, titleWidth+2)
	for _, line := range lines {
		inner = max(inner, lipgloss.Width(line))
	}

	left := p.border.Render(border.Left)
	right := p.border.Render(border.Right)
	blank := left + strings.Repeat(" ", inner+2*boxHPad) + right

	var b strings.Builder
	// Top: ╭─ <title> ──…──╮. The dash count makes the row width match the body,
	// accounting for the boxHPad columns on each side.
	trailing := inner + 2*boxHPad - titleWidth - 3
	b.WriteString(p.border.Render(border.TopLeft + border.Top))
	b.WriteString(" " + p.border.Render(title) + " ")
	b.WriteString(p.border.Render(strings.Repeat(border.Top, trailing) + border.TopRight))
	b.WriteByte('\n')

	for range boxVPad {
		b.WriteString(blank + "\n")
	}
	for _, line := range lines {
		fill := strings.Repeat(" ", inner-lipgloss.Width(line))
		b.WriteString(left + pad + line + fill + pad + right)
		b.WriteByte('\n')
	}
	for range boxVPad {
		b.WriteString(blank + "\n")
	}

	b.WriteString(p.border.Render(border.BottomLeft + strings.Repeat(border.Bottom, inner+2*boxHPad) + border.BottomRight))
	return b.String()
}

// renderFields draws the two-column summary: muted labels right-padded to the
// longest one, neutral values, a status-colored Status, and blue Run ID / MLflow
// Run hyperlinks. The experiment, MLflow run, user and environment values are
// server-supplied, so they are stripped of control characters before they reach
// the terminal.
func renderFields(p palette, colorOn bool, v runView) string {
	v.experiment = stripControl(v.experiment)
	v.mlflowLabel = stripControl(v.mlflowLabel)
	v.user = stripControl(v.user)
	v.environment = stripControl(v.environment)
	status := statusStyle(p, v.status).Render("● " + v.status)
	rows := []string{
		field(p, "Run ID", link(colorOn, p.blue, v.runID, v.dashboardURL)),
	}
	if v.task != "" {
		rows = append(rows, field(p, "Task", p.n12.Render(stripControl(v.task))))
	}
	retries := strconv.Itoa(v.retries)
	if v.retryUnknown {
		retries = na
	}
	rows = append(rows,
		field(p, "Status", status),
		field(p, "Submitted", p.n12.Render(v.submitted)),
		field(p, "Retries", p.n12.Render(retries)),
	)
	if v.preemptions > 0 {
		rows = append(rows, field(p, "Preemptions", p.n12.Render(strconv.Itoa(v.preemptions))))
	}
	rows = append(rows,
		field(p, "Max Retries", p.n12.Render(v.maxRetries)),
		field(p, "Duration", p.n12.Render(v.duration)),
	)
	// Progress is shown only for a running run we could estimate; amber marks it
	// as live, in-progress information.
	if v.progress != "" {
		rows = append(rows, field(p, "Progress", p.amber.Render(v.progress)))
	}
	rows = append(rows,
		field(p, "Experiment", p.n12.Render(v.experiment)),
		field(p, "MLflow Run", link(colorOn, p.blue, v.mlflowLabel, v.mlflowURL)),
		field(p, "User", p.n12.Render(v.user)),
		field(p, "Accelerators", p.n12.Render(v.accelerators)),
	)
	if v.priority != "" {
		rows = append(rows, field(p, "Priority", p.n12.Render(stripControl(v.priority))))
	}
	rows = append(rows, field(p, "Environment", p.n12.Render(v.environment)))
	return strings.Join(rows, "\n")
}

// fieldLabelWidth is the width of the longest label ("Accelerators"), so values
// line up in a single column.
const fieldLabelWidth = len("Accelerators")

func field(p palette, label, value string) string {
	return p.n8.Render(label+strings.Repeat(" ", fieldLabelWidth-len(label))) + "  " + value
}

// link renders label as an OSC 8 terminal hyperlink to url in the given style
// (underlined). With color off (or no url) it is just the styled label so the
// box stays aligned; the URLs remain available in JSON output.
func link(colorOn bool, style lipgloss.Style, label, url string) string {
	if !colorOn || url == "" {
		return style.Render(label)
	}
	// Wrap the already-styled label in the hyperlink. Passing the OSC 8 escape
	// through lipgloss.Render instead corrupts it: lipgloss re-styles each rune
	// and splits the "\x1b]8;;" introducer, so the terminal can't parse the
	// sequence and prints it literally.
	return cmdio.Hyperlink(url, style.Underline(true).Render(label))
}

// statusStyle maps terminal success, failure, and preemption to distinct colors.
func statusStyle(p palette, status string) lipgloss.Style {
	switch {
	case isSuccessStatus(status):
		return p.green
	case isFailedStatus(status):
		return p.red
	case status == string(resultStatePreempted):
		return p.n8
	default:
		return p.amber
	}
}

func isSuccessStatus(status string) bool {
	return status == "SUCCESS"
}

func isFailedStatus(status string) bool {
	switch status {
	case "FAILED", "TIMEDOUT", "CANCELED", "INTERNAL_ERROR", "UPSTREAM_FAILED", "UPSTREAM_CANCELED":
		return true
	}
	return false
}
