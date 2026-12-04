package aitools

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/mcp"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// promptTimeout bounds the wait for an answer at the question. Tests lower it.
var promptTimeout = time.Minute

// typedAheadWindow is how soon after the question is shown a reply counts as
// typed before it was shown: a line typed ahead is read at once, while nobody
// reads the question and answers it that fast. It covers the input that the
// terminal flush of cmdio.AskCancelableAfterQuestion cannot discard. The
// window starts when the question's write returns. Tests lower it.
var typedAheadWindow = 300 * time.Millisecond

// newID is autoinstall.NewID; tests replace it.
var newID = autoinstall.NewID

// boundUploadConfig is mcp.BoundUploadConfig; tests replace it.
var boundUploadConfig = mcp.BoundUploadConfig

// skippedNotice is printed when the question was answered with neither yes nor
// no, or the answer could not be saved. It is indented as the card is.
const skippedNotice = "  Skipped. To install Databricks AI tools later, run: databricks aitools install"

// loginAnswerKey is the context key of the loginAnswer that AskAtLogin puts
// in the context of its command for AutoInstall.
type loginAnswerKey struct{}

// loginAnswerOf returns the answer to the question that the command of ctx
// asked, if it asked.
func loginAnswerOf(ctx context.Context) loginAnswer {
	a, _ := ctx.Value(loginAnswerKey{}).(loginAnswer)
	return a
}

// AskAtLogin asks the user of `databricks auth login`, after the login saved
// the profile, whether to install Databricks AI tools for the coding agents
// on this machine and keep them up to date (see autoinstall.AskAtLogin).
// "Yes" stores the consent, so AutoInstall, which the root command runs after
// the login, installs them, and says so when that fails. "No" stores the
// opt-out. Any other end leaves the consent unknown; the question is never
// asked again either way. It never fails the login and never writes to
// stdout.
//
// Ctrl+C at the question is recorded as an unanswered question, and
// AutoInstall then returns the signal without installing, so the root command
// ends the CLI by it.
//
// profile is the profile that the login saved. A login whose question was
// shown uploads its telemetry with it (see startLoginUpload): `auth login`
// resolves no auth of its own, so its events would otherwise be dropped. A
// login that asked nothing sends nothing it did not send before.
func AskAtLogin(cmd *cobra.Command, profile string) {
	ctx := cmd.Context()
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "auto-install: panic at the question: %v", r)
		}
	}()
	if a := askAtLogin(ctx, skipsAutoInstall(cmd), profile); a.asked {
		cmd.SetContext(context.WithValue(ctx, loginAnswerKey{}, a))
	}
}

// startLoginUpload resolves, in the background, the config that a login whose
// question was shown uploads its telemetry with: that of profile, the profile
// that the login just saved, as `aitools mcp` uploads with the profile it
// bound. It runs while the user answers, so the end of the question rarely
// waits for it. The config never refreshes a token and makes no request until
// the upload, except a host metadata lookup bounded by root.TelemetryAuthBudget,
// which the CLI usually has cached from the login. A profile that does not
// resolve uploads nothing, and says so only in the debug log. Nothing is
// resolved when telemetry is disabled.
func startLoginUpload(ctx context.Context, profile string) *root.PendingAuth {
	if telemetry.Disabled(ctx) {
		return nil
	}
	// The login saves the profile to this file, or to ~/.databrickscfg when it
	// is unset.
	configFile := env.Get(ctx, "DATABRICKS_CONFIG_FILE")
	budget := root.TelemetryAuthBudget
	p := &root.PendingAuth{Done: make(chan struct{}), Deadline: time.Now().Add(budget)}
	resolve := boundUploadConfig
	go func() {
		// Logged once the resolution counts as finished.
		defer log.Debugf(ctx, "telemetry: finished resolving profile %s to upload with", profile)
		defer close(p.Done)
		defer func() {
			if r := recover(); r != nil {
				log.Debugf(ctx, "telemetry: resolving profile %s to upload with panicked: %v", profile, r)
			}
		}()
		cfg, err := resolve(ctx, profile, configFile, budget)
		if err != nil {
			log.Debugf(ctx, "telemetry: cannot resolve profile %s to upload with: %s", profile, err)
			return
		}
		p.Cfg = cfg
	}()
	return p
}

