package cmdparity

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/require"
)

// The values of DATABRICKS_CLI_GO_SDK that the two runs of a case use.
const (
	legacySDK  = "legacy"
	modularSDK = "modular"
)

// The parts of a run that must be byte-equal between the two runs of a case.
const (
	partRequest  = "request"
	partStdout   = "stdout"
	partStderr   = "stderr"
	partExitCode = "exit_code"
)

var parts = []string{partRequest, partStdout, partStderr, partExitCode}

// The cases that the suite runs for a command.
const (
	caseFlags      = "flags"
	caseFlagsText  = "flags-text"
	caseJSON       = "json"
	caseError404   = "error-404"
	caseError400   = "error-400"
	casePagination = "pagination"
)

var caseNames = []string{caseFlags, caseFlagsText, caseJSON, caseError404, caseError400, casePagination}

const (
	accountID = "00000000-0000-0000-0000-000000000001"
	token     = "dapi-parity-token"
)

const (
	error404Body = `{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"Resource does not exist."}`
	error400Body = `{"error_code":"INVALID_PARAMETER_VALUE","message":"Invalid parameter value.","details":[` +
		`{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"INVALID_FIELD","domain":"parity.test","metadata":{"field":"name"}},` +
		`{"@type":"type.googleapis.com/google.rpc.BadRequest","field_violations":[{"field":"name","description":"must not be empty"}]},` +
		`{"@type":"type.googleapis.com/google.rpc.RequestInfo","request_id":"request-1","serving_data":"serving-data"}]}`
)

// suite holds what every case of every command shares.
type suite struct {
	doc      *clijson.CliJSON
	climod   *climodDoc
	tree     *commandTree
	synth    *synthesizer
	recorder *recorder
	home     string

	// workspace and account are classic clients that no request is sent through. They give
	// the page type of a paginated method, which only the iterator that it returns names.
	workspace *databricks.WorkspaceClient
	account   *databricks.AccountClient
}

func newSuite(t *testing.T) *suite {
	ctx := t.Context()
	doc, err := clijson.Parse(cliJSONPath)
	require.NoError(t, err)
	modular, err := readClimod(climodJSONPath)
	require.NoError(t, err)
	s := &suite{
		doc:      doc,
		climod:   modular,
		synth:    &synthesizer{schemas: doc.Schemas, climod: modular.Schemas},
		recorder: newRecorder(t),
		home:     t.TempDir(),
	}
	setEnv(t, s.recorder.server.URL, s.home)
	s.tree = newCommandTree(ctx)

	s.workspace, err = databricks.NewWorkspaceClient(&databricks.Config{Host: s.recorder.server.URL, Token: token})
	require.NoError(t, err)
	s.account, err = databricks.NewAccountClient(&databricks.Config{Host: s.recorder.server.URL, Token: token, AccountID: accountID})
	require.NoError(t, err)
	return s
}

func (s *suite) resolve(path string) (*command, error) {
	return resolveCommand(s.doc, s.climod, s.tree, path)
}

// setEnv gives every run a host, a token and a home of their own. TestMain has already
// removed the machine's Databricks, credential and coding-agent settings.
func setEnv(t *testing.T, host, home string) {
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATABRICKS_HOST", host)
	t.Setenv("DATABRICKS_TOKEN", token)
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(home, "databricks.cfg"))
	t.Setenv("DATABRICKS_CACHE_DIR", filepath.Join(home, "cache"))
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "true")
	t.Setenv("DATABRICKS_CLI_DISABLE_UPDATE_CHECK", "true")
}

// parityCase is one invocation of a command, run once with each SDK.
type parityCase struct {
	name    string
	args    []string
	account bool
	respond func(n int) reply
}

