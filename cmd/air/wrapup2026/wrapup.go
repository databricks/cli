package wrapup2026

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/browser"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go"
	"github.com/spf13/cobra"
)

const RunHelp = `With --wrap-up-2026, nothing is submitted: the command generates your 2026 AI
Runtime recap as shareable PNG cards and saves them to a new folder in your
workspace home, including an overview of the cards. Add --open to open the
workspace folder in your browser.
`

const RunExample = `

  # See your 2026 on AI Runtime as shareable cards
  ` + wrapUpCommand

// `air run --wrap-up-2026` generates the recap instead of submitting a workload.
const (
	wrapUpFlag        = "wrap-up-2026"
	wrapUpCommand     = "databricks air run --" + wrapUpFlag
	wrapStatsFileFlag = "wrap-stats-file"
	wrapOpenFlag      = "open"
)

// wrapIncompatibleFlags are the `air run` flags that configure a workload
// submission. Wrap-up mode submits nothing, so none of them can apply.
var wrapIncompatibleFlags = []string{"file", "watch", "override", "dry-run", "idempotency-key"}

// Share intents. Both prefill the post text only; neither accepts an image, so
// the user attaches a card themselves.
const (
	xIntentURL       = "https://twitter.com/intent/tweet"
	linkedInShareURL = "https://www.linkedin.com/feed/"
)

// wrapShareURLs are the prefilled share links returned in JSON output.
type wrapShareURLs struct {
	X        string `json:"x"`
	LinkedIn string `json:"linkedin"`
}

// wrapResult is the JSON payload for `air run --wrap-up-2026`.
type wrapResult struct {
	Stats           *wrapStats          `json:"stats"`
	Persona         wrapPersona         `json:"persona"`
	WorkspaceFolder wrapWorkspaceFolder `json:"workspace_folder"`
	Cards           []wrapSavedCard     `json:"cards"`
	Overview        wrapSavedCard       `json:"overview"`
	ShareText       string              `json:"share_text"`
	ShareURLs       wrapShareURLs       `json:"share_urls"`
}

// AddFlags registers the wrap-up flags on `air run`.
func AddFlags(cmd *cobra.Command, wrapUp *bool, statsFile *string) {
	cmd.Flags().BoolVar(wrapUp, wrapUpFlag, false, "Generate your 2026 AI Runtime recap cards and save them to your workspace, instead of submitting a workload")
	cmd.Flags().Bool(wrapOpenFlag, false, "With --wrap-up-2026, open the saved recap folder in your browser")
	cmd.Flags().StringVar(statsFile, wrapStatsFileFlag, "", "(dev) With --wrap-up-2026, load stats from a JSON file shaped like the wrap-up JSON stats object")
	_ = cmd.Flags().MarkHidden(wrapStatsFileFlag)
}

// ValidateFlags rejects workload flags in wrap-up mode, where they would
// otherwise be silently ignored.
func ValidateFlags(cmd *cobra.Command) error {
	var set []string
	for _, name := range wrapIncompatibleFlags {
		if cmd.Flags().Changed(name) {
			set = append(set, "--"+name)
		}
	}
	if len(set) > 0 {
		return fmt.Errorf("--%s generates your recap cards and submits no workload, so it can't be combined with %s", wrapUpFlag, strings.Join(set, ", "))
	}
	return nil
}

// RejectOnlyFlags keeps wrap-up flags out of a normal run.
func RejectOnlyFlags(cmd *cobra.Command) error {
	for _, name := range []string{wrapStatsFileFlag, wrapOpenFlag} {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("--%s only applies with --%s", name, wrapUpFlag)
		}
	}
	return nil
}

// wrapStatsClientFor returns the stats source: the --wrap-stats-file fixture
// when set, otherwise the signed-in user's MLflow runs.
func wrapStatsClientFor(w *databricks.WorkspaceClient, statsFile string, progress wrapProgress) wrapStatsClient {
	if statsFile != "" {
		return fileWrapStatsClient{path: statsFile}
	}
	return mlflowWrapStatsClient{w: w, progress: progress}
}

