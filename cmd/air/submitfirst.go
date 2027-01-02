package aircmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"golang.org/x/sync/errgroup"
)

// speculativeSubmitEnv opts in to submitting the run before its launch files finish uploading.
// The server holds the create until command.sh exists, which needs a server that advertises
// await_cli_launch_command_path. Default off.
const speculativeSubmitEnv = "DATABRICKS_AIR_CLI_SPECULATIVE_SUBMIT"

// submitFirstCapabilityTTL bounds how long a host's advertised capability is trusted. A host whose
// entry is older, or missing, uses the normal order, and its next config:validate refreshes the entry.
const submitFirstCapabilityTTL = 5 * time.Minute

// cancelSpeculativeRunTimeout bounds the cancel that follows a failed speculative submit.
const cancelSpeculativeRunTimeout = 30 * time.Second

// submitFirstNow is the clock the capability cache reads. Tests replace it.
var submitFirstNow = time.Now

// submitFirstCacheFile returns the capability cache file, or "" when the user cache dir is
// unavailable, in which case every launch uses the normal order. Tests replace it so they never
// touch the real user cache.
var submitFirstCacheFile = func() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "databricks", "air", "submit-first.json")
}

type submitFirstEntry struct {
	Advertised bool      `json:"advertised"`
	At         time.Time `json:"at"`
}

// submitFirstCacheMu serializes the writers in this process. Two processes can still race: each
// reads, changes and renames, so the later rename can drop the other's entry. That loss is bounded
// by the TTL, since the next config:validate response for the host writes the entry again.
var submitFirstCacheMu sync.Mutex

// readSubmitFirstCache returns the cache entries. A missing or corrupt file reads as empty.
func readSubmitFirstCache(path string) map[string]submitFirstEntry {
	entries := map[string]submitFirstEntry{}
	data, err := os.ReadFile(path)
	if err != nil {
		return entries
	}
	// A corrupt file is ignored; the next write replaces it.
	_ = json.Unmarshal(data, &entries)
	return entries
}

// updateSubmitFirstCache applies change to the cache file. It writes a temp file and renames it, so a
// reader never sees a partial file.
func updateSubmitFirstCache(change func(map[string]submitFirstEntry)) {
	path := submitFirstCacheFile()
	if path == "" {
		return
	}
	submitFirstCacheMu.Lock()
	defer submitFirstCacheMu.Unlock()
	entries := readSubmitFirstCache(path)
	change(entries)
	data, err := json.Marshal(entries)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "submit-first-*.json")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	_ = os.Rename(tmp.Name(), path)
}

// recordSubmitFirstCapability stores what the server advertised for host.
func recordSubmitFirstCapability(host string, advertised bool) {
	updateSubmitFirstCache(func(entries map[string]submitFirstEntry) {
		entries[host] = submitFirstEntry{Advertised: advertised, At: submitFirstNow()}
	})
}

// noteSubmitFirstCapability records a config:validate response's advertisement. It writes only when
// the opt-in is on, so a CLI without it never creates the cache file.
func noteSubmitFirstCapability(ctx context.Context, host string, advertised bool) {
	if speculativeSubmitEnabled(ctx) {
		recordSubmitFirstCapability(host, advertised)
	}
}

// submitFirstAdvertised reports whether host advertised the server wait within the TTL.
func submitFirstAdvertised(host string) bool {
	path := submitFirstCacheFile()
	if path == "" {
		return false
	}
	submitFirstCacheMu.Lock()
	defer submitFirstCacheMu.Unlock()
	entry, ok := readSubmitFirstCache(path)[host]
	if !ok || !entry.Advertised {
		return false
	}
	age := submitFirstNow().Sub(entry.At)
	// An entry dated in the future (a clock that moved back, or a copied file) is not trusted.
	return age >= 0 && age < submitFirstCapabilityTTL
}

// hasSnapshot reports whether the run uploads a code snapshot. submitWorkload and canSpeculate both
// use it, so the two decide snapshots the same way.
func hasSnapshot(cfg *runConfig) bool {
	return cfg.CodeSource != nil && cfg.CodeSource.Snapshot != nil
}

func speculativeSubmitEnabled(ctx context.Context) bool {
	on, err := strconv.ParseBool(env.Get(ctx, speculativeSubmitEnv))
	return err == nil && on
}

// canSpeculate reports whether this submission may submit before staging finishes. Each condition
// is a safety rule, not a tuning knob:
//   - the opt-in is set, and the host advertised the server wait within the TTL, so the server will
//     hold the create until command.sh exists. The first launch to a host uses the normal order;
//   - the launch dir is under a /Workspace/Users/ home, the only place the server waits for;
//   - no code snapshot: its content upload must finish before the payload can reference it;
//   - no caller idempotency key: a speculative submit always uses a CLI-generated token, so it can
//     never reuse a key the caller may have used for an earlier run.
func canSpeculate(ctx context.Context, w *databricks.WorkspaceClient, cfg *runConfig, idempotencyKey, commandPath string) bool {
	return speculativeSubmitEnabled(ctx) &&
		serverWaitsForLaunchPath(commandPath) &&
		!hasSnapshot(cfg) &&
		idempotencyKey == "" &&
		(cfg.IdempotencyToken == nil || *cfg.IdempotencyToken == "") &&
		submitFirstAdvertised(w.Config.Host)
}

