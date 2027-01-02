package aircmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"go.yaml.in/yaml/v4"
)

// This file holds what `air models register` and `air serve` share: their JSON
// error codes, how they report a wait they stopped, and the names and numbers
// both files take.

// Errors a model command wraps when it stops waiting, as "air models register was
// interrupted". The server keeps working, and the error says what to do next.
var (
	errInterrupted = errors.New("was interrupted")
	errTimedOut    = errors.New("timed out")
)

// JSON error codes of the model commands' own failures; API errors keep the server's.
const (
	codeInvalidArgs   = "INVALID_ARGS"
	codeInterrupted   = "INTERRUPTED"
	codeTimeout       = "TIMEOUT"
	codeStagingFailed = "STAGING_FAILED"
	// codeEndpointNotReady: the endpoint serves the version but isn't ready, which
	// running air serve again doesn't change.
	codeEndpointNotReady = "ENDPOINT_NOT_READY"
	// codeEndpointUpdateFailed: Model Serving gave up on the endpoint's update.
	// Whether sending it again helps depends on why, which the error says when the
	// endpoint reports it, so it isn't marked retryable.
	codeEndpointUpdateFailed = "ENDPOINT_UPDATE_FAILED"
	codeInternalError        = "INTERNAL_ERROR"
	// codeUnauthenticated: the server rejected the credential, as the other air
	// commands report it.
	codeUnauthenticated = "UNAUTHENTICATED"
)