// Run renders and saves recap cards, or prints a getting-started message
// when there are no runs. A nonempty recap succeeds only after every upload.
func Run(ctx context.Context, cmd *cobra.Command, w *databricks.WorkspaceClient, statsFile string, now time.Time) error {
	jsonOut := root.OutputType(cmd) == flags.OutputJSON
	result, err := buildWrapResult(ctx, w, statsFile, wrapGenerationID(now), !jsonOut)
	if _, ok := errors.AsType[noWrapRunsError](err); ok {
		if jsonOut {
			return airio.RenderEnvelope(ctx, map[string]string{"message": err.Error()})
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), err.Error())
		return err
	}
	if err != nil {
		return err
	}
	open, err := cmd.Flags().GetBool(wrapOpenFlag)
	if err != nil {
		return err
	}
	if open && !browser.IsDisabled(ctx) {
		if err := browser.OpenOutputToStderr(ctx, result.WorkspaceFolder.URL); err != nil {
			logdiag.LogDiag(ctx, diag.Warningf("Recap saved, but could not open your browser: %v. Open the workspace folder: %s", err, result.WorkspaceFolder.URL)[0])
		}
	}
	if jsonOut {
		return airio.RenderEnvelope(ctx, result)
	}
	printWrapSummary(ctx, cmd.OutOrStdout(), result)
	return nil
}

// Counters share the live terminal line. Redirected stderr gets one line per stage.
type wrapProgress struct {
	update      func(string)
	interactive bool
}

func (p wrapProgress) stage(message string) {
	if p.update != nil {
		p.update(message + "...")
	}
}

func (p wrapProgress) count(message string, current, total int) {
	if p.interactive {
		p.update(fmt.Sprintf("%s (%d of %d)...", message, current, total))
	}
}

// buildWrapResult fetches the stats, classifies the persona, renders the cards,
// and uploads them to a new generation folder.
func buildWrapResult(ctx context.Context, w *databricks.WorkspaceClient, statsFile, generationID string, showProgress bool) (*wrapResult, error) {
	var progress wrapProgress
	if showProgress && !cmdio.IsQuiet(ctx) {
		if cmdio.GetInteractiveMode(ctx) == cmdio.InteractiveModeNone {
			progress.update = func(msg string) { cmdio.LogProgress(ctx, msg) }
		} else {
			sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
			defer sp.Close()
			progress = wrapProgress{update: sp.Update, interactive: true}
		}
	}
	stats, err := wrapStatsClientFor(w, statsFile, progress).GetWrapStats(ctx, wrapYear)
	if err != nil {
		return nil, err
	}
	if err := stats.validate(); err != nil {
		return nil, fmt.Errorf("invalid wrap stats: %w", err)
	}
	// A recap of nothing isn't worth sharing, so stop before any card is drawn
	// or the workspace is touched. In-progress or unmeasured runs still count.
	if stats.TotalRuns == 0 {
		return nil, noWrapRunsError{year: stats.Year}
	}

	persona := classifyPersona(stats)
	images, err := renderWrapCards(buildWrapCards(stats, persona), progress)
	if err != nil {
		return nil, err
	}
	overview, err := renderWrapOverview(images)
	if err != nil {
		return nil, err
	}
	folder, saved, err := saveWrapCards(ctx, w, append(images, overview), generationID, progress)
	if err != nil {
		return nil, err
	}

	text := shareText(stats, persona)
	return &wrapResult{
		Stats:           stats,
		Persona:         persona,
		WorkspaceFolder: folder,
		Cards:           saved[:len(images)],
		Overview:        saved[len(images)],
		ShareText:       text,
		ShareURLs:       wrapShareURLs{X: xShareURL(text), LinkedIn: linkedInShareLink(text)},
	}, nil
}

// noWrapRunsError stops card generation for an empty recap without treating
// the empty state as a command failure.
type noWrapRunsError struct {
	year int
}

func (e noWrapRunsError) Error() string {
	return fmt.Sprintf("No AI Runtime runs found for %d. Try it out with `databricks air run -f path/to/your/config.yaml` today!\nSee our cookbook for inspirations: https://github.com/databricks-solutions/ai-runtime-cookbook", e.year)
}

// shareText is the caption used by both social share links.
func shareText(s *wrapStats, p wrapPersona) string {
	return fmt.Sprintf("I'm %s %s on Databricks AI Runtime: %s %s in %d ✨ %s",
		p.Article, p.Title, formatCount(s.TotalRuns), plural(s.TotalRuns, "run", "runs"), s.Year, wrapHashtag)
}

