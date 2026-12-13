package aitools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/aitools/installer"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/mcp"
	"github.com/databricks/cli/libs/aitools/mcp/agentconfig"
	"github.com/databricks/cli/libs/aitools/mcpconfig"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
)

// checkNeeded is the sign-in result of a server whose sign-in is not complete. The other results of a check are
// statusOK, statusFailed and statusUnknown.
const checkNeeded = "needed"

// Agent entry statuses of `mcp list`. Server statuses are the drift kinds of mcp.CheckEntries, plus statusOK and
// statusUnknown, which is an entry or config that could not be checked.
const (
	agentStatusInstalled     = "installed"
	agentStatusChanged       = "changed"
	agentStatusMissingOnDisk = "missing_on_disk"
	agentStatusModified      = "modified"
	agentStatusPathChanged   = "path_changed"
	statusUnknown            = "unknown"
	statusOK                 = "ok"
)

// Unmanaged entry kinds of `mcp list`.
const (
	unmanagedKindUGProxy   = "ug-proxy"
	unmanagedKindAIGateway = "ai-gateway-url"
	unmanagedKindNoRecord  = "no-record"
)

// mcpListOutput is the `mcp list` document.
type mcpListOutput struct {
	Profiles  []mcpListProfile   `json:"profiles"`
	Unmanaged []mcpListUnmanaged `json:"unmanaged"`
	// Warnings name the entries and agent configs that could not be checked. The rest is still listed.
	Warnings []string `json:"warnings"`
	// Error and ErrorCategory are set when the state cannot be read. The listing is then empty.
	Error         string                      `json:"error,omitempty"`
	ErrorCategory protos.AitoolsErrorCategory `json:"error_category,omitempty"`
}

// mcpListProfile groups the servers that bind to one profile in one config file.
type mcpListProfile struct {
	Profile string `json:"profile"`
	Host    string `json:"host"`
	// ConfigFile is the config file the servers are pinned to. It is set only when a server is pinned.
	ConfigFile string          `json:"config_file,omitempty"`
	Status     string          `json:"status"`
	Servers    []mcpListServer `json:"servers"`

	// configPath is the config file the profile is read from, resolved. The text names it when the profile is missing.
	configPath string
	// noHost is set when Status is profile_missing because the profile's section has no host.
	noHost bool
}

type mcpListServer struct {
	Name    string `json:"name"`
	Service string `json:"service"`
	// Host is the host the server was set up for. The profile's host can differ after a change.
	Host           string         `json:"host"`
	SignInRequired bool           `json:"sign_in_required"`
	Status         string         `json:"status"`
	Agents         []mcpListAgent `json:"agents"`
	// Check is the --check result of the server. It is nil without --check. A server that is not checked has only its
	// Skipped reason set.
	Check *mcpListCheck `json:"check,omitempty"`

	// entry is the state record, and drift the drift of the server from its profile, when it has one.
	entry mcp.Entry
	drift *mcp.Drift
}

// Reasons why the --check tests of a server are skipped, which are the values of mcpListCheck.Skipped. A drifted server
// does not match its profile. An unknown server could not be read, so there is nothing to say about it.
const (
	checkSkippedDrifted = "drifted"
	checkSkippedUnknown = "unknown"
)

// mcpListCheck is the --check result of one server. SignIn is set only for sign-in-required servers. Skipped is set
// instead of the results when the server is not checked, and says why.
type mcpListCheck struct {
	Skipped string `json:"skipped,omitempty"`
	Token   string `json:"token,omitempty"`
	SignIn  string `json:"sign_in,omitempty"`
	Binary  string `json:"binary,omitempty"`
}

type mcpListAgent struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Status string `json:"status"`
	// fix says how to clear a modified or changed entry, for the text listing.
	fix string
}