// apiErrorCodeRe matches an error code the server sent. The SDK fills ErrorCode
// with "" or "<nil>" when the response body has none.
var apiErrorCodeRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Z][A-Z_]*$`) })

// modelError carries the JSON error code and retryability of a failure whose
// message is err's. details are what the message names, which the JSON error also
// carries in its own fields.
type modelError struct {
	code      string
	retryable bool
	err       error
	details   errorDetails
}

func (e *modelError) Error() string { return e.err.Error() }

func (e *modelError) Unwrap() error { return e.err }

func withCode(code string, retryable bool, err error) error {
	return &modelError{code: code, retryable: retryable, err: err}
}

// notifyStop returns a context canceled on the first signal that asks the CLI to
// stop: notifyInterrupt with the CLI's own list, which leaves the terminal closing
// out for a command run under nohup. Besides Ctrl-C these are SIGTERM, which a
// canceled CI job, `timeout` and a container that shuts down send, and the
// terminal closing. Unhandled, they kill the command before it prints anything,
// which in JSON mode leaves no error and no command to continue with.
//
// The command then ends as it does on Ctrl-C: with the INTERRUPTED error and the
// status of a failed command, not the status of a process the signal killed. A
// reader of the JSON gets one answer for every way the wait is stopped.
func notifyStop(parent context.Context) (context.Context, context.CancelFunc) {
	return notifyInterrupt(parent, process.InterruptSignals()...)
}

// stoppedWaiting returns why a model command stopped waiting, or nil if it didn't.
// The SDK's endpoint poller reports a canceled context as its own timeout, so the
// context decides between a stop signal (Ctrl-C, SIGTERM, the terminal closing)
// and --timeout.
func stoppedWaiting(ctx context.Context, err error) error {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return errInterrupted
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errTimedOut
	}
	// The context is marked done by a timer that can fire after its deadline. A
	// request sent in between fails in the SDK's rate limiter, which checks the
	// deadline itself, while ctx.Err() is still nil.
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return errTimedOut
	}
	if _, ok := errors.AsType[*retries.ErrTimedOut](err); ok {
		return errTimedOut
	}
	return nil
}

// modelProgressInterval is how often a model command prints a line about a wait that
// is still going, where stderr isn't a terminal. A spinner redraws itself on a
// terminal; a log can't be redrawn, so it gets a line at this interval.
var modelProgressInterval = 30 * time.Second

// waitDisplay shows a model command's wait, which polls and may stall in one request.
type waitDisplay struct {
	// update sets the state the display shows: the spinner's text on a terminal.
	update func(state string)
	// annotate sets what the wait shows beyond its state: detail, which follows the state
	// on a terminal and the time waited in a line, and base, when set, the instant the
	// line's time waited counts from. A terminal's spinner keeps its own counter, so it
	// ignores base. A display that is never annotated shows its state and time alone.
	annotate func(detail string, base time.Time)
	// note writes a line the command prints during the wait.
	note func(line string)
	// done ends the display, and returns once nothing more is written.
	done func()
}

// newWaitDisplay returns the display of a wait that starts in state waiting. On a
// terminal, the state shows on a spinner when spinner is set, and nothing shows
// otherwise. Where stderr isn't a terminal (or TERM is dumb), a line goes to stderr
// every modelProgressInterval until done, in either output mode, with the last state
// set and the time waited, so a request that outlasts the interval still shows. Lines
// and notes share a lock, so the timer never interleaves with a note. The states end
// in an ellipsis for the spinner, which a line leaves out.
func newWaitDisplay(ctx context.Context, spinner bool, waiting string) waitDisplay {
	if cmdio.GetInteractiveMode(ctx) != cmdio.InteractiveModeNone {
		note := func(line string) { cmdio.LogString(ctx, line) }
		if !spinner {
			return waitDisplay{update: func(string) {}, annotate: func(string, time.Time) {}, note: note, done: func() {}}
		}
		sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
		// Only the wait's own polls call update and annotate, so they need no lock.
		var state, detail string
		show := func() { sp.Update(withDetail(state, detail)) }
		return waitDisplay{
			update:   func(s string) { state = s; show() },
			annotate: func(d string, _ time.Time) { detail = d; show() },
			note:     note,
			done:     sp.Close,
		}
	}
	var mu sync.Mutex
	state := strings.TrimSuffix(waiting, "…")
	var detail string
	var base time.Time
	started := time.Now()
	quit := make(chan struct{})
	exited := make(chan struct{})
	ticker := time.NewTicker(modelProgressInterval)
	go func() {
		defer close(exited)
		defer ticker.Stop()
		for {
			select {
			case <-quit:
				return
			case <-ticker.C:
				mu.Lock()
				waited := time.Since(started)
				if !base.IsZero() {
					waited = time.Since(base)
				}
				cmdio.LogProgress(ctx, progressLine(state, waited, detail))
				mu.Unlock()
			}
		}
	}()
	return waitDisplay{
		update: func(s string) {
			mu.Lock()
			defer mu.Unlock()
			state = strings.TrimSuffix(s, "…")
		},
		annotate: func(d string, b time.Time) {
			mu.Lock()
			defer mu.Unlock()
			detail, base = d, b
		},
		note: func(line string) {
			mu.Lock()
			defer mu.Unlock()
			cmdio.LogString(ctx, line)
		},
		done: func() {
			close(quit)
			<-exited
		},
	}
}

// withDetail is the spinner's text for state and detail: the state, then the detail,
// which takes the place of the state's ellipsis.
func withDetail(state, detail string) string {
	if detail == "" {
		return state
	}
	return strings.TrimSuffix(state, "…") + ": " + detail
}

// progressLine is the line a wait prints where stderr isn't a terminal: the state, the
// time waited, then the detail.
func progressLine(state string, waited time.Duration, detail string) string {
	line := fmt.Sprintf("%s, %s so far", state, waited.Round(time.Second))
	if detail != "" {
		line += ": " + detail
	}
	return line
}

// resumeTimeoutArgs is the --timeout of the command that continues a wait: the
// run's own, left out when it is the default. stopped is why the run stopped
// waiting, if it did. A timeout that ran out and is shorter than the default would
// run out again, so the command names the default in its place, for the reader to
// see the wait it starts.
func resumeTimeoutArgs(stopped error, timeout, defaultTimeout time.Duration) []string {
	switch {
	case errors.Is(stopped, errTimedOut) && timeout < defaultTimeout:
		return []string{"--timeout", defaultTimeout.String()}
	case timeout > 0 && timeout != defaultTimeout:
		return []string{"--timeout", timeout.String()}
	}
	return nil
}

// modelErrorCode classifies a failed model command for the JSON error envelope.
// Failures that aren't the user's input or the server's answer, such as a lost
// connection, are worth retrying.
func modelErrorCode(err error) (code string, retryable bool) {
	switch {
	case errors.Is(err, errInterrupted):
		return codeInterrupted, true
	case errors.Is(err, errTimedOut):
		return codeTimeout, true
	}
	if coded, ok := errors.AsType[*modelError](err); ok {
		return coded.code, coded.retryable
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		// Worth running the command again: a 429, a 408 and a 5xx other than 501,
		// which the server sends where it doesn't implement the API.
		retryable = apiErr.StatusCode == http.StatusTooManyRequests || apiErr.StatusCode == http.StatusRequestTimeout ||
			(apiErr.StatusCode >= http.StatusInternalServerError && apiErr.StatusCode != http.StatusNotImplemented)
		// A 403 keeps the server's code: for these commands it's usually a missing
		// privilege on the model, the volume or the endpoint, not a bad login.
		if apiErr.StatusCode == http.StatusUnauthorized {
			return codeUnauthenticated, false
		}
		if !apiErrorCodeRe().MatchString(apiErr.ErrorCode) {
			return codeInternalError, retryable
		}
		return apiErr.ErrorCode, retryable
	}
	return codeInternalError, true
}

// transientModelRequest reports whether a request that is safe to repeat failed in
// a way worth repeating. It differs from retry.IsTransientRead in two ways. A 501
// isn't repeated: the server sends it where it doesn't implement the API. A
// connection or HTTP/2 stream that closes before the whole response arrives is,
// unless the SDK repeats that round trip itself (see sdkRepeats). The SDK reads
// the body after the round trip, so a cut-off body isn't the *url.Error that
// predicate looks for.
func transientModelRequest(ctx context.Context, err error) bool {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr.StatusCode == http.StatusNotImplemented {
		return false
	}
	if retry.IsTransientRead(ctx, err) {
		return true
	}
	// Repeating a round trip the SDK already repeats would restart its retry loop.
	return !sdkRepeats(err) && isClosedConnection(err)
}

// sdkRepeats reports whether err is a failed round trip that the SDK repeats for
// its whole retry timeout and that IsClosedConnection matches too: a read that
// was reset or timed out. The SDK matches the error text
// (urlErrorTransientErrorMessages in httpclient/errors.go), which also lists
// failures that aren't a closed connection; the checks here match these two by
// type. On Windows a reset has another error number and text, which neither
// matches, so the SDK doesn't repeat it and this code does.
func sdkRepeats(err error) bool {
	if _, ok := errors.AsType[*url.Error](err); !ok {
		return false
	}
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, os.ErrDeadlineExceeded)
}

// serveCommandPath is the command air models register's output points to for serving
// a version, and whose -h documents serveConfig.
const serveCommandPath = "databricks air serve"

// Flags the model commands share.
const (
	ucModelFlag      = "uc-model"
	endpointNameFlag = "endpoint-name"
	modelVersionFlag = "model-version"
	modelSourceFlag  = "model-source"
)

// changedFlags reports which of names were passed on the command line.
func changedFlags(cmd *cobra.Command, names ...string) map[string]bool {
	changed := map[string]bool{}
	for _, name := range names {
		changed[name] = cmd.Flags().Changed(name)
	}
	return changed
}

// loginRefused reports whether err, a 403 that carries no error code, came from a
// refused login. A 403 with the server's code is a missing privilege on the model,
// the volume or the endpoint. One without is ambiguous: the gateway answers a
// revoked token that way, with the number 403 in the code's place. As in air get, a
// current-user lookup tells a bad login from anything else; a lookup that fails for
// another reason decides nothing.
func loginRefused(ctx context.Context, err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok || apiErr.StatusCode != http.StatusForbidden || apiErrorCodeRe().MatchString(apiErr.ErrorCode) {
		return false
	}
	credErr := credentialError(ctx, cmdctx.WorkspaceClient(ctx), err)
	return errors.Is(credErr, apierr.ErrUnauthenticated) || errors.Is(credErr, apierr.ErrPermissionDenied)
}

// checkDryRunProfile fails a dry run whose profile, --profile or else
// DATABRICKS_CONFIG_PROFILE, the real run refuses. The real run applies that profile
// whether or not a bundle is in the working directory: with --profile it skips the
// bundle, and otherwise the profile is applied to the bundle's client. The check
// reads only the config file, through the SDK's loader for it, and sends no request.
// The loader answers as the real run does for a profile the file doesn't have, the
// reserved __settings__ section, and a file it can't parse; its message is the real
// run's, without the "resolve:" prefix and config dump. A missing file passes, since
// the environment can supply the host and token. The file's default_profile isn't
// checked. A bundle pinning a missing profile, with no --profile or environment
// profile, is a known gap: the dry run passes, as it did before this check.
func checkDryRunProfile(ctx context.Context, cmd *cobra.Command) error {
	name := cmd.Flag("profile").Value.String()
	if name == "" {
		name = env.Get(ctx, "DATABRICKS_CONFIG_PROFILE")
	}
	if name == "" {
		return nil
	}
	return config.ConfigFile.Configure(&config.Config{Profile: name, ConfigFile: env.Get(ctx, "DATABRICKS_CONFIG_FILE")})
}

// renderModelError renders a model command's failure, if any, with its JSON error
// code and whether retrying can help.
func renderModelError(cmd *cobra.Command, err error) error {
	if err == nil {
		return nil
	}
	// The error keeps what was done and what to do next, such as the command that
	// continues a serve, so that it isn't lost behind the login's failure.
	if loginRefused(cmd.Context(), err) {
		return renderError(cmd.Context(), cmd, codeUnauthenticated, "PERMANENT", false, fmt.Errorf("authentication was not successful: %w", err))
	}
	code, retryable := modelErrorCode(err)
	kind := "PERMANENT"
	if retryable {
		kind = "TRANSIENT"
	}
	var details errorDetails
	if coded, ok := errors.AsType[*modelError](err); ok {
		details = coded.details
	}
	return renderErrorWithDetails(cmd.Context(), cmd, code, kind, retryable, err, details)
}

// jsonOutput reports whether the command prints JSON. A command built outside root has no
// output flag, and then it prints text.
func jsonOutput(cmd *cobra.Command) bool {
	return cmd.Flag("output") != nil && root.OutputType(cmd) == flags.OutputJSON
}

// modelFlagErrorFunc is the flag error func of the model commands. In text mode it is
// root's, which prints the usage too. In JSON mode it prints the error as the JSON error
// envelope and no usage: root's flag error with its "Did you mean" hint if it has one, then
// the help for the flags.
func modelFlagErrorFunc(cmd *cobra.Command, err error) error {
	if outputAfterFlagError(cmd) != flags.OutputJSON {
		// A command run without a parent has no root to defer to, so cobra's error stands.
		if cmd.Parent() == nil {
			return err
		}
		return cmd.Parent().FlagErrorFunc()(cmd, err)
	}
	hinted := root.SuggestFlagFromError(cmd, err)
	help := cmd.CommandPath() + " -h"
	// Without a hint, SuggestFlagFromError returns err itself, so the message keeps the config
	// errors' form: the help follows after a semicolon.
	if hinted == err { //nolint:errorlint // identity, as SuggestFlagFromError documents: it returns err itself without a hint
		return renderInvalidArgs(cmd, fmt.Errorf("%w; run %q for the list of flags", err, help))
	}
	return renderInvalidArgs(cmd, fmt.Errorf("%w\n\nRun %q for the list of flags", hinted, help))
}

// outputAfterFlagError returns the output format of a command whose flags failed to parse.
// pflag stops at the first bad flag, so an -o after it is not set, and the command line is
// read again here. The reparse uses a copy of each of the command's flags, with the same
// name, shorthand and whether it takes a value, so that the arguments that are values of
// those flags are skipped. A flag the command doesn't have is ignored, and pflag takes the
// argument after it as that flag's value, which the reparse skips too. The format starts at
// the flag's value: the environment's, or the one -o set before the bad flag.
//
// The args come from root.ArgsFromContext, which only Tree.Execute sets. A caller that runs
// cobra directly gets none, so an -o after the bad flag is not read, and the format is the
// flag's own: text, unless the environment says otherwise.
func outputAfterFlagError(cmd *cobra.Command) flags.Output {
	// A command built outside root has no output flag, and then there is no format to read.
	if cmd.Flag("output") == nil {
		return flags.OutputText
	}
	output := root.OutputType(cmd)
	reparsed := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	reparsed.SetOutput(io.Discard)
	reparsed.ParseErrorsAllowlist.UnknownFlagsHandling = pflag.IgnoreUnknownFlag
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		var value pflag.Value = discardValue{}
		if f.Name == "output" {
			value = &output
		}
		reparsed.AddFlag(&pflag.Flag{Name: f.Name, Shorthand: f.Shorthand, NoOptDefVal: f.NoOptDefVal, Value: value})
	})
	// The reparse stops at an error, such as an -o value that isn't a format. The format
	// set before it stays.
	_ = reparsed.Parse(root.ArgsFromContext(cmd.Context()))
	return output
}

// discardValue takes the value of a flag in the reparse of the command line, which keeps
// only the output format.
type discardValue struct{}

func (discardValue) String() string   { return "" }
func (discardValue) Set(string) error { return nil }
func (discardValue) Type() string     { return "string" }

// noModelArgs is the Args check of the model commands, which take no argument. An extra
// argument is reported like a flag error: as the JSON error envelope in JSON mode.
func noModelArgs(cmd *cobra.Command, args []string) error {
	err := root.NoArgs(cmd, args)
	if err == nil || !jsonOutput(cmd) {
		return err
	}
	return renderInvalidArgs(cmd, err)
}

// renderInvalidArgs prints err as the JSON error envelope with the INVALID_ARGS code.
// Cobra runs a flag error func and the args check before root's hooks set up the
// command's IO, so this sets it up from the command's streams.
func renderInvalidArgs(cmd *cobra.Command, err error) error {
	// root's InvalidArgsError text ends with the usage, which the JSON error leaves out.
	if invalid, ok := errors.AsType[*root.InvalidArgsError](err); ok {
		err = errors.New(invalid.Message)
	}
	ctx := cmd.Context()
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputJSON, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), "", ""))
	return renderErrorJSON(ctx, codeInvalidArgs, "PERMANENT", false, err)
}

// registeredModelRe matches <catalog>.<schema>.<model>: three parts, none with
// whitespace, an ASCII control character, '.', '/' or backtick.
var registeredModelRe = sync.OnceValue(func() *regexp.Regexp {
	const part = "[^\\s\\x00-\\x1f\\x7f./`]+"
	return regexp.MustCompile("^" + part + "\\." + part + "\\." + part + "$")
})