// cases returns the cases of a command: every flag, a --json body with every field, an error
// response of each kind, and two pages for a paginated command.
func (s *suite) cases(ctx context.Context, c *command) ([]parityCase, error) {
	full, paginated, err := s.response(ctx, c)
	if err != nil {
		return nil, err
	}
	fullBody, err := marshal(full)
	if err != nil {
		return nil, err
	}
	// A page with a token makes the classic SDK ask for the next page, even for a method that
	// isn't paginated, such as a job's get, which pages through the job's tasks. An empty page
	// ends an iterator that pages by offset. So only the first response has a token, and an
	// unpaginated case of a paginated method sends one page.
	lastBody := fullBody
	if page, ok := full.(map[string]any); ok {
		page = maps.Clone(page)
		delete(page, "next_page_token")
		delete(page, "next_page")
		lastBody, err = marshal(page)
		if err != nil {
			return nil, err
		}
	}
	pages := func(bodies ...[]byte) func(int) reply {
		return func(n int) reply {
			if n < len(bodies) {
				return reply{status: http.StatusOK, body: bodies[n]}
			}
			return reply{status: http.StatusOK, body: []byte(`{}`)}
		}
	}
	always := func(status int, body []byte) func(int) reply {
		return func(int) reply { return reply{status: status, body: body} }
	}
	ok := func(n int) reply {
		if n == 0 {
			return reply{status: http.StatusOK, body: fullBody}
		}
		return reply{status: http.StatusOK, body: lastBody}
	}
	if paginated {
		ok = pages(lastBody)
	}

	words := strings.Fields(c.path)
	flags, err := flagArgs(c)
	if err != nil {
		return nil, err
	}
	var body []byte
	if c.cobra.Flags().Lookup("json") != nil {
		body, err = s.requestBody(c)
		if err != nil {
			return nil, err
		}
	}
	jsonArgs := slices.Concat(positionalArgs(c, true), []string{"--json", string(body)})
	// Each case reaches the API: a command that can only reach it with --json gets it in
	// every case.
	input := positionalArgs(c, false)
	if body != nil && needsJSON(c.method) {
		input = jsonArgs
	}
	// The json and pagination cases don't wait for a waiter's state, which the recorder
	// doesn't serve. The cases that set every flag set --no-wait.
	var noWait []string
	if c.cobra.Flags().Lookup("no-wait") != nil {
		noWait = []string{"--no-wait"}
	}
	with := func(rest ...[]string) []string {
		return slices.Concat(append([][]string{words}, rest...)...)
	}
	jsonOutput := []string{"--output", "json"}
	textOutput := []string{"--output", "text"}

	cases := []parityCase{
		{name: caseFlags, args: with(input, flags, jsonOutput), respond: ok},
		{name: caseFlagsText, args: with(input, flags, textOutput), respond: ok},
	}
	if body != nil {
		cases = append(cases, parityCase{name: caseJSON, args: with(jsonArgs, noWait, jsonOutput), respond: ok})
	}
	// The error cases set every flag too, as a command can fill an unset field with a random
	// value, such as a request ID.
	cases = append(cases,
		parityCase{name: caseError404, args: with(input, flags), respond: always(http.StatusNotFound, []byte(error404Body))},
		parityCase{name: caseError400, args: with(input, flags), respond: always(http.StatusBadRequest, []byte(error400Body))},
	)
	if p := c.method.Pagination; paginated && p != nil && (p.Token != nil || p.Offset != nil) {
		cases = append(cases, parityCase{name: casePagination, args: with(input, noWait, jsonOutput), respond: pages(fullBody, lastBody)})
	}
	for i := range cases {
		cases[i].account = c.account
	}
	return cases, nil
}

// requestBody returns a --json body with every field of what the command decodes it into:
// the request, or the request field that cligen names as the body.
func (s *suite) requestBody(c *command) ([]byte, error) {
	t := c.classic.In(1)
	var key string
	if c.modular != nil {
		key = c.modular.Request
	}
	if f := c.method.RequestBodyField; f != nil {
		field, ok := jsonFields(t)[f.Name]
		if !ok {
			return nil, fmt.Errorf("%s has no body field %s", t, f.Name)
		}
		t = field.Type
		key = s.climodRef(key, f.Name)
	}
	v, err := s.synth.value(t, key)
	if err != nil {
		return nil, err
	}
	return marshal(v)
}

// response returns the synthesized response body of the command's method, and whether the
// classic method pages through it.
func (s *suite) response(ctx context.Context, c *command) (any, bool, error) {
	if c.method.IsResponseByteStream {
		return nil, false, fmt.Errorf("%s: a byte-stream response is not supported", c.path)
	}
	t := c.classic.Out(0)
	paginated := false
	switch {
	case t == reflect.TypeFor[error]():
		return map[string]any{}, false, nil
	case t.Kind() == reflect.Interface && t.PkgPath() == sdkModule+"/listing":
		var err error
		t, err = s.pageType(ctx, c)
		if err != nil {
			return nil, false, err
		}
		paginated = true
	case t.Kind() == reflect.Interface:
		return nil, false, fmt.Errorf("%s: the long-running operation %s is not supported", c.path, t)
	case t.Kind() == reflect.Pointer && strings.HasPrefix(t.Elem().Name(), "Wait"):
		f, ok := t.Elem().FieldByName("Response")
		if !ok {
			return nil, false, fmt.Errorf("%s: waiter %s has no Response field", c.path, t)
		}
		t = f.Type
	}
	var key string
	if c.modular != nil {
		key = c.modular.Response
	}
	v, err := s.synth.value(t, key)
	return v, paginated, err
}