type mcpListUnmanaged struct {
	Agent string `json:"agent"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	// fix is the add that adopts an entry with no install record, for the text listing. It is "" when the entry names no
	// service or profile.
	fix string
}

// profileKey groups the servers of one profile name in one resolved config file.
type profileKey struct {
	profile string
	path    string
}

// profileGroup returns the group of a server entry in list: its profile in the config file that check resolved, or in the
// file as written when that file does not resolve.
func profileGroup(e mcp.Entry, check mcp.EntryCheck) profileKey {
	path := check.Path
	if path == "" {
		path = e.ConfigFile
	}
	return profileKey{profile: e.Profile, path: path}
}

// NewMcpListCmd returns `aitools mcp list`. Without --check it reads the state file and the agent configs only, and
// makes no network calls. Drift and unreadable entries are reported, not failed: the command exits 0.
func NewMcpListCmd() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Databricks managed MCP servers installed by this CLI",
		Long: `List Databricks managed MCP servers installed by this CLI, grouped by profile, with the
coding agents each one is in. Entries that drifted from their profile or from the agent config are
reported. Entries in agent configs that this CLI did not write are listed as unmanaged and never changed.
Entries that run 'aitools mcp serve' but have no install record are listed as unmanaged too.

Each agent of a server has one of these statuses. The JSON output uses the same names, with underscores:
  installed        the entry is the one this CLI wrote
  changed          the entry still serves the server, but differs from what 'add' writes, for example in
                   an argument; running 'add' again repairs it
  modified         the entry was changed outside this CLI, so it no longer serves the server
  missing on disk  the entry is not in the agent config
  path changed     the agent now reads its config from another file
  unknown          the entry or the config could not be checked

--profile lists the servers of that profile only. Unmanaged entries have no profile, so they are not
listed then.

Without --check this command makes no network calls. With --check, a token is requested for each profile,
the sign-in state of each sign-in-required server is read, and the recorded binary is checked. It always exits 0
when entries have drifted or cannot be checked; an entry or agent config that cannot be checked is a warning.`,
		Example: `  databricks aitools mcp list
  databricks aitools mcp list --profile logfood
  databricks aitools mcp list --output json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			profileName := profileFlag(cmd)
			out, err := buildMcpList(ctx, profileName)
			if check {
				addChecks(ctx, &out)
			}
			if !installOutputIsJSON(cmd) {
				if err != nil {
					return err
				}
				renderMcpList(ctx, out, profileName)
				return nil
			}
			// The document carries the failure, as add and remove write theirs.
			if err != nil {
				out.Error = err.Error()
				out.ErrorCategory = errorCategory(err)
			}
			if renderErr := renderJSON(cmd.OutOrStdout(), out); renderErr != nil {
				return errors.Join(err, renderErr)
			}
			if err != nil {
				return root.ErrAlreadyPrinted
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "Also check tokens, sign-in state and the recorded binary (uses the network)")
	return cmd
}

