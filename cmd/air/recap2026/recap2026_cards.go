package recap2026

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/cmd/air/internal/airio"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Card headers: the title card introduces the recap, every other card carries
// the campaign name.
const (
	recapTitleHeader = "YEAR IN REVIEW"
	recapCardHeader  = "YOUR 2026 RECAP"
	recapCardFooter  = "AI Runtime on Databricks"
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

// recapCard is the content of one shareable card. Kicker sits above the big
// value, label below it; either may be empty.
type recapCard struct {
	kind    cardKind
	slug    string
	header  string
	kicker  string
	value   string
	label   string
	subline string
	// hardwareLabel keeps known hardware when the run name cannot be rendered.
	hardwareLabel string
	// persona is the persona ID, which picks the persona card's illustration.
	persona string
}

// personaArts maps each persona ID to its illustration.
var personaArts = map[string]func(artColors) []artPart{
	"data-ai-sorcerer":      wizardHatArt,
	"marathon-trainer":      flagArt,
	"tensor-titan":          lightningArt,
	"ai-frontier-explorer":  compassArt,
	"experiment-enthusiast": beakerArt,
	"steady-builder":        gardenArt,
	"rapid-prototyper":      stopwatchArt,
	"multi-node-conductor":  chipStackArt,
	"rising-trailblazer":    sproutArt,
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
	return airio.FormatDuration(seconds)
}

// gpuTimeQuip restates a day or more of GPU hours as time on a single GPU.
func gpuTimeQuip(hours float64) string {
	if hours < 24 {
		return "Your GPUs say hi."
	}
	if hours >= hoursPerYear {
		return fmt.Sprintf("That's %.1f years of GPU time, packed into one.", hours/hoursPerYear)
	}
	days := int64(math.Round(hours / 24))
	return fmt.Sprintf("That's %s %s of nonstop GPU time. Your GPUs say hi.", formatCount(days), plural(days, "day", "days"))
}

// favoriteGPUQuip puts the favorite GPU in the context of every type tried.
func favoriteGPUQuip(distinctTypes int) string {
	if distinctTypes <= 1 {
		return "One GPU, all year long. Loyalty like that is rare."
	}
	return "Your pick out of all the GPU types you tried this year."
}

// runsQuip names the busiest month when the recap has one.
func runsQuip(m *busiestMonth) string {
	if m == nil {
		return "Every one of them a step closer to the model you wanted."
	}
	return fmt.Sprintf("Busiest month: %s, with %s %s. You are building something huge!", time.Month(m.Month), formatCount(m.Runs), plural(m.Runs, "run", "runs"))
}

// longestRunLabel names the run and, when known, its hardware.
func longestRunLabel(name string, r *longestRun) string {
	name = strings.TrimSpace(name)
	if r.GPUCount == 0 || r.GPUType == "" {
		return name
	}
	hardware := fmt.Sprintf("on %d × %s", r.GPUCount, r.GPUType)
	if name == "" {
		return hardware
	}
	return name + " " + hardware
}

// buildRecapCards lays out the deck: a title card, one card per stat, and the
// persona card last. A stat the recap has no data for gets no card, so no card
// shows a made-up value.
func buildRecapCards(s *recapStats, p recapPersona) []recapCard {
	greeting := "Hey, here's your"
	if name := strings.TrimSpace(s.UserDisplayName); name != "" {
		greeting = "Hey " + name + ", here's your"
	}
	cards := []recapCard{
		{
			kind:    cardTitle,
			slug:    "title",
			header:  recapTitleHeader,
			kicker:  greeting,
			value:   strconv.Itoa(s.Year),
			label:   "RECAP",
			subline: "Your AI Runtime highlights. Let's go.",
		},
		{
			kind:    cardRuns,
			slug:    "runs",
			header:  recapCardHeader,
			value:   formatCount(s.TotalRuns),
			label:   "workloads launched",
			subline: runsQuip(s.BusiestMonth),
		},
	}
	if h := s.TotalGPUHours; h != nil {
		cards = append(cards, recapCard{
			kind:    cardGPUHours,
			slug:    "gpu-hours",
			header:  recapCardHeader,
			value:   formatGPUHours(*h),
			label:   "estimated GPU hours",
			subline: gpuTimeQuip(*h),
		})
	}
	if g := s.FavoriteGPU; g != nil && g.GPUType != "" {
		cards = append(cards, recapCard{
			kind:    cardFavoriteGPU,
			slug:    "favorite-gpu",
			header:  recapCardHeader,
			kicker:  "Your go-to GPU",
			value:   g.GPUType,
			label:   fmt.Sprintf("%.0f%% of your GPU hours", g.GPUHoursShare*100),
			subline: favoriteGPUQuip(s.DistinctGPUTypes),
		})
	}
	if r := s.LongestRun; r != nil {
		subline := "Big ideas. Complex workloads. Powerful compute."
		if r.DurationSeconds < 3600 {
			subline = "Big ideas on powerful compute"
		}
		cards = append(cards, recapCard{
			kind:          cardLongestRun,
			slug:          "longest-run",
			header:        recapCardHeader,
			kicker:        "Your longest run",
			value:         formatRunLength(r.DurationSeconds),
			label:         longestRunLabel(ansi.Truncate(r.Name, maxCardRunNameRunes, "…"), r),
			hardwareLabel: longestRunLabel("", r),
			subline:       subline,
		})
	}
	if peak := s.PeakConcurrent; peak != nil {
		cards = append(cards, recapCard{
			kind:    cardPeakGPUs,
			slug:    "peak-gpus",
			header:  recapCardHeader,
			value:   formatCount(*peak),
			label:   "GPUs at once, at your peak",
			subline: "A small data center, all yours. Scaled on demand.",
		})
	}
	return append(cards, recapCard{
		kind:    cardPersona,
		slug:    "persona",
		header:  recapCardHeader,
		kicker:  "You are " + p.Article,
		value:   p.Title,
		subline: p.Tagline,
		persona: p.ID,
	})
}