// setUpload makes the run of ctx upload its telemetry with the config that
// startLoginUpload resolved, if it resolved one. With wait set, it waits for
// an unfinished resolution until its deadline; otherwise only a resolution
// that has finished counts.
func setUpload(ctx context.Context, p *root.PendingAuth, wait bool) {
	if p == nil {
		return
	}
	if wait && !p.Wait() {
		log.Debugf(ctx, "telemetry: profile not resolved within %s; not uploading telemetry", root.TelemetryAuthBudget)
		return
	}
	if !wait && !p.Finished() {
		log.Debugf(ctx, "telemetry: profile not resolved yet; not uploading telemetry")
		return
	}
	if p.Cfg != nil {
		telemetry.SetUploadConfig(ctx, p.Cfg)
	}
}

// loginAnswer is what the question at login got.
type loginAnswer struct {
	// asked is set when the question was shown.
	asked bool
	// answer is the user's answer: ConsentUnknown when the question was not
	// answered (it ran out of time, stdin was closed, Ctrl+C was pressed, or
	// the reply was neither yes nor no). It is stored unless saving it failed
	// (see stored), and a "yes" does not replace an opt-out that was stored
	// while the question waited.
	answer autoinstall.Consent
	// previous is the answer that was stored before.
	previous autoinstall.Consent
	// stored is set when the answer was stored as the consent or the opt-out.
	stored bool
	// sig is the signal that ended the question, if one did.
	sig os.Signal
}

// logLoginAnswer logs the consent event of the question that got a. A
// question that got no answer leaves a.previous at its zero value,
// ConsentUnknown, which is right: the question is shown only while the
// consent is unknown (see autoinstall.MarkConsentAsked).
func logLoginAnswer(ctx context.Context, a *loginAnswer) {
	autoinstall.LogConsent(ctx, protos.AitoolsConsentOccasionAuthLoginQuestion, a.answer, a.previous)
}

// agreed reports whether the user agreed at the question and the consent was
// stored.
func (a loginAnswer) agreed() bool {
	return a.stored && a.answer == autoinstall.ConsentGiven
}

// askAtLogin asks the question of AskAtLogin when all of these hold: the user
// can see and answer it (stdin, stdout and stderr are terminals), no coding agent runs the CLI, the run is eligible
// (see autoinstall.Eligible), the user never answered and was never asked, a
// first install would give tools to at least one coding agent, and both
// gateOn and asksMachine allow asking for this version and machine. If gateOn
// fails, it asks nothing and records nothing. profile is that of AskAtLogin.
func askAtLogin(ctx context.Context, skippedCommand bool, profile string) loginAnswer {
	// Most logins stop here, before anything is read. The agent features
	// switch turns the question off like any other nudge.
	// A login with stdout redirected or piped is not watched at a terminal:
	// nothing is asked, so nothing is recorded either.
	if skills.AgentFeaturesDisabled(ctx) || !cmdio.IsPagerSupported(ctx) || useragent.AgentProvider() != "" {
		return loginAnswer{}
	}
	// A run that does not notice agents (DATABRICKS_NOT_AN_AGENT) never auto-installs (see AutoInstall), so a
	// "yes" would promise what it does not do.
	if agent.NotAnAgent(ctx) {
		return loginAnswer{}
	}
	in := autoInstallInputs(ctx, skippedCommand)
	if !autoinstall.Eligible(in) {
		return loginAnswer{}
	}
	state, err := autoinstall.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return loginAnswer{}
	}
	if state.Consent() != autoinstall.ConsentUnknown || state.ConsentAsked {
		return loginAnswer{}
	}
	// The install after a yes is the one with the plugins.
	tools, err := planTools(quietContext(ctx), state, true)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return loginAnswer{}
	}
	names := tools.newAgents()
	if len(names) == 0 {
		log.Debugf(ctx, "auto-install: not asking: a first install would give no coding agent the tools")
		return loginAnswer{}
	}
	// A stored ID decides the holdout without the gate lookup.
	if state.ID != "" && !asksMachine(state.ID) {
		log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
		return loginAnswer{}
	}
	gateCtx, cancel := context.WithTimeout(ctx, gateTimeout)
	on, err := gateOn(gateCtx, in.Version)
	cancel()
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: could not resolve the gate: %v", err)
		return loginAnswer{}
	}
	if !on {
		log.Debugf(ctx, "auto-install: not asking: %s", autoinstall.ReasonGateOff)
		return loginAnswer{}
	}
	if state.ID == "" {
		// The holdout is the bucket of the machine's ID. It is stored, so that
		// the run after a "yes" and every later login use the same bucket.
		id, err := autoinstall.SaveID(ctx, newID())
		if err != nil {
			log.Debugf(ctx, "auto-install: not asking: could not save the state: %v", err)
			return loginAnswer{}
		}
		if !asksMachine(id) {
			log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
			return loginAnswer{}
		}
	}
	return askConsent(ctx, names, profile)
}