// buildMcpList reads the state and the agent configs and returns the listing. profileName, when set, lists the
// servers of that profile only.
func buildMcpList(ctx context.Context, profileName string) (mcpListOutput, error) {
	out := mcpListOutput{Profiles: []mcpListProfile{}, Unmanaged: []mcpListUnmanaged{}, Warnings: []string{}}

	state, err := mcp.LoadState(ctx)
	if err != nil {
		return out, err
	}
	var entries []mcp.Entry
	for _, e := range state.Servers {
		if profileName == "" || e.Profile == profileName {
			entries = append(entries, e)
		}
	}
	// Without --profile, the configs of every registry agent are read. The agents that the listed servers are recorded
	// for are read too, so that a record for an agent outside the registry is reported as unknown, not as a moved config.
	var names []string
	if profileName == "" {
		names = mcpAgentNames()
	}
	for _, e := range entries {
		for _, name := range slices.Sorted(maps.Keys(e.Agents)) {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	files := newAgentFiles()
	for _, name := range names {
		a := agents.ByName(name)
		if a == nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("could not read the %s config: %s is not a known agent", name, name))
			continue
		}
		if !a.SupportsMCP() {
			// Its records are warned about with their servers, since the agent has no config to read.
			continue
		}
		if cfg := files.current(ctx, a); cfg.err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("could not read the %s config: %s", installer.AgentDisplayName(name), cfg.err))
		}
	}

	checks := mcp.CheckEntries(ctx, &mcp.State{Servers: entries})
	groups := map[profileKey]*mcpListProfile{}
	// A config file that cannot be read is warned about once, for every server that reads it.
	warnedFiles := map[string]bool{}
	for i, e := range entries {
		check := checks[i]
		key := profileGroup(e, check)
		path := key.path
		p, ok := groups[key]
		if !ok {
			p = &mcpListProfile{Profile: e.Profile, Host: e.Host, Status: statusOK, Servers: []mcpListServer{}, configPath: path}
			groups[key] = p
		}
		if e.ConfigFile != "" {
			p.ConfigFile = filepath.ToSlash(path)
		}
		s := mcpListServer{Name: e.Name, Service: e.Service, Host: e.Host, SignInRequired: e.SignInRequired, Status: statusOK, Agents: []mcpListAgent{}, entry: e}
		switch {
		case check.Err != nil:
			s.Status = statusUnknown
			p.Status = worseStatus(p.Status, statusUnknown)
			if check.Path == "" {
				out.Warnings = append(out.Warnings, fmt.Sprintf("MCP server %s: %s", e.Name, check.Err))
			} else if !warnedFiles[check.Path] {
				warnedFiles[check.Path] = true
				out.Warnings = append(out.Warnings, fmt.Sprintf("%s: %s", filepath.ToSlash(check.Path), check.Err))
			}
		case check.Drift != nil:
			s.Status = string(check.Drift.Kind)
			s.drift = check.Drift
			p.Status = worseStatus(p.Status, s.Status)
			p.noHost = p.noHost || check.Drift.NoHost
			if check.Drift.Kind == mcp.DriftHostChanged {
				p.Host = check.Drift.CurrentHost
			}
		}
		for _, agentName := range slices.Sorted(maps.Keys(e.Agents)) {
			// An agent whose config cannot be read is warned about once, for the agent; here its entries are unknown.
			a := agents.ByName(agentName)
			status, path, fix := statusUnknown, e.Agents[agentName].Path, ""
			switch {
			case a == nil:
			case !a.SupportsMCP():
				out.Warnings = append(out.Warnings, fmt.Sprintf("MCP server %s: %s does not take MCP servers; remove drops this record", e.Name, installer.AgentDisplayName(agentName)))
			default:
				var err error
				status, path, fix, err = agentStatus(ctx, files, e, a, checkedBinding(check))
				// An error the entry check or the agent's config already reported is not warned about again.
				if err != nil && !errors.Is(err, check.Err) && !errors.Is(err, files.current(ctx, a).err) {
					out.Warnings = append(out.Warnings, fmt.Sprintf("MCP server %s: could not check %s: %s", e.Name, installer.AgentDisplayName(agentName), err))
				}
			}
			s.Agents = append(s.Agents, mcpListAgent{
				Name:   agentName,
				Path:   filepath.ToSlash(path),
				Status: status,
				fix:    fix,
			})
		}
		p.Servers = append(p.Servers, s)
	}

	keys := slices.Collect(maps.Keys(groups))
	slices.SortFunc(keys, func(a, b profileKey) int {
		return cmp.Or(strings.Compare(a.profile, b.profile), strings.Compare(a.path, b.path))
	})
	for _, key := range keys {
		out.Profiles = append(out.Profiles, *groups[key])
	}

	// Unmanaged entries have no profile, so a --profile listing has none.
	if profileName != "" {
		return out, nil
	}
	out.Unmanaged = append(out.Unmanaged, unmanagedEntries(ctx, files, state)...)
	return out, nil
}

// unmanagedEntries returns the entries of the agent configs that reach managed servers with no install record in state,
// by agent and name. An entry that runs `aitools mcp serve` carries the add that adopts it, when it names a service and
// a profile.
func unmanagedEntries(ctx context.Context, files *agentFiles, state *mcp.State) []mcpListUnmanaged {
	var unmanaged []mcpListUnmanaged
	for _, a := range agents.MCPAgents() {
		cfg := files.current(ctx, a)
		if cfg.err != nil {
			continue
		}
		for _, entryName := range slices.Sorted(maps.Keys(cfg.entries)) {
			entry := cfg.entries[entryName]
			kind := unmanagedKind(entry)
			if kind == "" || recordedFor(state, a.Name, entryName) {
				continue
			}
			u := mcpListUnmanaged{Agent: a.Name, Name: entryName, Kind: kind}
			if kind == unmanagedKindNoRecord {
				u.fix = mcp.AdoptCommand(ctx, entry, a.Name)
			}
			unmanaged = append(unmanaged, u)
		}
	}
	return unmanaged
}

