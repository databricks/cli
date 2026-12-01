package aircmd

import "slices"

// wrapPersona is the end-of-recap classification shown on the last card and in
// the share text.
type wrapPersona struct {
	ID string `json:"id"`
	// Article precedes Title in prose: "You are <Article> <Title>".
	Article string `json:"article"`
	Title   string `json:"title"`
	Tagline string `json:"tagline"`
}

// personaRule assigns persona when matches reports true for a user's stats.
type personaRule struct {
	persona wrapPersona
	matches func(s *wrapStats) bool
}

// Persona thresholds. Product can tune these without touching the rules.
const (
	sorcererMinGPUHours     = 10_000
	marathonMinRunSeconds   = 48 * 3600
	titanMinShare           = 0.75
	explorerMinDistinctGPUs = 4
	enthusiastMinRuns       = 500
)

// titanGPUTypes are the top-tier accelerators the Tensor Titan persona rewards.
var titanGPUTypes = []string{"H100", "H200", "B200", "B300"}

// personaRules is evaluated top to bottom; the first match wins, so order
// encodes precedence. fallbackPersona applies when nothing matches.
var personaRules = []personaRule{
	{
		persona: wrapPersona{
			ID: "big-data-sorcerer", Article: "a real", Title: "Big Data Sorcerer",
			Tagline: "You turned mountains of data into models while others were still loading it.",
		},
		matches: func(s *wrapStats) bool { return s.TotalGPUHours >= sorcererMinGPUHours },
	},
	{
		persona: wrapPersona{
			ID: "marathon-trainer", Article: "a", Title: "Marathon Trainer",
			Tagline: "Your longest run outlasted most weekends. Checkpoints are your love language.",
		},
		matches: func(s *wrapStats) bool { return s.LongestRun.DurationSeconds >= marathonMinRunSeconds },
	},
	{
		persona: wrapPersona{
			ID: "tensor-titan", Article: "a", Title: "Tensor Titan",
			Tagline: "Only the mightiest GPUs could keep up with you.",
		},
		matches: func(s *wrapStats) bool {
			return slices.Contains(titanGPUTypes, s.FavoriteGPU.GPUType) && s.FavoriteGPU.GPUHoursShare >= titanMinShare
		},
	},
	{
		persona: wrapPersona{
			ID: "ai-frontier-explorer", Article: "an", Title: "AI Frontier Explorer",
			Tagline: "You tried every accelerator on the menu and found the edge of what's possible.",
		},
		matches: func(s *wrapStats) bool { return s.DistinctGPUTypes >= explorerMinDistinctGPUs },
	},
	{
		persona: wrapPersona{
			ID: "experiment-enthusiast", Article: "an", Title: "Experiment Enthusiast",
			Tagline: "Ship, measure, repeat. Your experiment tracker needs a vacation.",
		},
		matches: func(s *wrapStats) bool { return s.TotalRuns >= enthusiastMinRuns },
	},
}

// fallbackPersona applies when no rule in personaRules matches.
var fallbackPersona = wrapPersona{
	ID: "rising-trailblazer", Article: "a", Title: "Rising Trailblazer",
	Tagline: "Every frontier model started with a first run. 2027 is yours.",
}

// classifyPersona returns the first persona whose rule matches s.
func classifyPersona(s *wrapStats) wrapPersona {
	for _, r := range personaRules {
		if r.matches(s) {
			return r.persona
		}
	}
	return fallbackPersona
}
