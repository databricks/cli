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
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	"github.com/spf13/cobra"
)

const RunHelp = `With --wrap-up-2026, nothing is submitted: the command generates your 2026 AI
Runtime recap as shareable PNG cards and saves them to a new folder in your
workspace home.
`

const RunExample = `

  # See your 2026 on AI Runtime as shareable cards
  ` + wrapUpCommand

// `air run --wrap-up-2026` generates the recap instead of submitting a workload.
const (
	wrapUpFlag        = "wrap-up-2026"
	wrapUpCommand     = "databricks air run --" + wrapUpFlag
	wrapStatsFileFlag = "wrap-stats-file"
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
	ShareText       string              `json:"share_text"`
	ShareURLs       wrapShareURLs       `json:"share_urls"`
}

// AddFlags registers the wrap-up flags on `air run`.
func AddFlags(cmd *cobra.Command, wrapUp *bool, statsFile *string) {
	cmd.Flags().BoolVar(wrapUp, wrapUpFlag, false, "Generate your 2026 AI Runtime recap cards and save them to your workspace, instead of submitting a workload")
	cmd.Flags().StringVar(statsFile, wrapStatsFileFlag, "", "(dev) With --wrap-up-2026, load stats from a JSON file shaped like the stats endpoint response")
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

// RejectOnlyFlags keeps the wrap-up dev flag out of a normal run.
func RejectOnlyFlags(cmd *cobra.Command) error {
	if cmd.Flags().Changed(wrapStatsFileFlag) {
		return fmt.Errorf("--%s only applies with --%s", wrapStatsFileFlag, wrapUpFlag)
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
	if jsonOut {
		return airio.RenderEnvelope(ctx, result)
	}
	printWrapSummary(ctx, cmd.OutOrStdout(), result)
	return nil
}

// Per-card updates share the live terminal line. Redirected stderr gets one line per stage.
type wrapProgress struct {
	update      func(string)
	interactive bool
}

func (p wrapProgress) stage(message string) {
	if p.update != nil {
		p.update(message + "...")
	}
}

func (p wrapProgress) card(message string, current, total int) {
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
	folder, cards, err := saveWrapCards(ctx, w, images, generationID, progress)
	if err != nil {
		return nil, err
	}

	text := shareText(stats, persona)
	return &wrapResult{
		Stats:           stats,
		Persona:         persona,
		WorkspaceFolder: folder,
		Cards:           cards,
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

// coverageNote explains what the GPU figures cover, so a run left out for
// being in progress or having unknown hardware is never silently dropped.
func coverageNote(c wrapCoverage) string {
	if c.DataSource == "" && c.TaskAttempts == 0 {
		return "These stats come from a stats file."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "GPU hours are estimated from run duration × GPU count for %s of %s task %s.",
		formatCount(c.MeasuredAttempts), formatCount(c.TaskAttempts), plural(c.TaskAttempts, "attempt", "attempts"))
	if c.DataSource == wrapDataSourceMLflow {
		fmt.Fprintf(&b, " Durations come from MLflow run start and end times, so they include AI Runtime setup time."+
			" GPU types and counts are inferred from the run config saved at most %d seconds before each run started.", c.ConfigMatchWindowSeconds)
	}
	notes := []struct {
		n         int64
		one, many string
	}{
		{c.InProgressAttempts, "attempt still in progress is not counted yet.", "attempts still in progress are not counted yet."},
		{c.AttemptsWithoutDuration, "finished attempt has no end time.", "finished attempts have no end time."},
		{c.RunsWithoutHardware, "run has no matching run config.", "runs have no matching run config."},
		{c.RunsWithAmbiguousHardware, "run has conflicting run configs.", "runs have conflicting run configs."},
		{c.RunsWithInvalidHardware, "run has an unrecognized GPU type or count.", "runs have an unrecognized GPU type or count."},
	}
	for _, n := range notes {
		if n.n > 0 {
			fmt.Fprintf(&b, " %s %s", formatCount(n.n), plural(n.n, n.one, n.many))
		}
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
	renderer, colorOn := cmdio.NewRenderer(ctx, out)
	p := airio.NewPalette(renderer)
	s := r.Stats

	fmt.Fprintln(out, p.Border.Bold(true).Render(fmt.Sprintf("Your %d in a wrap, %s", s.Year, s.UserDisplayName)))
	fmt.Fprintln(out)
	rows := [][2]string{{"Workloads launched", formatCount(s.TotalRuns)}}
	if h := s.TotalGPUHours; h != nil {
		rows = append(rows, [2]string{"GPU hours (est.)", formatGPUHours(*h)}, [2]string{"GPU types tried", strconv.Itoa(s.DistinctGPUTypes)})
	}
	if g := s.FavoriteGPU; g != nil {
		rows = append(rows, [2]string{"Favorite GPU", fmt.Sprintf("%s (%.0f%% of GPU hours)", g.GPUType, g.GPUHoursShare*100)})
	}
	if l := s.LongestRun; l != nil {
		rows = append(rows, [2]string{"Longest run", formatRunLength(l.DurationSeconds) + ", " + longestRunLabel(l.Name, l)})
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
	fmt.Fprintln(out, p.Green.Render(fmt.Sprintf("Saved %d cards to your workspace folder %s", len(r.Cards), r.WorkspaceFolder.Path)))
	for _, c := range r.Cards {
		fmt.Fprintln(out, "  "+c.Name)
	}
	fmt.Fprintln(out, "Open the folder: "+airio.Link(colorOn, p.Blue, r.WorkspaceFolder.URL, r.WorkspaceFolder.URL))
}
