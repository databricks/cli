package consent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
)

// stateFileName is the state file under ~/.databricks/aitools. It is not a
// libs/cache entry: cache entries are namespaced by CLI version and expire,
// and this state must outlive upgrades and `databricks cache clear`.
const stateFileName = "auto-install.json"

// EnvVar turns auto-install off when set to anything but a true value (true,
// 1, yes, on), including an empty or unparseable value.
const EnvVar = "DATABRICKS_AITOOLS_AUTO_INSTALL"

// State is what auto-install remembers across CLI versions.
type State struct {
	// LastVersion is the CLI version auto-install last ran for.
	LastVersion string `json:"last_version,omitempty"`

	// Attempts counts the failed attempts for LastVersion. It is 0 once a run
	// for LastVersion succeeded or was skipped for good.
	Attempts int `json:"attempts,omitempty"`

	// LastAttempt is when the last of Attempts started. The next attempt
	// waits until a delay after it has passed (see installer.AutoUpdater).
	// It is zero once LastVersion is settled, and when no install started (a
	// failed gate lookup uses up the attempts for the day without one).
	LastAttempt time.Time `json:"last_attempt,omitzero"`

	// LastRun is when the last settled run or failed gate lookup occurred.
	// Auto-install runs again on the same CLI version once 24 hours have
	// passed since LastRun, or since LastAttempt while failed attempts are
	// recorded. A zero value (a state written by an older CLI) is due
	// immediately.
	LastRun time.Time `json:"last_run,omitzero"`

	// OptedOut turns auto-install off for every later version. It is set by
	// `databricks aitools auto-install disable`, by a global-scope
	// `databricks aitools uninstall` and by a "no" to the skills prompt of
	// `databricks apps init` or to the question of `databricks auth login`.
	OptedOut bool `json:"opted_out,omitempty"`

	// Consented records that the user agreed to installing the tools and
	// keeping them up to date. It is set by `databricks aitools auto-install
	// enable`, when a global install starts (`databricks aitools install`, or
	// the install after a "yes" to the skills prompt of `databricks apps
	// init` or to the question of `databricks auth login`, including when
	// login cannot take the run lock; see installer.Installer and
	// installer.StoreConsent), and by a run that finds a global installation made
	// by the CLI. It is never set together with OptedOut
	// (see Consent), so a CLI that knows only OptedOut still reads an opt-out
	// as one.
	Consented bool `json:"consented,omitempty"`

	// ConsentAsked records that `databricks auth login` asked the user for
	// the consent, so that it never asks again, whatever the answer, and also
	// when there was none. It is set before the question is shown. A CLI that
	// does not know it ignores it when it reads the state, and drops it when
	// it rewrites the state; the question can then be asked once more.
	ConsentAsked bool `json:"consent_asked,omitempty"`

	// Installing is set while a global install runs on a machine without a
	// global installation, and stays set when the install did not finish,
	// including one that was refused the skills. The skills such an install
	// left have no install state, like the ones the user put there, so a
	// later run of the auto-updater uses it to finish the install instead of
	// leaving the skills alone.
	Installing bool `json:"installing,omitempty"`

	// PluginAgents names, with Installing, the agents that the first install
	// planned to give their plugin. A later run of the auto-updater that
	// finishes the install runs no agent CLI, so it gives them nothing:
	// neither the plugin nor skill files instead of it. A later `databricks
	// aitools install` gives them the plugin. Every other agent gets skill
	// files, as from a first install without plugins. It is cleared with
	// Installing.
	PluginAgents []string `json:"plugin_agents,omitempty"`

	// InstallAgents names, with Installing, the agents a narrowed first install
	// (e.g. `databricks aitools install --agents=...` or an interactive picker
	// selection) planned to set up. When non-empty, a later run finishing the
	// install targets only those agents instead of every detected agent. It is
	// cleared with Installing.
	InstallAgents []string `json:"install_agents,omitempty"`

	// InstallSkills names, with Installing, the specific skills a narrowed
	// first install (`--skills=...`) requested. When non-empty, a later run
	// finishing the install installs only those skills. It is cleared with
	// Installing.
	InstallSkills []string `json:"install_skills,omitempty"`

	// InstallStateDigest is the digest of the install state that an
	// unfinished first install saved (one that failed only for some agents,
	// or that installed the plugins and was refused the skills).
	// While the install state still has it, nothing else wrote it, so a later
	// run finishes the install as a first install instead of updating it.
	// Install state that anything else wrote is updated. It is cleared with
	// Installing.
	InstallStateDigest string `json:"install_state_digest,omitempty"`

	// ID is a random per-machine identifier, created on the first run that
	// decides anything. Only its holdout bucket is used, and it never leaves
	// the machine. The CLI has no other stable machine identifier.
	ID string `json:"id,omitempty"`
}