// worseRank orders the statuses of a profile group. A server that could not be checked makes its profile unknown,
// which is worse than ok and less serious than a drift.
var worseRank = map[string]int{statusOK: 0, statusUnknown: 1, string(mcp.DriftHostChanged): 2, string(mcp.DriftProfileMissing): 3}

// worseStatus returns the more serious of two server statuses, for the status of a profile.
func worseStatus(a, b string) string {
	if worseRank[b] > worseRank[a] {
		return b
	}
	return a
}

// agentStatus compares the server's entry for agent a with the entry that remove acts on (see locateEntry). It returns
// the status, the path of the file the entry is in, and how to clear a modified entry. A recorded entry is path_changed
// when the agent now reads another file: the record names the file the entry was written to, which the agent no longer
// reads. pin decides ownership. err is set when the entry cannot be located or checked.
func agentStatus(ctx context.Context, files *agentFiles, rec mcp.Entry, a *agents.Agent, pin bindingFile) (status, path, fix string, err error) {
	loc, err := files.locateEntry(ctx, rec, a)
	if err != nil {
		return statusUnknown, rec.Agents[a.Name].Path, "", err
	}
	if !loc.found {
		return agentStatusMissingOnDisk, loc.path, "", nil
	}
	// Ownership comes first, so that an entry changed by hand reads the same here and in remove, wherever it is.
	owned, err := pin.owns(ctx, rec, loc.entry)
	if err != nil {
		return statusUnknown, loc.path, "", err
	}
	if !owned {
		return agentStatusModified, loc.path, changedEntryFix(rec.Name, loc.path, loc.entry), nil
	}
	if loc.recorded {
		current, err := files.currentPath(ctx, a)
		if err != nil {
			return statusUnknown, loc.path, "", err
		}
		if !mcp.SamePath(loc.path, current) {
			return agentStatusPathChanged, loc.path, "", nil
		}
	}
	// The entry is this CLI's, so it is only changed when add would write it differently.
	argv, _ := mcpconfig.Argv(loc.entry)
	changed, err := agentconfig.Changed(a, loc.entry, argv[0], mcpconfig.ServeArgs(rec.Profile, rec.Service, a.Name), pinnedEnv(rec.ConfigFile))
	if err != nil {
		return statusUnknown, loc.path, "", err
	}
	if changed {
		configFile := mcp.InstallConfigFile(ctx, pin.path, rec.ConfigFile != "")
		return agentStatusChanged, loc.path, "re-running `" + mcp.AddServiceCommand(rec.Service, rec.Profile, a.Name, configFile) + "` repairs it", nil
	}
	return agentStatusInstalled, loc.path, "", nil
}

// profileCheckTimeout bounds each --check request of a profile, so that a host that never answers ends the profile's
// checks while a profile with many servers still gets every answer. Tests shorten it.
var profileCheckTimeout = 5 * time.Second

// profileCheckConcurrency bounds how many sign-in checks of one profile run at once. Profiles are checked one after
// another, because each one sets the config file environment that its checks read.
const profileCheckConcurrency = 4

// addChecks runs the --check tests for each server that did not drift from its profile and can be read: a token mint, the
// sign-in state of each sign-in-required server, and whether the recorded binary exists. Each profile is checked with the
// config file of its group. A server that is not checked says why, and a profile with no server to check is not contacted.
// A check that cannot run is a warning, and its result is unknown.
func addChecks(ctx context.Context, out *mcpListOutput) {
	for i := range out.Profiles {
		p := &out.Profiles[i]
		skipUncheckable(p)
		if !slices.ContainsFunc(p.Servers, func(s mcpListServer) bool { return skipReason(s) == "" }) {
			continue
		}
		// The login hints name the file that login writes, which the shell's environment decides. It is derived before
		// withConfigFile sets the environment to the profile's file.
		login := loginFile(ctx, *p, p.ConfigFile != "")
		err := withConfigFile(ctx, p.configPath, func(ctx context.Context) {
			addProfileChecks(ctx, p, login, out)
		})
		if err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("profile %s: %s", p.Profile, err))
		}
	}
}

