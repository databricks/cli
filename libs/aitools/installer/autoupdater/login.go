package autoupdater

import (
	"context"
	"os"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/databricks-sdk-go/useragent"
)

type loginAnswerKey struct{}

// WithLoginAnswer stores answer on ctx for testing or login-hook handoff.
func WithLoginAnswer(ctx context.Context, answer LoginAnswer) context.Context {
	return context.WithValue(ctx, loginAnswerKey{}, answer)
}

func loginAnswerOf(ctx context.Context) LoginAnswer {
	a, _ := ctx.Value(loginAnswerKey{}).(LoginAnswer)
	return a
}

// LoginInterrupt returns the signal that ended the login consent question for
// ctx, if one did.
func LoginInterrupt(ctx context.Context) os.Signal {
	return loginAnswerOf(ctx).Signal
}

// AskAtLogin evaluates whether to ask the one-time consent question during
// `databricks auth login`. When answer.Asked is true, outCtx carries answer.
func (u *Updater) AskAtLogin(ctx context.Context, exempt bool, profile string) (outCtx context.Context, answer LoginAnswer) {
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "auto-install: panic at the question: %v", r)
			outCtx, answer = ctx, LoginAnswer{}
		}
	}()
	a := u.askAtLogin(ctx, exempt, profile)
	if !a.Asked {
		return ctx, LoginAnswer{}
	}
	return WithLoginAnswer(ctx, a), a
}

func (u *Updater) askAtLogin(ctx context.Context, exempt bool, profile string) LoginAnswer {
	if u.onboarding == nil {
		return LoginAnswer{}
	}
	if skills.AgentFeaturesDisabled(ctx) || !cmdio.IsPagerSupported(ctx) || useragent.AgentProvider() != "" {
		return LoginAnswer{}
	}
	if agent.NotAnAgent(ctx) {
		return LoginAnswer{}
	}
	in := u.collectInputs(ctx, exempt)
	if !eligible(in) {
		return LoginAnswer{}
	}
	state, err := consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return LoginAnswer{}
	}
	if state.Consent() != consent.Unknown || state.ConsentAsked {
		return LoginAnswer{}
	}
	tools, err := u.planTools(quietContext(ctx), state, true)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return LoginAnswer{}
	}
	names := tools.newAgentDisplayNames()
	if len(names) == 0 {
		log.Debugf(ctx, "auto-install: not asking: a first install would give no coding agent the tools")
		return LoginAnswer{}
	}
	if state.ID != "" && installer.InHoldout(state.ID) {
		log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
		return LoginAnswer{}
	}
	gateCtx, cancel := context.WithTimeout(ctx, u.gateTimeout)
	on, err := u.gateOn(gateCtx, in.Version)
	cancel()
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: could not resolve the gate: %v", err)
		return LoginAnswer{}
	}
	if !on {
		log.Debugf(ctx, "auto-install: not asking: %s", reasonGateOff)
		return LoginAnswer{}
	}
	if state.ID == "" {
		id, err := consent.EnsureID(ctx, u.newID())
		if err != nil {
			log.Debugf(ctx, "auto-install: not asking: could not save the state: %v", err)
			return LoginAnswer{}
		}
		if installer.InHoldout(id) {
			log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
			return LoginAnswer{}
		}
	}
	return u.onboarding.AskConsent(ctx, names, profile)
}
