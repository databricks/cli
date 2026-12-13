package autoupdater

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/aitools/installer/consent"
)

func nextAttempt(prior consent.State, version string, now time.Time) int {
	if prior.LastVersion != version || prior.Attempts >= MaxAttempts {
		return 1
	}
	// Check forward elapsed time directly rather than waited so a clock
	// stepped back still advances the attempt count instead of looping at 1.
	if at := lastActivity(prior); !at.IsZero() && now.Sub(at) >= CheckInterval {
		return 1
	}
	return prior.Attempts + 1
}

func applyRecord(s *consent.State, version string, attempts int, id string, now time.Time) {
	s.LastVersion = version
	s.Attempts = attempts
	if attempts == 0 {
		s.Installing = false
		s.PluginAgents = nil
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

func applyStartAttempt(s *consent.State, version string, attempt int, id string, now time.Time) bool {
	if s.OptedOut {
		return false
	}
	applyRecord(s, version, attempt, id, now)
	return true
}

func applyGateFailure(s *consent.State, version, id string, now time.Time) {
	applyRecord(s, version, MaxAttempts, id, time.Time{})
	s.LastRun = now.UTC()
}

func applyUnfinished(s *consent.State, version, id string, now time.Time) {
	installing, pluginAgents, digest := s.Installing, s.PluginAgents, s.InstallStateDigest
	applyRecord(s, version, 0, id, now)
	s.Installing, s.PluginAgents, s.InstallStateDigest = installing, pluginAgents, digest
}

func settleState(ctx context.Context, version, id string, now time.Time) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		applyRecord(s, version, 0, id, now)
	})
}

func startAttempt(ctx context.Context, version string, attempt int, id string, now time.Time) (started bool, err error) {
	err = consent.UpdateState(ctx, func(s *consent.State) {
		started = applyStartAttempt(s, version, attempt, id, now)
	})
	return started, err
}

func recordGateFailure(ctx context.Context, version, id string, now time.Time) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		applyGateFailure(s, version, id, now)
	})
}

func recordUnfinished(ctx context.Context, version, id string, now time.Time) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		applyUnfinished(s, version, id, now)
	})
}

func markInstalling(ctx context.Context, pluginAgents []string) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = true
		s.PluginAgents = pluginAgents
	})
}

func saveDigestState(ctx context.Context, digest string) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.InstallStateDigest = digest
	})
}

func saveID(ctx context.Context, id string) (string, error) {
	err := consent.UpdateState(ctx, func(s *consent.State) {
		if s.ID == "" {
			s.ID = id
		}
		id = s.ID
	})
	return id, err
}