// maxUCNameLength is the most UTF-16 code units each part of a Unity Catalog name may
// have, as serverLength counts them.
const maxUCNameLength = 255

// modelVersionRe matches a Unity Catalog model version number.
var modelVersionRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[1-9][0-9]*$`) })

// Audio tasks: their requests are multipart uploads of a recording, sent to the
// endpoint's audio route rather than to invocations.
const (
	taskAudioTranscriptions = "llm/v1/audio/transcriptions"
	taskAudioTranslations   = "llm/v1/audio/translations"
)

// endpointNameCharsRe matches the characters a serving endpoint name may hold. The name
// is part of the URL paths of the requests that look up and update an endpoint, so a
// name with any other character is refused before a request is sent.
var endpointNameCharsRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z0-9_-]+$`) })

// maxEndpointNameLength is the most characters a serving endpoint name may have. Its
// characters are ASCII, so bytes and characters count the same.
const maxEndpointNameLength = 63

// externalModelQueryRouter is the server's own router endpoint. The server refuses it by
// a feature flag, not by its name, so the name rules leave it to the server.
const externalModelQueryRouter = "databricks-query-router"

// endpointNameProblems lists each rule the server applies when it creates an endpoint
// that name breaks, in the order the server states them. The server checks these on
// create only, so an update of an existing endpoint isn't refused for them. name is
// never empty, and is ASCII: the config refuses other characters first
// (validateEndpointNamePath), so len counts the characters the server counts.
func endpointNameProblems(name string) []string {
	var problems []string
	if !isLetterOrDigit(name[0]) {
		problems = append(problems, "it doesn't start with a letter or digit")
	}
	if !isLetterOrDigit(name[len(name)-1]) {
		problems = append(problems, "it doesn't end with a letter or digit")
	}
	if len(name) > maxEndpointNameLength {
		problems = append(problems, fmt.Sprintf("it's longer than %d characters", maxEndpointNameLength))
	}
	if strings.EqualFold(name, "new") {
		problems = append(problems, `"new" is a reserved name`)
	}
	if strings.HasPrefix(strings.ToLower(name), "databricks-") && name != externalModelQueryRouter {
		problems = append(problems, "names that start with 'databricks-' are reserved for Databricks endpoints, in any capitalization")
	}
	return problems
}