// asksMachine reports whether the question is asked on the machine with the
// ID id. A machine in the holdout never auto-installs, so it is not asked.
func asksMachine(id string) bool {
	return !autoinstall.InHoldout(autoinstall.Bucket(id))
}

// askConsent asks whether to install for the agents names and stores the
// answer. Only what is typed after the question is shown answers it: what was
// typed at the terminal before, such as a "y" or an Enter typed while the
// login ran, also a "y" not ended by Enter, is discarded once the question is
// shown, and a line read within typedAheadWindow of the question is discarded
// too (see askUntilReplied). The question has no default, and an empty reply
// asks again: the card above the question is shown once, and only its last
// line, which takes the answer, is asked again. The question is recorded as asked before it is shown, so
// it is asked once even when it is never answered: the process is killed,
// stdin is closed, Ctrl+C is pressed, nobody answers within promptTimeout, or
// the answer is neither yes nor no.
//
// A question that was shown makes the run upload its telemetry with profile.
// The config for that resolves while the user answers (see startLoginUpload).
// A question that Ctrl+C ended does not wait for it.
func askConsent(ctx context.Context, names []string, profile string) loginAnswer {
	marked, err := autoinstall.MarkConsentAsked(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: could not save the state: %v", err)
		return loginAnswer{}
	}
	if !marked {
		// Another CLI process asked, or the user answered, since the state
		// was read.
		return loginAnswer{}
	}
	a := loginAnswer{asked: true}
	upload := startLoginUpload(ctx, profile)
	// However the question ends, also by a panic, it is logged with the answer
	// it got by then, and the run is then set to upload it.
	defer func() { setUpload(ctx, upload, a.sig == nil) }()
	defer logLoginAnswer(ctx, &a)
	actx, cancel := context.WithTimeout(ctx, promptTimeout)
	defer cancel()
	// Ctrl+C ends the question. It stays unanswered, and the signal is
	// returned for the CLI to end by.
	actx, stop := notifyInterrupt(actx, os.Interrupt)
	// Stops catching Ctrl+C even after a panic; stopping again does nothing.
	defer stop()
	cmdio.LogString(ctx, consentCard(ctx, names))
	reply, err := askUntilReplied(actx, consentQuestion)
	a.sig = stop()
	if err == nil && a.sig != nil {
		// Ctrl+C right after an answer: the user asked the CLI to stop.
		err = errInterrupted
	}
	if err != nil {
		log.Debugf(ctx, "auto-install: the question was not answered: %v", err)
		// End the question's line.
		cmdio.LogString(ctx, "")
		return a
	}
	a.answer = parseConsentAnswer(reply)
	switch a.answer {
	case autoinstall.ConsentGiven:
		a.previous, err = autoinstall.GiveConsentIfUnknown(ctx)
		switch {
		case err != nil:
			log.Warnf(ctx, "Could not save the answer: %v", err)
			cmdio.LogString(ctx, skippedNotice)
		case a.previous == autoinstall.ConsentOptedOut:
			log.Debugf(ctx, "auto-install: kept the opt-out stored while the question waited")
		default:
			a.stored = true
		}
	case autoinstall.ConsentOptedOut:
		a.previous, a.stored = decline(ctx)
	default:
		log.Debugf(ctx, "auto-install: the answer was neither yes nor no")
		cmdio.LogString(ctx, skippedNotice)
	}
	return a
}