// addProfileChecks runs the checks of the servers of one profile that can be checked, whose config file is in ctx. The
// sign-in checks of the servers run concurrently, and their warnings are added in the order of the servers. Each request
// ends after profileCheckTimeout. login is the config file that the profile's login hints name, or "" (see loginFile).
// A profile whose token cannot be checked has no sign-in checks: its warning says why.
func addProfileChecks(ctx context.Context, p *mcpListProfile, login string, out *mcpListOutput) {
	w, err := checkProfileToken(ctx, p, login)
	token := tokenStatus(err)
	if err != nil {
		out.Warnings = append(out.Warnings, fmt.Sprintf("profile %s: %s", p.Profile, err))
	}
	signInErrs := make([]error, len(p.Servers))
	var g errgroup.Group
	g.SetLimit(profileCheckConcurrency)
	for j := range p.Servers {
		s := &p.Servers[j]
		if skipReason(*s) != "" {
			continue
		}
		s.Check = &mcpListCheck{Token: token, Binary: binaryStatus(s.entry.Command, exec.LookPath)}
		if err != nil {
			// The sign-in is unknown when the profile cannot authenticate. The record says whether it was required.
			if s.SignInRequired {
				s.Check.SignIn = statusUnknown
			}
			continue
		}
		g.Go(func() error {
			s.Check.SignIn, signInErrs[j] = checkServerSignIn(ctx, w, p.Profile, login, s)
			return nil
		})
	}
	// Each check keeps its error in signInErrs, so the group never returns one.
	_ = g.Wait()
	for j, signInErr := range signInErrs {
		if signInErr != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("MCP server %s: %s", p.Servers[j].Name, signInErr))
		}
	}
}

// checkProfileToken returns the client of a profile for its --check tests and checks its token. A personal access token is
// sent only with a request, so the token is checked with one, bounded by profileCheckTimeout.
func checkProfileToken(ctx context.Context, p *mcpListProfile, login string) (*databricks.WorkspaceClient, error) {
	w, err := profileCheckClient(ctx, p, login)
	if err != nil {
		return nil, err
	}
	_, err = withRequestTimeout(ctx, func(ctx context.Context) (*iam.User, error) {
		return w.CurrentUser.Me(ctx, iam.MeRequest{})
	})
	if err != nil {
		return nil, describeRequestError(p.Profile, login, err)
	}
	return w, nil
}

// withRequestTimeout runs one request of a --check test with a deadline of profileCheckTimeout of its own. The requests of
// a check do not share one budget, so a slow answer to one does not leave the next with no time.
func withRequestTimeout[T any](ctx context.Context, request func(ctx context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, profileCheckTimeout)
	defer cancel()
	return request(ctx)
}

// checkServerSignIn returns the sign-in status of one server.
func checkServerSignIn(ctx context.Context, w *databricks.WorkspaceClient, profileName, login string, s *mcpListServer) (string, error) {
	return signInStatus(ctx, w, profileName, login, s.Service, s.SignInRequired)
}

// profileCheckClient returns the client of a profile for its --check tests. Resolving the profile's config is bounded too,
// by profileCheckTimeout, so that a host that never answers ends the checks of the profile.
func profileCheckClient(ctx context.Context, p *mcpListProfile, login string) (*databricks.WorkspaceClient, error) {
	cfg, err := mcp.BoundConfigWithin(p.Profile, p.configPath, profileCheckTimeout)
	if err != nil {
		return nil, err
	}
	if err := checkWorkspaceProfile(p.Profile, p.configPath, cfg); err != nil {
		return nil, err
	}
	w, _, err := boundClient(ctx, cfg, p.Profile, login)
	return w, err
}