// statePath returns ~/.databricks/aitools/auto-install.json.
func statePath(ctx context.Context) (string, error) {
	home, err := env.UserHomeDir(ctx)
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".databricks", "aitools", stateFileName), nil
}

// Load reads the state. A missing file is the zero State. It holds the state
// lock while it reads: on Windows a file another process has open cannot be
// replaced, so an unlocked read could make a concurrent write fail.
func Load(ctx context.Context) (State, error) {
	unlock, err := lock(ctx, stateLockFileName, stateLockWait)
	if err != nil {
		return State{}, err
	}
	defer unlock()
	return load(ctx)
}

// load reads the state; the caller holds the state lock.
func load(ctx context.Context) (State, error) {
	path, err := statePath(ctx)
	if err != nil {
		return State{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, fmt.Errorf("parse %s: %w", filepath.ToSlash(path), err)
	}
	// The retry wait shifts by the count, which panics when it is negative.
	if s.Attempts < 0 {
		return State{}, fmt.Errorf("parse %s: negative attempts %d", filepath.ToSlash(path), s.Attempts)
	}
	return s, nil
}

// save writes the state atomically; the caller holds the state lock.
func save(ctx context.Context, s State) error {
	path, err := statePath(ctx)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(data, '\n'), 0o600, atomicfile.MkDir(0o755))
}

// Status is the user's answer to installing Databricks AI tools and keeping
// them up to date. It is one answer per machine, for every CLI version.
type Status int

const (
	// Unknown is a machine whose user never answered.
	Unknown Status = iota
	// Given is a machine whose user agreed.
	Given
	// OptedOut is a machine whose user refused.
	OptedOut
)

// Consent returns the stored answer. A state with both OptedOut and Consented
// set, which only a hand edit makes, is opted out.
func (s State) Consent() Status {
	switch {
	case s.OptedOut:
		return OptedOut
	case s.Consented:
		return Given
	}
	return Unknown
}

// setStatus stores c in s, clearing the other answer.
func setStatus(s *State, c Status) {
	s.OptedOut = c == OptedOut
	s.Consented = c == Given
}

// Set stores the user's answer c, keeping the rest of the state, and
// returns the answer stored before. A state file that cannot be read is
// replaced: the user's explicit choice matters more than a broken record.
// Where the state lock cannot be taken at all (a filesystem without locks),
// it writes without it: auto-install cannot run there, so nothing else writes
// the state.
func Set(ctx context.Context, c Status) (previous Status, err error) {
	unlock, err := lock(ctx, stateLockFileName, stateLockWait)
	switch {
	case errors.Is(err, errLockHeld):
		return Unknown, err
	case err != nil:
		log.Debugf(ctx, "Saving the auto-install state without its lock: %v", err)
	default:
		defer unlock()
	}
	s, err := load(ctx)
	if err != nil {
		log.Debugf(ctx, "Replacing unreadable auto-install state: %v", err)
		s = State{}
	}
	previous = s.Consent()
	setStatus(&s, c)
	return previous, save(ctx, s)
}