// validateNewEndpointName refuses a name that breaks a create rule in endpointNameProblems.
// It is called where air serve creates one, after the endpoint lookup. The config has
// already refused an empty name and any character but ASCII letters, digits, '-' and '_',
// which endpointNameProblems relies on: it indexes the name's first and last bytes.
func validateNewEndpointName(name string) error {
	problems := endpointNameProblems(name)
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("can't create an endpoint named %q: %s; choose another name with --endpoint-name or endpoint_name", name, strings.Join(problems, "; "))
}

// validateEndpointNamePath refuses a name with a character its URL path can't carry. The
// config checks it for a dry run and a real run alike, before any request uses the name,
// since a lookup or an update of an endpoint sends the name in its path.
func validateEndpointNamePath(name string) error {
	if endpointNameCharsRe().MatchString(name) {
		return nil
	}
	return fmt.Errorf("the endpoint name %q has a character other than a-z, A-Z, 0-9, '-' or '_': set --endpoint-name or endpoint_name to another name", name)
}

// endpointNameWarnings are the sentences a dry run gives for the create rules a name
// breaks. The server refuses such a name only when it creates an endpoint, so the name
// works only for an endpoint that already exists.
func endpointNameWarnings(name string) []string {
	problems := endpointNameProblems(name)
	if len(problems) == 0 {
		return nil
	}
	warnings := make([]string, 0, len(problems)+1)
	for _, problem := range problems {
		warnings = append(warnings, fmt.Sprintf("Serving refuses endpoint name %q when it creates an endpoint: %s.", name, problem))
	}
	return append(warnings, fmt.Sprintf("Endpoint name %q works only if an endpoint with that name already exists.", name))
}

