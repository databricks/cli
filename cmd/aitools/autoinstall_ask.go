package aitools

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/mcp"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// promptTimeout bounds the wait for an answer at the question. Tests lower it.
var promptTimeout = time.Minute

// typedAheadWindow is how soon after the question is shown a reply counts as
// typed before it was shown. Tests lower it.
var typedAheadWindow = 300 * time.Millisecond

// boundUploadConfig is mcp.BoundUploadConfig; tests replace it.
var boundUploadConfig = mcp.BoundUploadConfig

// notifyInterrupt is process.NotifyInterrupt; tests replace it.
var notifyInterrupt = process.NotifyInterrupt

// errInterrupted is why the login prompt stopped when it caught Ctrl+C.
var errInterrupted = errors.New("interrupted")

// skippedNotice is printed when the question was answered with neither yes nor
// no, or the answer could not be saved. It is indented as the card is.
const skippedNotice = "  Skipped. To install Databricks AI tools later, run: databricks aitools install"

// startLoginUpload resolves, in the background, the config that a login whose
// question was shown uploads its telemetry with: that of profile, the profile
// that the login just saved.
func startLoginUpload(ctx context.Context, profile string) *root.PendingAuth {
	if telemetry.Disabled(ctx) {
		return nil
	}
	configFile := env.Get(ctx, "DATABRICKS_CONFIG_FILE")
	budget := root.TelemetryAuthBudget
	p := &root.PendingAuth{Done: make(chan struct{}), Deadline: time.Now().Add(budget)}
	resolve := boundUploadConfig
	go func() {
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

type loginAnswer struct {
	Asked    bool
	Answer   autoinstall.Consent
	Previous autoinstall.Consent
	Stored   bool
	Signal   os.Signal
}

func logLoginAnswer(ctx context.Context, a *loginAnswer) {
	autoinstall.LogConsent(ctx, protos.AitoolsConsentOccasionAuthLoginQuestion, a.Answer, a.Previous)
}

// askConsent asks whether to install for the agents names and stores the answer.
func askConsent(ctx context.Context, names []string, profile string) loginAnswer {
	marked, err := autoinstall.MarkConsentAsked(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: could not save the state: %v", err)
		return loginAnswer{}
	}
	if !marked {
		return loginAnswer{}
	}
	a := loginAnswer{Asked: true}
	upload := startLoginUpload(ctx, profile)
	defer func() { setUpload(ctx, upload, a.Signal == nil) }()
	defer logLoginAnswer(ctx, &a)
	actx, cancel := context.WithTimeout(ctx, promptTimeout)
	defer cancel()
	actx, stop := notifyInterrupt(actx, os.Interrupt)
	defer stop()
	cmdio.LogString(ctx, consentCard(ctx, names))
	reply, err := askUntilReplied(actx, consentQuestion)
	a.Signal = stop()
	if err == nil && a.Signal != nil {
		err = errInterrupted
	}
	if err != nil {
		log.Debugf(ctx, "auto-install: the question was not answered: %v", err)
		cmdio.LogString(ctx, "")
		return a
	}
	a.Answer = parseConsentAnswer(reply)
	switch a.Answer {
	case autoinstall.ConsentGiven:
		a.Previous, err = autoinstall.GiveConsentIfUnknown(ctx)
		switch {
		case err != nil:
			log.Warnf(ctx, "Could not save the answer: %v", err)
			cmdio.LogString(ctx, skippedNotice)
		case a.Previous == autoinstall.ConsentOptedOut:
			log.Debugf(ctx, "auto-install: kept the opt-out stored while the question waited")
		default:
			a.Stored = true
		}
	case autoinstall.ConsentOptedOut:
		a.Previous, a.Stored = decline(ctx)
	default:
		log.Debugf(ctx, "auto-install: the answer was neither yes nor no")
		cmdio.LogString(ctx, skippedNotice)
	}
	return a
}

func decline(ctx context.Context) (previous autoinstall.Consent, stored bool) {
	previous, err := autoinstall.Decline(ctx)
	if err != nil {
		log.Warnf(ctx, "Could not save the answer: %v", err)
		cmdio.LogString(ctx, skippedNotice)
		return previous, false
	}
	cmdio.LogString(ctx, "  Skipped. You won't be asked again; to install Databricks AI tools later, run: databricks aitools install")
	return previous, true
}

func consentCard(ctx context.Context, names []string) string {
	return "\n" +
		"  " + cmdio.Cyan(ctx, "✦") + " " + cmdio.Bold(ctx, "Make your coding agents work better with Databricks") + "\n" +
		"\n" +
		"  Install Databricks AI tools for " + joinWithAnd(names) + ".\n" +
		"\n" +
		"  Skills update automatically. To update plugins, run: " + cmdio.Bold(ctx, "databricks aitools update") + "\n" +
		"  To turn off automatic installs and updates: " + cmdio.Bold(ctx, "databricks aitools auto-install disable") + "\n"
}

const consentQuestion = "  Install? " + consentHint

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

const consentHint = "[y/n]"

func askUntilReplied(ctx context.Context, question string) (string, error) {
	for {
		reply, after, err := cmdio.AskCancelableAfterQuestion(ctx, question, "")
		if err != nil {
			return "", err
		}
		if after < typedAheadWindow {
			log.Debugf(ctx, "auto-install: discarded a reply typed before the question")
			cmdio.LogString(ctx, "")
			continue
		}
		if strings.TrimSpace(reply) != "" {
			return reply, nil
		}
	}
}

func parseConsentAnswer(reply string) autoinstall.Consent {
	switch strings.ToLower(strings.TrimSpace(reply)) {
	case "y", "yes":
		return autoinstall.ConsentGiven
	case "n", "no":
		return autoinstall.ConsentOptedOut
	}
	return autoinstall.ConsentUnknown
}
