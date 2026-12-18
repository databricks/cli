package recap2026

import "slices"

// recapPersona is the end-of-recap classification shown on the last card and in
// the share text.
type recapPersona struct {
	ID string `json:"id"`
	// Article precedes Title in prose: "You are <Article> <Title>".
	Article string `json:"article"`
	Title   string `json:"title"`
	Tagline string `json:"tagline"`
}

// personaRule assigns persona when matches reports true for a user's stats.
type personaRule struct {
	persona recapPersona
	matches func(s *recapStats) bool
}

// Persona thresholds. Product can tune these without touching the rules.
const (
	sorcererMinGPUHours     = 1_200
	marathonMinRunSeconds   = 10 * 3600
	titanMinGPUHours        = 6
	titanMinShare           = 0.75
	explorerMinDistinctGPUs = 3
	enthusiastMinRuns       = 200
	gardenerMinActiveWeeks  = 3
	speedrunnerMinShortRuns = 5
)

// titanGPUTypes are the top-tier accelerators the Tensor Titan persona rewards.
var titanGPUTypes = []string{"H100", "H200", "B200", "B300"}

// personaRules is evaluated top to bottom; the first match wins, so order
// encodes precedence. fallbackPersona applies when nothing matches.
var personaRules = []personaRule{
	{
		persona: recapPersona{
			ID: "data-ai-sorcerer", Article: "a real", Title: "Data + AI Sorcerer",
			Tagline: "You turned mountains of data into AI models while others were still loading it.",
		},
		matches: func(s *recapStats) bool { return s.TotalGPUHours != nil && *s.TotalGPUHours >= sorcererMinGPUHours },
	},
	{
		persona: recapPersona{
			ID: "marathon-trainer", Article: "a", Title: "Marathon Trainer",
			Tagline: "You're in it for the long run. Building great models takes dedication.",
		},
		matches: func(s *recapStats) bool {
			return s.LongestRun != nil && s.LongestRun.DurationSeconds >= marathonMinRunSeconds
		},
	},
	{
		persona: recapPersona{
			ID: "experiment-enthusiast", Article: "an", Title: "Experiment Enthusiast",
			Tagline: "Ship, measure, repeat. Your experiment factory runs non stop.",
		},
		matches: func(s *recapStats) bool { return s.TotalRuns >= enthusiastMinRuns },
	},
	{
		persona: recapPersona{
			ID: "ai-frontier-explorer", Article: "an", Title: "AI Frontier Explorer",
			Tagline: "You tried every accelerator on the menu and found the edge of what's possible.",
		},
		matches: func(s *recapStats) bool { return s.DistinctGPUTypes >= explorerMinDistinctGPUs },
	},
	{
		persona: recapPersona{
			ID: "tensor-titan", Article: "a", Title: "Tensor Titan",
			Tagline: "Only the mightiest GPUs could keep up with you.",
		},
		matches: func(s *recapStats) bool {
			g := s.FavoriteGPU
			return s.TotalGPUHours != nil && *s.TotalGPUHours >= titanMinGPUHours &&
				g != nil && slices.Contains(titanGPUTypes, g.GPUType) && g.GPUHoursShare >= titanMinShare
		},
	},
	{
		persona: recapPersona{
			ID: "steady-builder", Article: "a", Title: "Steady Builder",
			Tagline: "You made time to build, week after week.",
		},
		matches: func(s *recapStats) bool { return s.ActiveWeeks >= gardenerMinActiveWeeks },
	},
	{
		persona: recapPersona{
			ID: "rapid-prototyper", Article: "a", Title: "Rapid Prototyper",
			Tagline: "You always have one more idea to try!",
		},
		matches: func(s *recapStats) bool { return s.ShortCompletedRuns >= speedrunnerMinShortRuns },
	},
	{
		persona: recapPersona{
			ID: "multi-node-conductor", Article: "a", Title: "Multi-node Conductor",
			Tagline: "You had many GPUs working at once!",
		},
		matches: func(s *recapStats) bool { return s.HasMultiNodeRun },
	},
}

// fallbackPersona applies when no rule in personaRules matches.
var fallbackPersona = recapPersona{
	ID: "rising-trailblazer", Article: "a", Title: "Rising Trailblazer",
	Tagline: "Every frontier model started with a first run. Explore what you can build next with databricks air.",
}

// classifyPersona returns the first persona whose rule matches s.
func classifyPersona(s *recapStats) recapPersona {
	for _, r := range personaRules {
		if r.matches(s) {
			p := r.persona
			// Incomplete attempt timing can leave the measured peak below the known multi-node run.
			if peak := s.PeakConcurrent; p.ID == "multi-node-conductor" && peak != nil && *peak > 1 {
				p.Tagline = "At your peak, you had " + formatCount(*peak) + " GPUs working at once."
			}
			return p
		}
	}
	return fallbackPersona
}
