package recap2026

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

const (
	recap2026Command   = "databricks air recap2026"
	recapStatsFileFlag = "recap-stats-file"
	recapOpenFlag      = "open"
)

// Share intents. Both prefill the post text only; neither accepts an image, so
// the user attaches a card themselves.
const (
	xIntentURL       = "https://twitter.com/intent/tweet"
	linkedInShareURL = "https://www.linkedin.com/feed/"
)

// recapShareURLs are the prefilled share links returned in JSON output.
type recapShareURLs struct {
	X        string `json:"x"`
	LinkedIn string `json:"linkedin"`
}

// recapResult is the JSON payload for `air recap2026`.
type recapResult struct {
	Stats           *recapStats          `json:"stats"`
	Persona         recapPersona         `json:"persona"`
	WorkspaceFolder recapWorkspaceFolder `json:"workspace_folder"`
	Cards           []recapSavedCard     `json:"cards"`
	Overview        recapSavedCard       `json:"overview"`
	ShareText       string               `json:"share_text"`
	ShareURLs       recapShareURLs       `json:"share_urls"`
}

// AddFlags registers the recap flags.
func AddFlags(cmd *cobra.Command, statsFile *string) {
	cmd.Flags().Bool(recapOpenFlag, false, "Open the saved recap folder in your browser")
	cmd.Flags().StringVar(statsFile, recapStatsFileFlag, "", "(dev) Load stats from a JSON file shaped like the recap JSON stats object")
	_ = cmd.Flags().MarkHidden(recapStatsFileFlag)
}

// recapStatsClientFor returns the stats source: the --recap-stats-file fixture
// when set, otherwise the signed-in user's MLflow runs.
func recapStatsClientFor(w *databricks.WorkspaceClient, statsFile string, progress recapProgress) recapStatsClient {
	if statsFile != "" {
		return fileRecapStatsClient{path: statsFile}
	}
	return mlflowRecapStatsClient{w: w, progress: progress}
}

// Run renders and saves recap cards, or prints a getting-started message
// when there are no runs. A nonempty recap succeeds only after every upload.
func Run(ctx context.Context, cmd *cobra.Command, w *databricks.WorkspaceClient, statsFile string, now time.Time) error {
	jsonOut := root.OutputType(cmd) == flags.OutputJSON
	result, err := buildRecapResult(ctx, w, statsFile, recapGenerationID(now), !jsonOut)
	if _, ok := errors.AsType[noRecapRunsError](err); ok {
		if jsonOut {
			return airio.RenderEnvelope(ctx, map[string]string{"message": err.Error()})
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), err.Error())
		return err
	}
	if err != nil {
		return err
	}
	open, err := cmd.Flags().GetBool(recapOpenFlag)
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
	printRecapSummary(ctx, cmd.OutOrStdout(), result)
	return nil
}

// Counters share the live terminal line. Redirected stderr gets one line per stage.
type recapProgress struct {
	update      func(string)
	interactive bool
}

func (p recapProgress) stage(message string) {
	if p.update != nil {
		p.update(message + "...")
	}
}

func (p recapProgress) count(message string, current, total int) {
	if p.interactive {
		p.update(fmt.Sprintf("%s (%d of %d)...", message, current, total))
	}
}

// buildRecapResult fetches the stats, classifies the persona, renders the cards,
// and uploads them to a new generation folder.
func buildRecapResult(ctx context.Context, w *databricks.WorkspaceClient, statsFile, generationID string, showProgress bool) (*recapResult, error) {
	var progress recapProgress
	if showProgress && !cmdio.IsQuiet(ctx) {
		if cmdio.GetInteractiveMode(ctx) == cmdio.InteractiveModeNone {
			progress.update = func(msg string) { cmdio.LogProgress(ctx, msg) }
		} else {
			sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
			defer sp.Close()
			progress = recapProgress{update: sp.Update, interactive: true}
		}
	}
	stats, err := recapStatsClientFor(w, statsFile, progress).GetRecapStats(ctx, recapYear)
	if err != nil {
		return nil, err
	}
	if err := stats.validate(); err != nil {
		return nil, fmt.Errorf("invalid recap stats: %w", err)
	}
	// A recap of nothing isn't worth sharing, so stop before any card is drawn
	// or the workspace is touched. In-progress or unmeasured runs still count.
	if stats.TotalRuns == 0 {
		return nil, noRecapRunsError{year: stats.Year}
	}

	persona := classifyPersona(stats)
	images, err := renderRecapCards(buildRecapCards(stats, persona), progress)
	if err != nil {
		return nil, err
	}
	overview, err := renderRecapOverview(images)
	if err != nil {
		return nil, err
	}
	folder, saved, err := saveRecapCards(ctx, w, append(images, overview), generationID, progress)
	if err != nil {
		return nil, err
	}

	text := shareText(stats, persona)
	return &recapResult{
		Stats:           stats,
		Persona:         persona,
		WorkspaceFolder: folder,
		Cards:           saved[:len(images)],
		Overview:        saved[len(images)],
		ShareText:       text,
		ShareURLs:       recapShareURLs{X: xShareURL(text), LinkedIn: linkedInShareLink(text)},
	}, nil
}

// noRecapRunsError stops card generation for an empty recap without treating
// the empty state as a command failure.
type noRecapRunsError struct {
	year int
}

func (e noRecapRunsError) Error() string {
	return fmt.Sprintf("No AI Runtime runs found for %d. Try it out with `databricks air run -f path/to/your/config.yaml` today!\nSee our cookbook for inspirations: https://github.com/databricks-solutions/ai-runtime-cookbook", e.year)
}

// shareText is the caption used by both social share links.
func shareText(s *recapStats, p recapPersona) string {
	return fmt.Sprintf("I'm %s %s on Databricks AI Runtime: %s %s in %d ✨ %s",
		p.Article, p.Title, formatCount(s.TotalRuns), plural(s.TotalRuns, "run", "runs"), s.Year, recapHashtag)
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
func coverageNote(c recapCoverage) string {
	if c.DataSource == "" && c.TaskAttempts == 0 {
		return "These stats come from a stats file."
	}
	if c.MeasuredAttempts == 0 {
		return "GPU hours could not be estimated from the available run data."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "GPU hours are estimated from run duration × GPU count for %s task %s, not billed GPU hours.",
		formatCount(c.MeasuredAttempts), plural(c.MeasuredAttempts, "attempt", "attempts"))
	if c.DataSource == recapDataSourceMLflow {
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

// printRecapSummary writes the recap and the workspace location of its cards.
func printRecapSummary(ctx context.Context, out io.Writer, r *recapResult) {
	p, out, colorOn := airio.NewPalette(ctx, out)
	s := r.Stats

	title := fmt.Sprintf("Your %d recap", s.Year)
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
