package autoupdate

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/aitools/autoinstall"
)

func nextAttempt(prior autoinstall.State, version string, now time.Time) int {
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

func applyRecord(s *autoinstall.State, version string, attempts int, id string, now time.Time) {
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

func applyStartAttempt(s *autoinstall.State, version string, attempt int, id string, now time.Time) bool {
	if s.OptedOut {
		return false
	}
	applyRecord(s, version, attempt, id, now)
	return true
}

func applyGateFailure(s *autoinstall.State, version, id string, now time.Time) {
	applyRecord(s, version, MaxAttempts, id, time.Time{})
	s.LastRun = now.UTC()
}

func applyUnfinished(s *autoinstall.State, version, id string, now time.Time) {
	installing, pluginAgents, digest := s.Installing, s.PluginAgents, s.InstallStateDigest
	applyRecord(s, version, 0, id, now)
	s.Installing, s.PluginAgents, s.InstallStateDigest = installing, pluginAgents, digest
}

func settleState(ctx context.Context, version, id string, now time.Time) error {
	return autoinstall.UpdateState(ctx, func(s *autoinstall.State) {
		applyRecord(s, version, 0, id, now)
	})
}

func startAttempt(ctx context.Context, version string, attempt int, id string, now time.Time) (started bool, err error) {
	err = autoinstall.UpdateState(ctx, func(s *autoinstall.State) {
		started = applyStartAttempt(s, version, attempt, id, now)
	})
	return started, err
}

func recordGateFailure(ctx context.Context, version, id string, now time.Time) error {
	return autoinstall.UpdateState(ctx, func(s *autoinstall.State) {
		applyGateFailure(s, version, id, now)
	})
}

func recordUnfinished(ctx context.Context, version, id string, now time.Time) error {
	return autoinstall.UpdateState(ctx, func(s *autoinstall.State) {
		applyUnfinished(s, version, id, now)
	})
}

func markInstalling(ctx context.Context, pluginAgents []string) error {
	return autoinstall.UpdateState(ctx, func(s *autoinstall.State) {
		s.Installing = true
		s.PluginAgents = pluginAgents
	})
}

func saveDigestState(ctx context.Context, digest string) error {
	return autoinstall.UpdateState(ctx, func(s *autoinstall.State) {
		s.InstallStateDigest = digest
	})
}

func saveID(ctx context.Context, id string) (string, error) {
	err := autoinstall.UpdateState(ctx, func(s *autoinstall.State) {
		if s.ID == "" {
			s.ID = id
		}
		id = s.ID
	})
	return id, err
}