// serverWaitsForLaunchPath mirrors the server's rule (isCliLaunchCommandPath). The server waits only
// for a command_path under /Workspace/Users/; under any other base it checks once, so a speculative
// submit there would fail.
func serverWaitsForLaunchPath(commandPath string) bool {
	return strings.HasPrefix(commandPath, "/Workspace/Users/") && strings.Contains(commandPath, "/.air/cli_launch/")
}

// splitCommandScripts separates the command.sh files (one per container, plus the top-level one)
// from the other launch files.
func splitCommandScripts(items []uploadItem) (others, commands []uploadItem) {
	for _, item := range items {
		if path.Base(item.name) == commandScriptName {
			commands = append(commands, item)
		} else {
			others = append(others, item)
		}
	}
	return others, commands
}

// uploadCommandLast uploads every launch file except command.sh in parallel, then the command.sh
// files. Invariant: a writer must finish every file a launch dir references before it writes
// command.sh, because the server treats command.sh as "the dir is complete". Otherwise a failed
// env-file upload would run the job without its env vars or secrets, silently. Writers other than
// this CLI are not covered by this rule (see the PR description).
func uploadCommandLast(ctx context.Context, w fileWriter, items []uploadItem) error {
	others, commands := splitCommandScripts(items)
	if err := mkdirArtifactSubdirs(ctx, w, items); err != nil {
		return err
	}
	if err := writeArtifacts(ctx, w, others); err != nil {
		return err
	}
	return writeArtifacts(ctx, w, commands)
}

// submitWorkloadSpeculative submits the run while its launch files upload. The order is:
//  1. create the launch dir. The server checks the dir when it creates the run, so it must exist
//     before the submit;
//  2. upload the files (command.sh last) in the background, and in parallel validate the config and
//     build the submit request;
//  3. submit once the config has validated, so an invalid config never creates a run. The uploads
//     still run; the server waits for command.sh.
//
// Any failure after the submit cancels the run.
//
// The caller has already resolved the launch paths and built the items, and has checked canSpeculate.
func submitWorkloadSpeculative(ctx context.Context, w *databricks.WorkspaceClient, cfg *runConfig, fc fileWriter, items []uploadItem, commandPath string, containers []submittedContainer, deps []string, showProgress bool) (runID int64, runURL string, err error) {
	if err := mkdirLaunchDir(ctx, fc); err != nil {
		return 0, "", err
	}
	token := uuid.New().String()

	stageCtx, stopStaging := context.WithCancel(ctx)
	defer stopStaging()
	staged := make(chan error, 1)
	go func() {
		staged <- withSpinner(ctx, showProgress, "Staging run artifacts…", func() error {
			return uploadCommandLast(stageCtx, fc, items)
		})
	}()
	// stopBeforeSubmit ends the uploads when the run will not be submitted, and waits for them to stop.
	stopBeforeSubmit := func() {
		stopStaging()
		<-staged
	}

	var validationUnavailable bool
	var request submitRequest
	var workspaceID int64
	prep, prepCtx := errgroup.WithContext(ctx)
	prep.Go(func() (err error) {
		validationUnavailable, err = preflightValidate(prepCtx, w, cfg, commandPath, containers, token)
		return err
	})
	prep.Go(func() (err error) {
		request, err = buildSubmitRequest(prepCtx, w, cfg, commandPath, token, deps, snapshotResult{})
		return err
	})
	prep.Go(func() error {
		workspaceID = workspaceIDForRunLink(prepCtx, w)
		return nil
	})
	if err := prep.Wait(); err != nil {
		stopBeforeSubmit()
		return 0, "", err
	}
	if err := ctx.Err(); err != nil {
		stopBeforeSubmit()
		return 0, "", err
	}

	// The submit is not canceled with the caller: once the request is sent, Jobs may create the run
	// even if the response comes back late, and then the run must be canceled, not orphaned.
	runID, err = submitRun(context.WithoutCancel(ctx), w, request.payload, request.poolID, request.priorityClass, cfg.unityCatalogImagePath(), containers, cfg.interactive)
	if err != nil {
		stopBeforeSubmit()
		return 0, "", err
	}

	if stageErr := <-staged; stageErr != nil {
		return 0, "", cancelSpeculativeRun(ctx, w, runID, stageErr)
	}
	// Warn only after staging so the warning doesn't interleave with the spinner.
	if validationUnavailable && cmdio.HasIO(ctx) {
		cmdio.LogString(ctx, "Warning: server-side config validation was unavailable; continuing with submission.")
	}
	return runID, dashboardURL(w.Config.Host, runID, workspaceID), nil
}

// cancelSpeculativeRun cancels a run that was submitted before its launch files finished uploading,
// and returns the cause. It ignores the caller's context, so the cancel still runs when the caller
// is interrupted. If the cancel fails, the returned error names the run id so the user can cancel it
// by hand.
func cancelSpeculativeRun(ctx context.Context, w *databricks.WorkspaceClient, runID int64, cause error) error {
	cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelSpeculativeRunTimeout)
	defer cancel()
	if err := w.Jobs.CancelRunByRunId(cancelCtx, runID); err != nil {
		return fmt.Errorf("%w; run %d was submitted but could not be canceled (%w); cancel it with: databricks jobs cancel-run %d", cause, runID, err, runID)
	}
	return cause
}