// decline stores a "no" to the question as the opt-out. It returns the answer
// stored before, and whether it stored the opt-out.
func decline(ctx context.Context) (previous autoinstall.Consent, stored bool) {
	previous, err := autoinstall.Decline(ctx)
	if err != nil {
		// This process honors the answer anyway (see autoinstall.Declined),
		// and the question is not asked again.
		log.Warnf(ctx, "Could not save the answer: %v", err)
		cmdio.LogString(ctx, skippedNotice)
		return previous, false
	}
	cmdio.LogString(ctx, "  Skipped. You won't be asked again; to install Databricks AI tools later, run: databricks aitools install")
	return previous, true
}

// consentCard is the short card shown above consentQuestion: it says what is
// installed for the agents names, that only skills update automatically (see
// updateFlags.keepModified), and how to turn automatic installs off. It
// is shown once, however often the question is asked. It is written to
// stderr, but its styling follows stdout, as the cmdio color helpers do:
// with NO_COLOR set it is plain.
func consentCard(ctx context.Context, names []string) string {
	return "\n" +
		"  " + cmdio.Cyan(ctx, "✦") + " " + cmdio.Bold(ctx, "Make your coding agents work better with Databricks") + "\n" +
		"\n" +
		"  Install Databricks AI tools for " + joinWithAnd(names) + ".\n" +
		"\n" +
		"  Skills update automatically with each new CLI version. To update plugins, run: " + cmdio.Bold(ctx, "databricks aitools update") + "\n" +
		"  To turn off automatic installs and updates: " + cmdio.Bold(ctx, "databricks aitools auto-install disable") + "\n"
}

// consentQuestion is the line below consentCard that takes the answer.
const consentQuestion = "  Install? " + consentHint

// joinWithAnd joins names as a sentence lists them: "a", "a and b",
// "a, b, and c". askAtLogin asks nothing when no coding agent would get the
// tools; a plan that installs nothing still has a notice it never shows (see
// installingNotice).
func joinWithAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + ", and " + names[last]
}

// consentHint shows the answers to the question. Neither is the default.
const consentHint = "[y/n]"

// askUntilReplied asks question until it gets a reply that is not empty and
// was typed after the question was shown. What was typed at the stdin
// terminal before the question is discarded (see
// cmdio.AskCancelableAfterQuestion). A reply read within typedAheadWindow of
// the question's write returning was typed before it where that cannot be
// discarded, so it is discarded too and the question is asked again on a new
// line. It stops when ctx is done or stdin is closed.
func askUntilReplied(ctx context.Context, question string) (string, error) {
	for {
		reply, after, err := cmdio.AskCancelableAfterQuestion(ctx, question, "")
		if err != nil {
			return "", err
		}
		if after < typedAheadWindow {
			log.Debugf(ctx, "auto-install: discarded a reply typed before the question")
			// The typed-ahead line was echoed before the question, so the
			// question's line has not ended.
			cmdio.LogString(ctx, "")
			continue
		}
		if strings.TrimSpace(reply) != "" {
			return reply, nil
		}
	}
}

// parseConsentAnswer returns the answer that reply gives: ConsentUnknown for
// one that is neither yes nor no.
func parseConsentAnswer(reply string) autoinstall.Consent {
	switch strings.ToLower(strings.TrimSpace(reply)) {
	case "y", "yes":
		return autoinstall.ConsentGiven
	case "n", "no":
		return autoinstall.ConsentOptedOut
	}
	return autoinstall.ConsentUnknown
}