// climodRef returns the schema key of a message field of a climod schema.
func (s *suite) climodRef(key, field string) string {
	if m, ok := s.climod.Schemas[key]; ok {
		if f, ok := m.Fields[field]; ok {
			return f.Ref
		}
	}
	return ""
}

// pageType returns the type of one page of a paginated method. The classic method returns a
// listing.PaginatingIterator, whose function that gets a page returns it.
func (s *suite) pageType(ctx context.Context, c *command) (reflect.Type, error) {
	client := reflect.ValueOf(s.workspace)
	if c.account {
		client = reflect.ValueOf(s.account)
	}
	svc := client.Elem().FieldByName(c.classicPath[0])
	for _, name := range c.classicPath[1 : len(c.classicPath)-1] {
		svc = svc.MethodByName(name).Call(nil)[0]
	}
	m := svc.MethodByName(c.classicPath[len(c.classicPath)-1])
	args := []reflect.Value{reflect.ValueOf(ctx)}
	if m.Type().NumIn() == 2 {
		args = append(args, reflect.Zero(m.Type().In(1)))
	}
	// A listing.DeduplicatingIterator holds the iterator that it wraps in its field "it".
	for it := m.Call(args)[0]; it.Kind() == reflect.Interface; it = it.Elem().Elem().FieldByName("it") {
		if it.Elem().Kind() != reflect.Pointer || it.Elem().Elem().Kind() != reflect.Struct {
			break
		}
		if page := it.Elem().Elem().FieldByName("getNextPage"); page.Kind() == reflect.Func {
			return page.Type().Out(0), nil
		}
	}
	return nil, fmt.Errorf("%s: %s does not return a listing.PaginatingIterator", c.path, m.Type())
}

// outcome is what one run of a case produced.
type outcome struct {
	requests []recordedRequest
	stdout   string
	stderr   string
	exitCode int
}

// runTimeout bounds a run, so that a command that keeps polling the recorder fails its case
// instead of the whole test binary.
const runTimeout = 20 * time.Second

