package installer

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/aitools/installer/consent"
)

// nextAttempt returns the number of the attempt a run for version makes after
// prior: 1 for a version the state has not failed for, after retries were
// exhausted or a gate lookup failed, or once checkInterval has passed since
// the last attempt.
func nextAttempt(prior consent.State, version string, now time.Time) int {
	if prior.LastVersion != version || prior.Attempts >= maxAttempts {
		return 1
	}
	// Check forward elapsed time directly rather than waited so a clock
	// stepped back still advances the attempt count instead of looping at 1.
	if at := lastActivity(prior); !at.IsZero() && now.Sub(at) >= checkInterval {
		return 1
	}
	return prior.Attempts + 1
}

// applyRecord stores the outcome of a run for version in s: attempts is 0
// when the cycle is settled (storing now in LastRun), or the number of failed
// attempts so far (storing now in LastAttempt). It changes only the fields a
// run owns, so an opt-out stored while the run was installing is kept.
func applyRecord(s *consent.State, version string, attempts int, id string, now time.Time) {
	s.LastVersion = version
	s.Attempts = attempts
	if attempts == 0 {
		s.Installing = false
		s.PluginAgents = nil
		s.InstallAgents = nil
		s.InstallSkills = nil
		s.InstallStateDigest = ""
		s.LastAttempt = time.Time{}
		s.LastRun = now.UTC()
	} else {
		s.LastAttempt = now.UTC()
	}
	if s.ID == "" {
		s.ID = id
	}
}

// applyStartAttempt records attempt as applyRecord does, unless s is opted
// out, and reports whether it did.
func applyStartAttempt(s *consent.State, version string, attempt int, id string, now time.Time) bool {
	if s.OptedOut {
		return false
	}
	applyRecord(s, version, attempt, id, now)
	return true
}

// applyGateFailure records a failed gate lookup for version at now. It uses
// up the day's retry budget without starting an attempt, so no run looks the
// gate up again until checkInterval has passed.
func applyGateFailure(s *consent.State, version, id string, now time.Time) {
	applyRecord(s, version, maxAttempts, id, time.Time{})
	s.LastRun = now.UTC()
}

// applyUnfinished settles version at now as applyRecord does with attempts 0,
// but keeps State.Installing, State.PluginAgents, State.InstallAgents,
// State.InstallSkills, and State.InstallStateDigest: the first install was
// refused the skills, so an agent did not get its tools, and a later run
// finishes the install.
func applyUnfinished(s *consent.State, version, id string, now time.Time) {
	installing, pluginAgents, installAgents, installSkills, digest := s.Installing, s.PluginAgents, s.InstallAgents, s.InstallSkills, s.InstallStateDigest
	applyRecord(s, version, 0, id, now)
	s.Installing, s.PluginAgents, s.InstallAgents, s.InstallSkills, s.InstallStateDigest = installing, pluginAgents, installAgents, installSkills, digest
}

// settleState stores the settled cycle of a run for version (see
// applyRecord). It re-reads the state, so an opt-out stored while the run was
// installing is kept.
func settleState(ctx context.Context, version, id string, now time.Time) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		applyRecord(s, version, 0, id, now)
	})
}

// startAttempt records attempt as settleState records a settled cycle, unless
// the state is opted out by then, and reports whether it did. A run counts
// the attempt right before it installs, so an opt-out stored after the run
// read the state (during the gate lookup, say) still stops it.
func startAttempt(ctx context.Context, version string, attempt int, id string, now time.Time) (started bool, err error) {
	err = consent.UpdateState(ctx, func(s *consent.State) {
		started = applyStartAttempt(s, version, attempt, id, now)
	})
	return started, err
}

// recordGateFailure stores a failed gate lookup for version at now (see
// applyGateFailure).
func recordGateFailure(ctx context.Context, version, id string, now time.Time) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		applyGateFailure(s, version, id, now)
	})
}

// recordUnfinished stores the settled cycle of a run for version whose first
// install stays unfinished (see applyUnfinished).
func recordUnfinished(ctx context.Context, version, id string, now time.Time) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		applyUnfinished(s, version, id, now)
	})
}