// tokenStatus is the --check result of a profile's token. A credential that the workspace or the profile refuses is
// failed. Any other failure, such as a host that cannot be reached, says nothing about the credential, so it is unknown.
// The SDK reports a token refresh that fails on the network as an auth failure too, so a refusal is told apart from an
// unreachable host by its cause.
func tokenStatus(err error) string {
	if err == nil {
		return statusOK
	}
	be, ok := errors.AsType[*mcp.BindError](err)
	if !ok || be.Category != mcp.BindAuthFailed {
		return statusUnknown
	}
	if credentialRejected(err) {
		return statusFailed
	}
	if _, network := errors.AsType[*url.Error](err); network {
		return statusUnknown
	}
	return statusFailed
}

// skipReason returns why the --check tests do not run for a server, or "" when they do. A server that drifted from its
// profile is not checked, and neither is one whose entry could not be read.
func skipReason(s mcpListServer) string {
	switch {
	case s.drift != nil:
		return checkSkippedDrifted
	case s.Status == statusUnknown:
		return checkSkippedUnknown
	}
	return ""
}

// skipUncheckable records on each server of p that is not checked why it is not. The servers that are checked get
// their results in addProfileChecks.
func skipUncheckable(p *mcpListProfile) {
	for j := range p.Servers {
		if reason := skipReason(p.Servers[j]); reason != "" {
			p.Servers[j].Check = &mcpListCheck{Skipped: reason}
		}
	}
}

// signInStatus reads the caller's sign-in to a service, as the service requires it now. Only an ACTIVE credential counts
// as signed in, and a service that does not require sign-in gives "", which is not a status. A failed read of the
// credential is unknown. A service the profile can no longer see is unknown only when the record says the server needed
// sign-in (recorded); otherwise there is no sign-in to report, and the error is the warning.
func signInStatus(ctx context.Context, w *databricks.WorkspaceClient, profileName, pinnedFile, service string, recorded bool) (string, error) {
	svc, err := withRequestTimeout(ctx, func(ctx context.Context) (mcp.Service, error) {
		return serviceFor(ctx, w, profileName, pinnedFile, service)
	})
	if err != nil {
		if !recorded {
			return "", err
		}
		return statusUnknown, err
	}
	if !svc.SignInRequired() {
		return "", nil
	}
	state, err := withRequestTimeout(ctx, func(ctx context.Context) (catalog.ProvisioningInfoState, error) {
		return mcp.CredentialState(ctx, w, service)
	})
	if err != nil {
		return statusUnknown, describeRequestError(profileName, pinnedFile, err)
	}
	if state == catalog.ProvisioningInfoStateActive {
		return statusOK, nil
	}
	return checkNeeded, nil
}

// withConfigFile runs fn with path as the config file of a profile: in the context that fn receives, and in the process
// environment. The token store reads the variable from the process environment, because the SDK configures the
// credentials with a context of its own (see mcp.Bind). The environment is restored when fn returns, or panics, and a
// failure to restore it is returned.
func withConfigFile(ctx context.Context, path string, fn func(ctx context.Context)) (err error) {
	previous, wasSet := os.LookupEnv(mcpconfig.ConfigFileEnv)
	if err := os.Setenv(mcpconfig.ConfigFileEnv, path); err != nil {
		return err
	}
	defer func() {
		if !wasSet {
			err = errors.Join(err, os.Unsetenv(mcpconfig.ConfigFileEnv))
			return
		}
		err = errors.Join(err, os.Setenv(mcpconfig.ConfigFileEnv, previous))
	}()
	fn(env.Set(ctx, mcpconfig.ConfigFileEnv, path))
	return nil
}

// binaryStatus reports whether the recorded command is a binary. It resolves the command as binaryPathFor does: an
// absolute path must be a file on disk, and a bare name must be found by lookPath. An empty command resolves to the
// working directory, and a directory is not a binary, so both are missing.
func binaryStatus(command string, lookPath func(string) (string, error)) string {
	// The recorded command is what the agent runs, so the running executable is no stand-in for it.
	path, absolute := binaryPathFor(command, lookPath, func() (string, error) { return "", exec.ErrDot })
	if !absolute {
		return statusFailed
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return statusFailed
	}
	return statusOK
}