// run runs a case with the given SDK in this process, as the CLI's main function does.
func (s *suite) run(t *testing.T, pc parityCase, sdk string) outcome {
	require.NoError(t, os.RemoveAll(s.home))
	require.NoError(t, os.MkdirAll(s.home, 0o700))
	t.Setenv(sdkgo.EnvVar, sdk)
	if pc.account {
		t.Setenv("DATABRICKS_ACCOUNT_ID", accountID)
	} else {
		t.Setenv("DATABRICKS_ACCOUNT_ID", "")
	}
	s.recorder.start(pc.respond)

	ctx, cancel := context.WithTimeout(t.Context(), runTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cli := cmd.New(ctx)
	cli.SetOut(&stdout)
	cli.SetErr(&stderr)
	cli.SetIn(strings.NewReader(""))
	err := cli.Execute(ctx, pc.args)
	return outcome{
		requests: s.recorder.recorded(),
		stdout:   stdout.String(),
		stderr:   stderr.String(),
		exitCode: root.ExitStatus(err),
	}
}

// differences returns a unified diff of each part that differs between the two runs.
func differences(legacy, modular outcome) map[string]string {
	pairs := map[string][2]string{
		partRequest:  {renderRequests(legacy.requests), renderRequests(modular.requests)},
		partStdout:   {legacy.stdout, modular.stdout},
		partStderr:   {legacy.stderr, modular.stderr},
		partExitCode: {fmt.Sprintln(legacy.exitCode), fmt.Sprintln(modular.exitCode)},
	}
	out := map[string]string{}
	for part, p := range pairs {
		if p[0] != p[1] {
			out[part] = testdiff.UnifiedDiff(legacySDK, modularSDK, p[0], p[1])
		}
	}
	return out
}

var (
	traceparentFormat = regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$`)
	uuidFormat        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// renderRequests writes the requests of a run as text that is equal for two runs exactly when
// the contract holds between them.
func renderRequests(requests []recordedRequest) string {
	var b strings.Builder
	for _, r := range requests {
		fmt.Fprintf(&b, "%s %s\n", r.method, r.target)
		fmt.Fprintf(&b, "Host: %s\n", r.host)
		fmt.Fprintf(&b, "Content-Length: %d\n", r.contentLength)
		if len(r.transferEncoding) > 0 {
			fmt.Fprintf(&b, "Transfer-Encoding: %s\n", strings.Join(r.transferEncoding, ", "))
		}
		for _, name := range slices.Sorted(maps.Keys(r.header)) {
			for _, value := range r.header[name] {
				switch name {
				case "User-Agent":
					value = userAgentSegments(value)
				case "Traceparent":
					value = traceparent(value)
				}
				fmt.Fprintf(&b, "%s: %s\n", name, value)
			}
		}
		fmt.Fprintf(&b, "\n%s\n\n", r.body)
	}
	return b.String()
}

// traceparent masks the random trace and parent IDs, which the classic SDK sets on every
// request, of a valid W3C traceparent header, and keeps its version and flags.
func traceparent(value string) string {
	m := traceparentFormat.FindStringSubmatch(value)
	if m == nil || m[1] == strings.Repeat("0", 32) || m[2] == strings.Repeat("0", 16) {
		return value
	}
	return "00-[trace-id]-[parent-id]-" + m[3]
}

// userAgentSegments returns the segments of a User-Agent without the ones that name an SDK and
// its version, which are the only segments that may differ. The first segment stays first as
// sent, because usage monitoring attributes a request by its product segment; the others are
// sorted, since their order may differ. maskSegment masks the values that the machine and the
// run decide.
func userAgentSegments(ua string) string {
	fields := strings.Fields(ua)
	if len(fields) == 0 {
		return ""
	}
	var rest []string
	for _, s := range fields[1:] {
		if isSDKSegment(s) {
			continue
		}
		rest = append(rest, maskSegment(s))
	}
	slices.Sort(rest)
	return strings.Join(append([]string{maskSegment(fields[0])}, rest...), " ")
}

// maskSegment masks the value of a User-Agent segment that depends on the machine or the
// build rather than on the command, which both runs share, so that a known difference's
// expected diff is the same everywhere.
func maskSegment(s string) string {
	key, value, _ := strings.Cut(s, "/")
	switch key {
	case "cli", "go", "os":
		return key + "/[" + key + "]"
	case "cmd-exec-id":
		if uuidFormat.MatchString(value) {
			return key + "/[uuid]"
		}
	}
	return s
}

const classicSDKSegment = "databricks-sdk-go/"

func isSDKSegment(s string) bool {
	return strings.HasPrefix(s, classicSDKSegment) || strings.HasPrefix(s, "sdk-go-")
}

// sdkOf reports whether the User-Agent of a request names the classic SDK and whether it
// names sdk-go, which libs/sdkgo's transport puts in place of the classic SDK's segment.
func sdkOf(r recordedRequest) (classic, modular bool) {
	segments := strings.Fields(r.header.Get("User-Agent"))
	classic = slices.ContainsFunc(segments, func(s string) bool { return strings.HasPrefix(s, classicSDKSegment) })
	modular = slices.ContainsFunc(segments, func(s string) bool { return strings.HasPrefix(s, "sdk-go-") })
	return classic, modular
}

// apiRequests returns the requests of a run other than the host metadata requests.
func apiRequests(o outcome) []recordedRequest {
	var out []recordedRequest
	for _, r := range o.requests {
		if !strings.HasPrefix(r.target, hostMetadataPath) {
			out = append(out, r)
		}
	}
	return out
}

// checkExercised returns a problem when a run didn't reach the API through the SDK it
// selected, or when a case that must succeed failed, since then the run compares nothing of
// the SDKs. The User-Agent tells the SDKs apart: a modular request names sdk-go in place of
// the classic SDK.
func checkExercised(pc parityCase, sdk string, o outcome) []string {
	var problems []string
	api := apiRequests(o)
	switch {
	case len(api) == 0:
		problems = append(problems, fmt.Sprintf("%s with %s sent no API request:\n%s", pc.name, sdk, o.stderr))
	case pc.name == casePagination && len(api) < 2:
		problems = append(problems, fmt.Sprintf("%s with %s asked for one page, want two", pc.name, sdk))
	}
	if !slices.Contains([]string{caseError404, caseError400}, pc.name) && o.exitCode != 0 {
		problems = append(problems, fmt.Sprintf("%s with %s exited with %d:\n%s", pc.name, sdk, o.exitCode, o.stderr))
	}
	for _, r := range api {
		classic, modular := sdkOf(r)
		if (sdk == legacySDK) != classic || (sdk == modularSDK) != modular {
			problems = append(problems, fmt.Sprintf("%s with %s sent %s %s through the other SDK: User-Agent %q", pc.name, sdk, r.method, r.target, r.header.Get("User-Agent")))
		}
	}
	return problems
}