// GiveIfUnknown stores Given unless the user answered already,
// and returns the answer stored before. It is for actions that count as
// consent without asking for it, such as an install, so an earlier opt-out
// stays. For the same reason it fails on a state file it cannot read, rather
// than replacing it: the file may hold an opt-out.
func GiveIfUnknown(ctx context.Context) (previous Status, err error) {
	err = UpdateState(ctx, func(s *State) {
		previous = s.Consent()
		if previous == Unknown {
			setStatus(s, Given)
		}
	})
	return previous, err
}

// MarkAsked sets State.ConsentAsked, unless the user answered already
// or was asked before, and reports whether it did. The question is asked only
// when it did, so that of two CLI processes that would ask at once, one does.
// It fails rather than replace a state file it cannot read.
func MarkAsked(ctx context.Context) (marked bool, err error) {
	err = UpdateState(ctx, func(s *State) {
		if s.Consent() == Unknown && !s.ConsentAsked {
			s.ConsentAsked = true
			marked = true
		}
	})
	return marked && err == nil, err
}

// declineRecordKey is the context key of the *atomic.Bool that
// WithDeclineRecord puts in a context.
type declineRecordKey struct{}

// WithDeclineRecord returns ctx with a record of whether the user turns the
// tools down during one CLI execution, so that the execution honors a "no" at
// once, also when storing it failed. cmd/root calls it once per execution.
// Without the record, Declined reports false.
func WithDeclineRecord(ctx context.Context) context.Context {
	return context.WithValue(ctx, declineRecordKey{}, new(atomic.Bool))
}

// Decline turns auto-install off after the user turned the tools down: for
// the execution of ctx at once (see WithDeclineRecord), and for later ones
// through the stored opt-out. It returns the answer stored before. The error
// is that of storing the opt-out; when ctx carries a decline record, the
// execution honors the answer either way. Without a decline record on ctx,
// only the stored opt-out is written and Declined(ctx) remains false.
func Decline(ctx context.Context) (previous Status, err error) {
	if r, ok := ctx.Value(declineRecordKey{}).(*atomic.Bool); ok {
		r.Store(true)
	}
	return Set(ctx, OptedOut)
}

// Declined reports whether Decline ran during the execution of ctx.
func Declined(ctx context.Context) bool {
	r, ok := ctx.Value(declineRecordKey{}).(*atomic.Bool)
	return ok && r.Load()
}

// ChildEnv returns environ for a CLI process that the execution of ctx
// starts, with auto-install turned off when the user declined during it, so
// the child honors the answer even if storing it failed.
func ChildEnv(ctx context.Context, environ []string) []string {
	if Declined(ctx) {
		environ = append(environ, EnvVar+"=false")
	}
	return environ
}

// UpdateState applies change to the stored state under the state lock
// (auto-install.json.lock) and saves it atomically, so concurrent CLI
// processes do not overwrite each other's changes.
//
// Callers should use Set, GiveIfUnknown, or Decline to change the consent
// fields (OptedOut, Consented) rather than mutating them directly inside
// change. A caller that already holds auto-install.lock may call UpdateState
// or Load; nothing takes auto-install.lock while holding the state lock.
// change must be a fast in-memory mutation with no I/O or blocking calls.
func UpdateState(ctx context.Context, change func(*State)) error {
	unlock, err := lock(ctx, stateLockFileName, stateLockWait)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := load(ctx)
	if err != nil {
		return err
	}
	change(&s)
	return save(ctx, s)
}

// EnsureID stores id as the machine identifier unless one is stored already,
// and returns the stored identifier. Callers that draw an ID save it before
// using it, so concurrent CLI processes agree on the machine's holdout bucket.
func EnsureID(ctx context.Context, id string) (string, error) {
	err := UpdateState(ctx, func(s *State) {
		if s.ID == "" {
			s.ID = id
		}
		id = s.ID
	})
	return id, err
}

// EnvOptedOut reports whether EnvVar turns auto-install off.
func EnvOptedOut(ctx context.Context) bool {
	enabled, ok := env.GetBool(ctx, EnvVar)
	return ok && !enabled
}