// unmanagedKind names how an entry reaches managed MCP servers without being recorded for its agent, or returns ""
// for any other entry. An entry that runs `aitools mcp serve` and is not recorded has no install record.
func unmanagedKind(entry map[string]any) string {
	switch {
	case mcpconfig.IsDatabricksEntry(entry):
		return unmanagedKindNoRecord
	case agentconfig.IsUGProxy(entry):
		return unmanagedKindUGProxy
	case agentconfig.IsUnmanaged(entry):
		return unmanagedKindAIGateway
	}
	return ""
}

// recordedFor reports whether state has a server with this name installed for the agent.
func recordedFor(state *mcp.State, agentName, serverName string) bool {
	return slices.ContainsFunc(state.Servers, func(e mcp.Entry) bool {
		_, ok := e.Agents[agentName]
		return ok && e.Name == serverName
	})
}

// mcpAgentList joins the display names of agents, in the order given.
func mcpAgentList(names []string) string {
	display := make([]string, 0, len(names))
	for _, name := range names {
		display = append(display, installer.AgentDisplayName(name))
	}
	return strings.Join(display, ", ")
}

// renderMcpList writes the text listing: the profiles, the unmanaged entries, then the warnings. profileName is the
// --profile value, which only changes the message for an empty listing.
func renderMcpList(ctx context.Context, out mcpListOutput, profileName string) {
	if len(out.Profiles) == 0 && len(out.Unmanaged) == 0 {
		if profileName != "" {
			cmdio.LogString(ctx, fmt.Sprintf("No Databricks MCP servers installed by this CLI on profile %s.", profileName))
		} else {
			cmdio.LogString(ctx, "No Databricks MCP servers installed by this CLI.")
		}
	}
	for i, p := range out.Profiles {
		if i > 0 {
			cmdio.LogString(ctx, "")
		}
		header := profileHeader(p)
		if token := profileToken(p); token != "" {
			header += "  token " + token
		}
		cmdio.LogString(ctx, header)
		for _, s := range p.Servers {
			line := fmt.Sprintf("  %-24s %-30s %s", s.Name, s.Service, listAgentsText(s.Agents))
			if text := checkText(s.Check); text != "" {
				line += "  " + text
			}
			cmdio.LogString(ctx, line)
			if hint := serverHint(ctx, p, s); hint != "" {
				cmdio.LogString(ctx, "  "+hint)
			}
			for _, a := range s.Agents {
				switch a.Status {
				case agentStatusModified:
					cmdio.LogString(ctx, fmt.Sprintf("  changed outside this CLI in %s: %s", installer.AgentDisplayName(a.Name), a.fix))
				case agentStatusChanged:
					cmdio.LogString(ctx, fmt.Sprintf("  %s entry differs from what add writes: %s", installer.AgentDisplayName(a.Name), a.fix))
				}
			}
		}
	}
	if len(out.Unmanaged) > 0 {
		if len(out.Profiles) > 0 {
			cmdio.LogString(ctx, "")
		}
		cmdio.LogString(ctx, "Unmanaged Databricks MCP entries (not changed by this command):")
		for _, u := range out.Unmanaged {
			cmdio.LogString(ctx, fmt.Sprintf("  %-14s %-20s %s", installer.AgentDisplayName(u.Agent), u.Name, unmanagedKindText(u.Kind)))
			if u.fix != "" {
				cmdio.LogString(ctx, "    to adopt it, so that remove works, run `"+u.fix+"`")
			}
		}
	}
	for _, w := range out.Warnings {
		cmdio.LogString(ctx, "Warning: "+w)
	}
}

// profileHeader names a profile group: its host, or the config file it was not found in when the profile is missing.
// A pinned group also names its config file, so that groups of one profile and host are told apart.
func profileHeader(p mcpListProfile) string {
	if p.Status == string(mcp.DriftProfileMissing) {
		problem := "profile not found in"
		if p.noHost {
			problem = "profile has no host in"
		}
		return fmt.Sprintf("Profile %s  (%s %s)", p.Profile, problem, filepath.ToSlash(p.configPath))
	}
	if p.ConfigFile != "" {
		return fmt.Sprintf("Profile %s  (%s, config file %s)", p.Profile, p.Host, p.ConfigFile)
	}
	return fmt.Sprintf("Profile %s  (%s)", p.Profile, p.Host)
}