// encodeShareQuery form-encodes v with spaces as %20 rather than "+", which
// every share target decodes the same way.
func encodeShareQuery(v url.Values) string {
	return strings.ReplaceAll(v.Encode(), "+", "%20")
}

// xShareURL is the X Web Intent for a prefilled post.
// See https://developer.x.com/en/docs/x-for-websites/tweet-button/guides/web-intent.
func xShareURL(text string) string {
	return xIntentURL + "?" + encodeShareQuery(url.Values{"text": {text}})
}

// linkedInShareLink opens the LinkedIn feed composer with text prefilled.
// LinkedIn's documented share-offsite URL takes only a link, so this relies on
// the feed's shareActive/text parameters.
func linkedInShareLink(text string) string {
	return linkedInShareURL + "?" + encodeShareQuery(url.Values{"shareActive": {"true"}, "text": {text}})
}

// coverageNote explains how many attempts contributed to the GPU-hour estimate.
func coverageNote(c wrapCoverage) string {
	if c.DataSource == "" && c.TaskAttempts == 0 {
		return "These stats come from a stats file."
	}
	if c.MeasuredAttempts == 0 {
		return "GPU hours could not be estimated from the available run data."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "GPU hours are estimated from run duration × GPU count for %s task %s, not billed GPU hours.",
		formatCount(c.MeasuredAttempts), plural(c.MeasuredAttempts, "attempt", "attempts"))
	if c.DataSource == wrapDataSourceMLflow {
		b.WriteString(" Durations are estimated from MLflow run start and end times.")
	}
	return b.String()
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// printWrapSummary writes the recap and the workspace location of its cards.
func printWrapSummary(ctx context.Context, out io.Writer, r *wrapResult) {
	p, out, colorOn := airio.NewPalette(ctx, out)
	s := r.Stats

	title := fmt.Sprintf("Your %d in a wrap", s.Year)
	if name := strings.TrimSpace(s.UserDisplayName); name != "" {
		title += ", " + name
	}
	fmt.Fprintln(out, p.Border.Bold(true).Render(title))
	fmt.Fprintln(out)
	rows := [][2]string{{"Workloads launched", formatCount(s.TotalRuns)}}
	if h := s.TotalGPUHours; h != nil {
		rows = append(rows, [2]string{"GPU hours (est.)", formatGPUHours(*h)}, [2]string{"GPU types tried", strconv.Itoa(s.DistinctGPUTypes)})
	}
	if g := s.FavoriteGPU; g != nil && g.GPUType != "" {
		rows = append(rows, [2]string{"Favorite GPU", fmt.Sprintf("%s (%.0f%% of GPU hours)", g.GPUType, g.GPUHoursShare*100)})
	}
	if l := s.LongestRun; l != nil {
		value := formatRunLength(l.DurationSeconds)
		if label := longestRunLabel(l.Name, l); label != "" {
			value += ", " + label
		}
		rows = append(rows, [2]string{"Longest run", value})
	}
	if peak := s.PeakConcurrent; peak != nil {
		rows = append(rows, [2]string{"Peak GPUs at once", formatCount(*peak)})
	}
	if m := s.BusiestMonth; m != nil {
		rows = append(rows, [2]string{"Busiest month", fmt.Sprintf("%s (%s %s)", time.Month(m.Month), formatCount(m.Runs), plural(m.Runs, "run", "runs"))})
	}
	for _, row := range rows {
		fmt.Fprintf(out, "  %s %s\n", p.N8.Render(cmdio.PadRight(row[0], 20)), p.N12.Render(row[1]))
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, p.N8.Render(coverageNote(s.Coverage)))

	fmt.Fprintln(out)
	fmt.Fprintln(out, p.Green.Bold(true).Render(fmt.Sprintf("You are %s %s", r.Persona.Article, r.Persona.Title)))
	fmt.Fprintln(out, "  "+r.Persona.Tagline)

	fmt.Fprintln(out)
	fmt.Fprintln(out, p.Green.Render(fmt.Sprintf("Saved %d recap cards and an overview to your workspace", len(r.Cards))))
	fmt.Fprintln(out, "Open the folder: "+airio.Link(colorOn, p.Blue, r.WorkspaceFolder.URL, r.WorkspaceFolder.URL))
}