// isLetterOrDigit reports whether the ASCII byte c is a letter or a digit.
func isLetterOrDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// servedVersionHint is the pinHint of air serve: a version is pinned with a flag or
// field, not in the model's name.
const servedVersionHint = ", and to serve a version pin it with --model-version (or model_version) instead"

// validateUCModelName checks a Unity Catalog model name from source, the YAML field or
// a flag. Unity Catalog also reserves '@' and ':' in a model's own name, and limits the
// length of each part of the name. pinHint, when set, says how to serve a version of
// the model: only air serve serves versions, so only it passes one.
func validateUCModelName(name, source, pinHint string) error {
	if !registeredModelRe().MatchString(name) {
		return fmt.Errorf("%s must be a Unity Catalog model name as <catalog>.<schema>.<model>, got %q", source, name)
	}
	parts := strings.Split(name, ".")
	var reserved []string
	for _, c := range []string{"@", ":"} {
		if strings.Contains(parts[2], c) {
			reserved = append(reserved, "'"+c+"'")
		}
	}
	if len(reserved) > 0 {
		pronoun := "it"
		if len(reserved) > 1 {
			pronoun = "them"
		}
		return fmt.Errorf("%s can't have %s in its model name, which Unity Catalog reserves: remove %s%s, got %q", source, strings.Join(reserved, " or "), pronoun, pinHint, name)
	}
	kinds := []string{"catalog", "schema", "model"}
	for i, part := range parts {
		if n := serverLength(part); n > maxUCNameLength {
			return fmt.Errorf("%s: the %s name is too long for Unity Catalog, which allows %d UTF-16 code units, got %d", source, kinds[i], maxUCNameLength, n)
		}
	}
	return nil
}

// serverLength is the length of s as the server's limits count it, in UTF-16
// code units.
func serverLength(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// wholeNumber is a count in the YAML. The decoder would truncate 0.5 into an int,
// which makes half a replica a scale to zero, so only integers are taken.
type wholeNumber int

func (n *wholeNumber) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!int" {
		// The decoder adds the line number to this error.
		return fmt.Errorf("%q is not a whole number", node.Value)
	}
	var v int
	if err := node.Decode(&v); err != nil {
		return err
	}
	*n = wholeNumber(v)
	return nil
}