// profileToken is the --check result of the token of a profile, which each checked server of the profile carries. It is
// empty when no server of the profile was checked.
func profileToken(p mcpListProfile) string {
	for _, s := range p.Servers {
		if s.Check != nil && s.Check.Token != "" {
			return s.Check.Token
		}
	}
	return ""
}

// checkText is the trailing text of a server line for the --check results that need attention or
// say something about the server.
func checkText(c *mcpListCheck) string {
	if c == nil {
		return ""
	}
	if c.Skipped != "" {
		return skippedText(c.Skipped)
	}
	var parts []string
	switch c.SignIn {
	case statusOK:
		parts = append(parts, "signed in")
	case checkNeeded:
		parts = append(parts, "sign-in needed")
	case statusUnknown:
		parts = append(parts, "sign-in unknown")
	}
	if c.Binary == statusFailed {
		parts = append(parts, "binary missing")
	}
	return strings.Join(parts, ", ")
}

// skippedText says why the --check tests of a server did not run.
func skippedText(reason string) string {
	if reason == checkSkippedDrifted {
		return "check skipped: the profile no longer matches this server"
	}
	return "check skipped: this server could not be checked"
}

// serverHint tells the user what to do about a server: how to sign in, when its sign-in is needed, or how to repair it
// when its profile no longer serves it. The remove command names the server, so that the other servers of the profile
// are kept.
func serverHint(ctx context.Context, p mcpListProfile, s mcpListServer) string {
	if s.Status == statusUnknown {
		return "unchecked: see the warning below"
	}
	if s.Check != nil && s.Check.SignIn == checkNeeded {
		return fmt.Sprintf("to sign in: run `%s`", mcpLoginHint(s.Service, p.Profile, loginFile(ctx, p, s.entry.ConfigFile != "")))
	}
	if s.drift == nil {
		return ""
	}
	remove := mcp.RemoveNamesCommand(s.Name)
	if s.drift.Kind == mcp.DriftProfileMissing {
		return fmt.Sprintf("broken: run `%s` or `%s`", remove, mcp.RecreateCommand(s.entry.Host, p.Profile, loginFile(ctx, p, s.entry.ConfigFile != "")))
	}
	return fmt.Sprintf("broken: %s; run `%s` and add it again", mcp.DriftMessage("it", s.entry, p.Profile, *s.drift), remove)
}

// loginFile returns the config file that a login hint for the servers of profile p must name, or "" when the login's
// default file is that file. pinned says whether the servers are pinned to a config file. A pinned server logs in to the
// file it is pinned to. An unpinned server is checked against ~/.databrickscfg, and login writes to the file
// DATABRICKS_CONFIG_FILE names, so the hint names the checked file when the environment names another one, or one that
// cannot be resolved. ctx must be the caller's, not one that withConfigFile has set to the profile's file.
func loginFile(ctx context.Context, p mcpListProfile, pinned bool) string {
	if pinned {
		return filepath.ToSlash(p.configPath)
	}
	environment := env.Get(ctx, mcpconfig.ConfigFileEnv)
	if environment == "" {
		return ""
	}
	path, err := mcp.ResolveConfigFile(ctx, environment)
	if err == nil && mcp.SamePath(path, p.configPath) {
		return ""
	}
	return filepath.ToSlash(p.configPath)
}

// listAgentsText lists the agents of a server, with the status of each entry that needs a word.
func listAgentsText(agentList []mcpListAgent) string {
	parts := make([]string, 0, len(agentList))
	for _, a := range agentList {
		text := installer.AgentDisplayName(a.Name)
		switch a.Status {
		case agentStatusChanged:
			text += " (changed)"
		case agentStatusMissingOnDisk:
			text += " (missing on disk)"
		case agentStatusModified:
			text += " (modified)"
		case agentStatusPathChanged:
			text += " (path changed)"
		case statusUnknown:
			text += " (unknown)"
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, ", ")
}

// unmanagedKindText describes an unmanaged entry kind for the text listing.
func unmanagedKindText(kind string) string {
	switch kind {
	case unmanagedKindUGProxy:
		return "ug mcp-proxy"
	case unmanagedKindNoRecord:
		return "databricks aitools mcp serve, no install record"
	}
	return "/ai-gateway/mcp-services/ URL"
}
