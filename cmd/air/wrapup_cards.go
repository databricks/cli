package aircmd

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Card headers: the title card introduces the recap, every other card carries
// the campaign name.
const (
	wrapTitleHeader = "YEAR IN REVIEW"
	wrapCardHeader  = "YOUR 2026 IN A WRAP"
	wrapCardFooter  = "AI Runtime on Databricks"
)

// maxCardRunNameRunes keeps a long workload name from overflowing its card.
const maxCardRunNameRunes = 32

// hoursPerYear converts GPU hours into the "years of GPU time" quip.
const hoursPerYear = 24 * 365

// cardKind selects a card's layout and palette.
type cardKind int

const (
	cardTitle cardKind = iota
	cardRuns
	cardGPUHours
	cardFavoriteGPU
	cardLongestRun
	cardPeakGPUs
	cardPersona
)

// wrapCard is the content of one shareable card. Kicker sits above the big
// value, label below it; either may be empty.
type wrapCard struct {
	kind    cardKind
	slug    string
	header  string
	kicker  string
	value   string
	label   string
	subline string
	// persona is the persona ID, which picks the persona card's illustration.
	persona string
}

// personaArts maps each persona ID to its illustration.
var personaArts = map[string]func(artColors) []artPart{
	"big-data-sorcerer":     wizardHatArt,
	"marathon-trainer":      flagArt,
	"tensor-titan":          lightningArt,
	"ai-frontier-explorer":  compassArt,
	"experiment-enthusiast": beakerArt,
	"rising-trailblazer":    sproutArt,
}

// personaArt returns the illustration for a persona ID. A persona added to
// personaRules without art yet gets the sprout rather than a blank card.
func personaArt(id string) func(artColors) []artPart {
	if art, ok := personaArts[id]; ok {
		return art
	}
	return sproutArt
}

// numberPrinter formats counts with thousands separators ("1,284").
var numberPrinter = message.NewPrinter(language.English)

func formatCount(n int64) string {
	return numberPrinter.Sprintf("%d", n)
}

// formatGPUHours rounds to whole hours; fractions are noise at recap scale.
func formatGPUHours(h float64) string {
	return formatCount(int64(math.Round(h)))
}

// formatRunLength drops seconds, which only clutter a multi-hour duration.
func formatRunLength(seconds int64) string {
	if seconds >= 60 {
		seconds -= seconds % 60
	}
	return formatDuration(seconds)
}

// gpuTimeQuip restates GPU hours as wall-clock time on a single GPU.
func gpuTimeQuip(hours float64) string {
	if hours >= hoursPerYear {
		return fmt.Sprintf("That's %.1f years of GPU time, packed into one.", hours/hoursPerYear)
	}
	days := max(int64(math.Round(hours/24)), 1)
	unit := "days"
	if days == 1 {
		unit = "day"
	}
	return fmt.Sprintf("That's %s %s of nonstop GPU time. Your GPUs say hi.", formatCount(days), unit)
}

// favoriteGPUQuip puts the favorite GPU in the context of every type tried.
func favoriteGPUQuip(distinctTypes int) string {
	if distinctTypes <= 1 {
		return "One GPU, all year long. Loyalty like that is rare."
	}
	return fmt.Sprintf("Your pick out of the %d GPU types you tried this year.", distinctTypes)
}

// buildWrapCards lays out the deck: a title card, one card per stat, and the
// persona card last.
func buildWrapCards(s *wrapStats, p wrapPersona) []wrapCard {
	return []wrapCard{
		{
			kind:    cardTitle,
			slug:    "title",
			header:  wrapTitleHeader,
			kicker:  "Hey " + s.UserDisplayName + ", here's your",
			value:   strconv.Itoa(s.Year),
			label:   "IN A WRAP",
			subline: "Every run, every GPU hour, one recap. Let's go.",
		},
		{
			kind:    cardRuns,
			slug:    "runs",
			header:  wrapCardHeader,
			value:   formatCount(s.TotalRuns),
			label:   "workloads launched",
			subline: fmt.Sprintf("Busiest month: %s, with %s runs. Somebody had a deadline.", time.Month(s.BusiestMonth.Month), formatCount(s.BusiestMonth.Runs)),
		},
		{
			kind:    cardGPUHours,
			slug:    "gpu-hours",
			header:  wrapCardHeader,
			value:   formatGPUHours(s.TotalGPUHours),
			label:   "GPU hours",
			subline: gpuTimeQuip(s.TotalGPUHours),
		},
		{
			kind:    cardFavoriteGPU,
			slug:    "favorite-gpu",
			header:  wrapCardHeader,
			kicker:  "Your go-to GPU",
			value:   s.FavoriteGPU.GPUType,
			label:   fmt.Sprintf("%.0f%% of your GPU hours", s.FavoriteGPU.GPUHoursShare*100),
			subline: favoriteGPUQuip(s.DistinctGPUTypes),
		},
		{
			kind:    cardLongestRun,
			slug:    "longest-run",
			header:  wrapCardHeader,
			kicker:  "Your longest run",
			value:   formatRunLength(s.LongestRun.DurationSeconds),
			label:   fmt.Sprintf("%s on %d × %s", truncate(s.LongestRun.Name, maxCardRunNameRunes), s.LongestRun.GPUCount, s.LongestRun.GPUType),
			subline: "Patience is a hyperparameter, and you tuned it.",
		},
		{
			kind:    cardPeakGPUs,
			slug:    "peak-gpus",
			header:  wrapCardHeader,
			value:   formatCount(int64(s.PeakConcurrent)),
			label:   "GPUs at once, at your peak",
			subline: "A small data center, all yours. No ticket required.",
		},
		{
			kind:    cardPersona,
			slug:    "persona",
			header:  wrapCardHeader,
			kicker:  "You are " + p.Article,
			value:   p.Title,
			subline: p.Tagline,
			persona: p.ID,
		},
	}
}
