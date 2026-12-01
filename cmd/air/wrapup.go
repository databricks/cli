package aircmd

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	"github.com/spf13/cobra"
)

// `air run --wrap-up-2026` generates the recap instead of submitting a workload.
const (
	wrapUpFlag        = "wrap-up-2026"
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

// wrapShareURLs are the prefilled share links printed after the cards.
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

// addWrapUpFlags registers the wrap-up flags on `air run`.
func addWrapUpFlags(cmd *cobra.Command, wrapUp *bool, statsFile *string) {
	cmd.Flags().BoolVar(wrapUp, wrapUpFlag, false, "Generate your 2026 AI Runtime recap cards and save them to your workspace, instead of submitting a workload")
	cmd.Flags().StringVar(statsFile, wrapStatsFileFlag, "", "(dev) With --wrap-up-2026, load stats from a JSON file shaped like the stats endpoint response")
	_ = cmd.Flags().MarkHidden(wrapStatsFileFlag)
}

// validateWrapUpFlags rejects workload flags in wrap-up mode, where they would
// otherwise be silently ignored.
func validateWrapUpFlags(cmd *cobra.Command) error {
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

// rejectWrapOnlyFlags keeps the wrap-up dev flag out of a normal run.
func rejectWrapOnlyFlags(cmd *cobra.Command) error {
	if cmd.Flags().Changed(wrapStatsFileFlag) {
		return fmt.Errorf("--%s only applies with --%s", wrapStatsFileFlag, wrapUpFlag)
	}
	return nil
}

// wrapStatsClientFor returns the stats source: the --wrap-stats-file fixture
// when set, otherwise the default client.
func wrapStatsClientFor(statsFile string) wrapStatsClient {
	if statsFile != "" {
		return fileWrapStatsClient{path: statsFile}
	}
	return fixtureWrapStatsClient{}
}

// runWrapUp renders the recap cards in memory, saves them to a new folder in
// the user's workspace, and prints where they went plus the share links. It
// reports success only after every card is uploaded.
func runWrapUp(ctx context.Context, cmd *cobra.Command, w *databricks.WorkspaceClient, client wrapStatsClient, now time.Time) error {
	jsonOut := root.OutputType(cmd) == flags.OutputJSON
	var result *wrapResult
	err := withSpinner(ctx, !jsonOut, "Saving your 2026 wrap cards to your workspace…", func() error {
		var err error
		result, err = buildWrapResult(ctx, w, client, wrapGenerationID(now))
		return err
	})
	if err != nil {
		return err
	}
	if jsonOut {
		return renderEnvelope(ctx, result)
	}
	printWrapSummary(ctx, cmd.OutOrStdout(), result)
	return nil
}

// buildWrapResult fetches the stats, classifies the persona, renders the cards,
// and uploads them to a new generation folder.
func buildWrapResult(ctx context.Context, w *databricks.WorkspaceClient, client wrapStatsClient, generationID string) (*wrapResult, error) {
	stats, err := client.GetWrapStats(ctx, wrapYear)
	if err != nil {
		return nil, err
	}
	if err := stats.validate(); err != nil {
		return nil, fmt.Errorf("invalid wrap stats: %w", err)
	}

	persona := classifyPersona(stats)
	images, err := renderWrapCards(buildWrapCards(stats, persona))
	if err != nil {
		return nil, err
	}
	folder, cards, err := saveWrapCards(ctx, w, images, generationID)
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

// shareText is the prefilled post: the persona plus the headline stat.
func shareText(s *wrapStats, p wrapPersona) string {
	return fmt.Sprintf("I'm %s %s on Databricks AI Runtime: %s GPU hours in %d ✨ %s",
		p.Article, p.Title, formatGPUHours(s.TotalGPUHours), s.Year, wrapHashtag)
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

// printWrapSummary writes the text-mode recap: stats, persona, card paths, and
// share links.
func printWrapSummary(ctx context.Context, out io.Writer, r *wrapResult) {
	renderer, colorOn := cmdio.NewRenderer(ctx, out)
	p := newPalette(renderer)
	s := r.Stats

	fmt.Fprintln(out, p.border.Bold(true).Render(fmt.Sprintf("Your %d in a wrap, %s", s.Year, s.UserDisplayName)))
	fmt.Fprintln(out)
	rows := [][2]string{
		{"Workloads launched", formatCount(s.TotalRuns)},
		{"GPU hours", formatGPUHours(s.TotalGPUHours)},
		{"Favorite GPU", fmt.Sprintf("%s (%.0f%% of GPU hours)", s.FavoriteGPU.GPUType, s.FavoriteGPU.GPUHoursShare*100)},
		{"GPU types tried", strconv.Itoa(s.DistinctGPUTypes)},
		{"Longest run", fmt.Sprintf("%s, %s on %d × %s", formatRunLength(s.LongestRun.DurationSeconds), s.LongestRun.Name, s.LongestRun.GPUCount, s.LongestRun.GPUType)},
		{"Peak GPUs at once", formatCount(int64(s.PeakConcurrent))},
		{"Busiest month", fmt.Sprintf("%s (%s runs)", time.Month(s.BusiestMonth.Month), formatCount(s.BusiestMonth.Runs))},
	}
	for _, row := range rows {
		fmt.Fprintf(out, "  %s %s\n", p.n8.Render(cmdio.PadRight(row[0], 20)), p.n12.Render(row[1]))
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, p.green.Bold(true).Render(fmt.Sprintf("You are %s %s", r.Persona.Article, r.Persona.Title)))
	fmt.Fprintln(out, "  "+r.Persona.Tagline)

	fmt.Fprintln(out)
	fmt.Fprintln(out, p.green.Render(fmt.Sprintf("Saved %d cards to your workspace folder %s", len(r.Cards), r.WorkspaceFolder.Path)))
	for _, c := range r.Cards {
		fmt.Fprintln(out, "  "+c.Name)
	}
	fmt.Fprintln(out, "Open the folder: "+link(colorOn, p.blue, r.WorkspaceFolder.URL, r.WorkspaceFolder.URL))

	fmt.Fprintln(out)
	fmt.Fprintln(out, "Share text:")
	fmt.Fprintln(out, "  "+r.ShareText)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Share on X:")
	fmt.Fprintln(out, "  "+r.ShareURLs.X)
	fmt.Fprintln(out, "Share on LinkedIn:")
	fmt.Fprintln(out, "  "+r.ShareURLs.LinkedIn)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "The links prefill the post text only. Download a card from the folder and attach it before posting.")
}
