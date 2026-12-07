package localenv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/hexops/gotextdiff"
	"github.com/hexops/gotextdiff/myers"
	"github.com/hexops/gotextdiff/span"
)

// Filenames and directories the pipeline reads and writes. venvDir is the name of
// the virtualenv folder the package manager provisions. pyprojectFile lives in
// detect.go, the first consumer of it.
const (
	backupFile = "pyproject.toml.bak"
	venvDir    = ".venv"
)

// backupTimestampLayout is the local-time, second-resolution stamp in a
// timestamped backup name (pyproject.toml.<stamp>.bak); local so a reader can
// tell at a glance when each backup was made. Shared with tests that pin the name.
const backupTimestampLayout = "20060102T150405"

// artifactSource values reported in --json resolved.artifactSource (spec §6).
const (
	artifactNetwork = "network"
	artifactCache   = "cache"
)

// allPhases is the canonical phase order for the --json "phases" array. The
// pipeline seeds every phase pending from this slice and flips each to ok/error
// as the run progresses.
var allPhases = []PhaseName{
	PhasePreflight,
	PhaseResolve,
	PhaseFetch,
	PhaseMerge,
	PhaseProvision,
	PhaseValidate,
}

// Pipeline orchestrates the dbconnect sync phases against a project directory.
type Pipeline struct {
	Mode              Mode
	Check             bool
	ProjectDir        string
	ConstraintBaseURL string
	CacheDir          string
	Flags             ComputeFlags
	Bundle            BundleTarget
	Compute           ComputeClient
	PM                PackageManager

	// SkipConstraints (--no-constraints) leaves the remote Python version and
	// dependency pins unmanaged: the merge writes neither requires-python nor the
	// [tool.uv] constraint block, and any existing values are left untouched. It is
	// orthogonal to Mode (the databricks-connect axis).
	SkipConstraints bool

	// Progress, when non-nil, receives a PhaseStarted call as each phase begins.
	// Left nil by callers that don't render progress (e.g. --output json).
	Progress Reporter

	// res accumulates phase statuses and result fields as the run progresses.
	res *Result

	// venv is the absolute virtualenv folder that provision seeds and validate
	// inspects. Set in preflight.
	venv string

	// venvRel is the venv folder relative to ProjectDir (absolute when
	// UV_PROJECT_ENVIRONMENT is absolute), reported as Result.VenvPath. Set in
	// preflight.
	venvRel string

	// workspaceRoot is the uv workspace root when ProjectDir is a workspace
	// member, else "". Set in preflight.
	workspaceRoot string

	// nowFn supplies the time for backup filenames; nil means time.Now. Injected
	// in tests so backup names are deterministic.
	nowFn func() time.Time
}

// clock returns the current time, using nowFn when injected.
func (p *Pipeline) clock() time.Time {
	if p.nowFn != nil {
		return p.nowFn()
	}
	return time.Now()
}

// Run executes all pipeline phases in order and returns a fully populated Result.
// On a phase error, Result.Error is set and the same error is also returned. The
// Result always carries the full canonical phase list: phases completed before a
// failure are "ok", the failing phase is "error", and the rest are "pending".
func (p *Pipeline) Run(ctx context.Context) (*Result, error) {
	log.Debugf(ctx, CommandName+": mode=%s check=%v project=%s cacheDir=%s constraintBaseURL=%s flags=%+v",
		p.Mode,
		p.Check,
		filepath.ToSlash(p.ProjectDir),
		filepath.ToSlash(p.CacheDir),
		p.ConstraintBaseURL,
		p.Flags,
	)

	// NewResult seeds Phases/Warnings to non-nil slices so --json always emits
	// [] not null; override Phases with the canonical pending phase list.
	p.res = NewResult()
	p.res.SchemaVersion = SchemaVersion
	p.res.Command = CommandName
	p.res.Mode = p.Mode.String()
	p.res.DryRun = p.Check
	p.res.SkipConstraints = p.SkipConstraints
	// Phases start as pending and flip to ok/error as the run progresses.
	p.res.Phases = initialPhases()

	// Stamp wall time from a defer so every exit path is covered — success, a phase
	// failure, and the cancellation reclassification below all return through it.
	start := time.Now()
	defer func() { p.res.DurationMs = time.Since(start).Milliseconds() }()

	if err := p.run(ctx); err != nil {
		// A canceled context means the user or parent interrupted us (SIGINT/
		// SIGTERM). The phase that was running reports its own failure (e.g. uv
		// sync exiting on the signal surfaces as E_PROVISION with "signal:
		// terminated"), which misleads a --json consumer into thinking something
		// broke. Reclassify to E_CANCELED here — the single funnel where ctx is in
		// scope — keeping the recorded FailurePhase and diskMutated so the consumer
		// still knows where we stopped and whether disk was touched.
		//
		// The phase's own error is kept as the wrapped cause rather than replaced:
		// a real failure can race with the signal (uv sync failing on a dependency
		// conflict while the user gives up and hits Ctrl-C), and that cause is the
		// only diagnostic there is.
		if ctx.Err() != nil && p.res.Error != nil {
			// Snapshot the phase's error *before* overwriting Code/Msg below. uvFailure
			// folds uv's stderr — the actual diagnostic (e.g. a dependency-conflict
			// "no solution found") — into Msg, so wrapping only the inner .Err would
			// drop it, leaving less than main in exactly the racing-failure case this
			// is meant to preserve. Wrapping the whole original PipelineError keeps
			// Msg (stderr and all) in the chain.
			orig := &PipelineError{Code: p.res.Error.Code, Msg: p.res.Error.Msg, Err: p.res.Error.Err}
			p.res.Error.Code = ErrCanceled
			p.res.Error.Msg = "interrupted"
			// Two %w verbs keep both the context error and the phase's original error
			// matchable by errors.Is, on one line — errors.Join would embed a newline
			// and break the single-line phase row text mode prints.
			p.res.Error.Err = fmt.Errorf("%w; %w", ctx.Err(), orig)
			// fail() already snapshotted the pre-reclassification text into the
			// errored phase's Detail, which is what text mode prints. Re-sync it so
			// text and --json agree on cancellation (see PipelineError.MarshalJSON).
			p.syncFailureDetail()
			return p.res, p.res.Error
		}
		return p.res, err
	}
	p.res.OK = true
	return p.res, nil
}

// run drives the phases and returns the first phase error. Result bookkeeping
// (phase status, error object) is handled by fail / markOK.
func (p *Pipeline) run(ctx context.Context) error {
	// Phase: preflight — flag validation, manager detection, writability,
	// package-manager availability.
	//
	// Incompatible target flags are a usage error (E_USAGE), reported at preflight
	// before any other work so the failure flows through the phase/JSON reporting
	// (a plain Cobra mutual-exclusion error would print no command JSON object,
	// which the --output json consumer needs).
	p.report(ctx, PhasePreflight)
	if err := ValidateComputeFlags(p.Flags); err != nil {
		return p.fail(PhasePreflight, false, NewError(ErrUsage, err, "invalid compute target flags"))
	}
	// P0 supports only uv; any other detected manager is a clean, non-blaming exit.
	if m := detectManager(p.ProjectDir); m != managerUv {
		return p.fail(PhasePreflight, false, NewError(ErrManagerUnsupported, nil, "%s", managerGuidance(m)))
	}
	// Under --dry-run the pipeline only reads and reports a plan, so it must not
	// mutate anything at preflight. Two preflight steps can write:
	//   - ensureWritable creates and removes a temp file (and would fail a
	//     read-only project the user only wants to inspect);
	//   - PackageManager.EnsureAvailable may install the manager (uv) if missing.
	// Both exist to fail fast before real writes, which --dry-run never performs, so
	// they are skipped in a dry run. Neither result is needed to compute the plan.
	detail := "check"
	if !p.Check {
		if err := ensureWritable(p.ProjectDir); err != nil {
			return p.fail(PhasePreflight, false, NewError(ErrNotWritable, err, "project directory %s is not writable", filepath.ToSlash(p.ProjectDir)))
		}
		version, err := p.PM.EnsureAvailable(ctx)
		if err != nil {
			return p.fail(PhasePreflight, false, asPipelineError(err, ErrUvMissing, "%s unavailable", p.PM.Name()))
		}
		detail = p.PM.Name() + " " + version
	}
	// A uv workspace member shares the venv at the workspace root, where uv sync
	// creates it, and keeps its constraint block in the root pyproject.toml, the
	// only file uv reads constraint-dependencies from.
	// https://docs.astral.sh/uv/concepts/projects/workspaces/
	// Every run asks uv, also for a standalone project: only uv applies its member
	// globs and exclude rules, and one call costs little next to uv sync.
	var rootRel string
	p.workspaceRoot, rootRel = p.discoverWorkspaceRoot(ctx)
	// A discovery failure keeps the standalone behavior, but an interrupt must
	// not: the run would go on to merge as a standalone project and write files.
	if err := ctx.Err(); err != nil {
		return p.fail(PhasePreflight, false, NewError(ErrCanceled, err, "interrupted"))
	}
	venvBase := p.ProjectDir
	if p.workspaceRoot != "" {
		venvBase = p.workspaceRoot
		p.res.UvWorkspaceRoot = filepath.ToSlash(p.workspaceRoot)
		if !p.Check {
			if err := ensureWritable(p.workspaceRoot); err != nil {
				return p.fail(PhasePreflight, false, NewError(ErrNotWritable, err, "uv workspace root %s is not writable", filepath.ToSlash(p.workspaceRoot)))
			}
		}
	}
	if err := p.setVenv(ctx, venvBase, rootRel); err != nil {
		return err
	}
	p.markOK(PhasePreflight, detail)

	// Phase: resolve — compute target → environment key.
	p.report(ctx, PhaseResolve)
	compute, err := p.resolve(ctx)
	if err != nil {
		return err
	}

	// Phase: fetch — constraint artifact for the resolved env key.
	p.report(ctx, PhaseFetch)
	c, err := p.fetch(ctx, compute)
	if err != nil {
		return err
	}

	// Parse the required Python minor from the artifact; a failure here reflects a
	// bad artifact, reported at the fetch phase.
	pyMinor, err := PythonMinorFromRequires(c.RequiresPython)
	if err != nil {
		return p.fail(PhaseFetch, false, NewError(ErrFetch, err, "cannot parse python version from constraints %q", c.RequiresPython))
	}

	// The skip axes are threaded explicitly rather than encoded by clearing c's
	// values, so c keeps the real artifact values throughout. --constraints-only maps
	// to --no-dbconnect: it stops managing the pin (not reported here, not asserted in
	// validate) but keeps the resolved value on c.
	// A workspace member's constraint block goes to the workspace root (see
	// planRootMerge). Discovery never reports a greenfield project as a member
	// (see discoverWorkspaceRoot), so RenderFreshPyproject needs no such option.
	opts := MergeOptions{
		SkipConstraints:            p.SkipConstraints,
		SkipDBConnect:              p.Mode == ModeConstraintsOnly,
		ConstraintsAtWorkspaceRoot: p.workspaceRoot != "",
	}

	dbcVersion := dbcVersionFromPin(c.DatabricksConnect)
	if opts.SkipDBConnect {
		dbcVersion = ""
	}
	p.res.Resolved = &ResolvedInfo{
		PythonVersion:    pyMinor,
		DBConnectVersion: dbcVersion,
		ArtifactSource:   artifactSource(c.FromCache),
	}

	// Phase: merge — compute the merged pyproject.toml (in-memory, no writes yet).
	// The serverless environment version (empty for cluster targets) is written
	// into [tool.databricks.environment] so the project also runs in serverless Jobs.
	p.report(ctx, PhaseMerge)
	mergedBytes, root, greenfield, err := p.mergePlan(ctx, pyMinor, c, compute.ServerlessEnvironmentVersion(), opts)
	if err != nil {
		return err
	}
	p.res.Greenfield = greenfield

	// Check mode stops after planning — nothing below mutates disk.
	if p.Check {
		p.markOK(PhaseMerge, "")
		p.markOK(PhaseProvision, "")
		p.markOK(PhaseValidate, "")
		return nil
	}

	// Apply the merged content to disk (backup first for existing projects).
	if err := p.applyMerge(ctx, mergedBytes, root, greenfield); err != nil {
		return err
	}
	p.markOK(PhaseMerge, "")

	// The merge proved the written pins conflict with the user's dependencies
	// (W_USER_CONSTRAINT_CONFLICT): uv sync would deterministically fail to resolve
	// them, so report the conflict now — with a distinct E_PROVISION_CONFLICT code —
	// instead of spending a doomed Python install and sync. The constraints are
	// already on disk (diskMutated=true), which the extension's recovery flow relies
	// on, and the failure is attributed to the provision phase it stands in for.
	// Gating this pre-sync check on the CLI's own merge detection keeps it
	// structural for the direct-pin case: it reports the conflict before a doomed
	// sync and never false-positives on an unrelated failure. Transitive conflicts
	// the merge phase cannot see are classified later, from uv's stderr, in
	// uvManager.Provision (see isUvResolutionConflict).
	p.report(ctx, PhaseProvision)
	if p.hasConstraintConflictWarning() {
		return p.fail(PhaseProvision, true, NewError(ErrProvisionConflict, nil,
			"dependency pins conflict with the environment constraints; relax the conflicting pins and re-run (see warnings)"))
	}

	// Phase: provision — ensure Python, run uv sync, seed pip.
	if err := p.provision(ctx, pyMinor); err != nil {
		return err
	}

	// Phase: validate — assert the venv matches the target.
	p.report(ctx, PhaseValidate)
	return p.validate(ctx, pyMinor, c.DatabricksConnect, opts)
}

// setVenv sets the venv folder where uv sync puts the project environment:
// UV_PROJECT_ENVIRONMENT when set, else .venv in venvBase (the workspace root
// or ProjectDir). rootRel is venvBase relative to the symlink-resolved
// ProjectDir ("" outside a workspace; see discoverWorkspaceRoot).
func (p *Pipeline) setVenv(ctx context.Context, venvBase, rootRel string) error {
	name := env.Get(ctx, EnvUvProjectEnvironment)
	switch {
	case name == "":
		p.venv = filepath.Join(venvBase, venvDir)
		p.venvRel = filepath.Join(rootRel, venvDir)
	case filepath.IsAbs(name):
		// uv uses an absolute value as is. It is reported as is too: a relative
		// path cannot cross drives.
		p.venv = filepath.Clean(name)
		p.venvRel = p.venv
	case filepath.VolumeName(name) != "":
		// A Windows drive-relative value such as C:envs\x names a folder on that
		// drive; uv uses it as is.
		p.venv = filepath.Clean(name)
		p.venvRel = p.venv
	case strings.HasPrefix(filepath.ToSlash(name), "/"):
		// A Windows rooted path such as \envs\x: uv keeps only the drive of the
		// root for it.
		p.venv = filepath.Clean(filepath.VolumeName(venvBase) + name)
		p.venvRel = p.venv
	default:
		// uv joins a relative value to its working folder. On Unix that folder is
		// symlink-resolved, so ".." in the value climbs the real folders; Windows
		// keeps the path as given and resolves ".." by text.
		base := venvBase
		if runtime.GOOS != "windows" {
			resolved, err := filepath.EvalSymlinks(venvBase)
			if err != nil {
				return p.fail(PhasePreflight, false, NewError(ErrNotWritable, err, "cannot resolve %s to place %s=%s", filepath.ToSlash(venvBase), EnvUvProjectEnvironment, filepath.ToSlash(name)))
			}
			base = resolved
		}
		p.venv = filepath.Join(base, name)
		p.venvRel = filepath.Join(rootRel, name)
	}
	return nil
}

// resolve runs ResolveCompute and records the resolve phase.
func (p *Pipeline) resolve(ctx context.Context) (*ComputeInfo, error) {
	compute, err := ResolveCompute(ctx, p.Flags, p.Compute, p.Bundle)
	if err != nil {
		return nil, p.fail(PhaseResolve, false, asPipelineError(err, ErrResolve, "compute resolution failed"))
	}
	p.res.Compute = compute
	p.markOK(PhaseResolve, fmt.Sprintf("source=%s envKey=%s", compute.Source, compute.EnvKey))
	return compute, nil
}

// fetch fetches constraints for the resolved target and records the fetch phase.
// Under --dry-run the cache is not populated, so a dry run performs no disk writes
// (an existing cache is still read for offline fallback).
func (p *Pipeline) fetch(ctx context.Context, compute *ComputeInfo) (*Constraints, error) {
	c, err := FetchConstraints(ctx, p.ConstraintBaseURL, compute.EnvKey, p.CacheDir, !p.Check)
	if err != nil {
		// FetchConstraints classifies the cause: E_ENV_UNSUPPORTED for a missing
		// key (404) versus E_FETCH for transport failure with no cache. Both are
		// discovered here, so both are reported at the fetch phase (the JSON keeps
		// the failing phase and error.failurePhase in agreement).
		return nil, p.fail(PhaseFetch, false, asPipelineError(err, ErrFetch, "fetch constraints failed"))
	}
	p.markOK(PhaseFetch, fmt.Sprintf("source=%s fromCache=%v", c.SourceURL, c.FromCache))
	return c, nil
}

// pyprojectPath returns the path to pyproject.toml in the project directory.
func (p *Pipeline) pyprojectPath() string {
	return filepath.Join(p.ProjectDir, pyprojectFile)
}

// backupPath returns the path to the canonical pyproject.toml backup file in dir.
func backupPath(dir string) string {
	return filepath.Join(dir, backupFile)
}

// timestampedBackupBase is the <dir>/pyproject.toml.<local timestamp> stem
// a non-first backup name is built from.
func (p *Pipeline) timestampedBackupBase(dir string) string {
	return filepath.Join(dir, pyprojectFile+"."+p.clock().Format(backupTimestampLayout))
}

// backupCurrent writes content to a backup of the pyproject.toml in dir and
// returns its path, never overwriting an existing backup (invariant 2). The canonical
// pyproject.toml.bak is written once and kept as the pristine original; later
// backups are pyproject.toml.<timestamp>.bak. mode is preserved onto the file.
func (p *Pipeline) backupCurrent(dir string, content []byte, mode os.FileMode) (string, error) {
	canonical := backupPath(dir)
	switch err := writeNew(canonical, content, mode); {
	case err == nil:
		return canonical, nil
	case !errors.Is(err, os.ErrExist):
		return "", err
	}

	base := p.timestampedBackupBase(dir)
	candidate := base + ".bak"
	for i := 1; ; i++ {
		// Only a name collision advances the suffix, so the loop terminates.
		switch err := writeNew(candidate, content, mode); {
		case err == nil:
			return candidate, nil
		case !errors.Is(err, os.ErrExist):
			return "", err
		}
		candidate = fmt.Sprintf("%s-%d.bak", base, i)
	}
}

// plannedBackupName previews the backup name a real run would create — canonical
// .bak if none exists yet, else a timestamped name — for --dry-run only. Best-effort:
// an unstattable .bak returns an error the caller treats as "nothing to report".
func (p *Pipeline) plannedBackupName(dir string) (string, error) {
	canonical := backupPath(dir)
	_, statErr := os.Stat(canonical)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		return canonical, nil
	case statErr == nil:
		return p.timestampedBackupBase(dir) + ".bak", nil
	default:
		return "", statErr
	}
}

// mergePlan computes the merged pyproject.toml bytes (without writing to disk),
// decides greenfield vs. existing, and builds the Plan (populated only under
// --dry-run). opts selects which managed axes are written. envVersion is the
// serverless environment version to write into [tool.databricks.environment], or
// "" for a cluster target.
func (p *Pipeline) mergePlan(_ context.Context, pyMinor string, c *Constraints, envVersion string, opts MergeOptions) (merged []byte, root *rootMerge, greenfield bool, err error) {
	pyproject := p.pyprojectPath()

	// The merge base is the live pyproject.toml, not the backup. MergeManaged
	// rewrites only the three managed regions and preserves every other byte, and
	// it is idempotent on its own output — so merging onto the current file yields
	// managed regions identical to merging onto the pristine .bak, but without
	// discarding edits the user made between syncs (add a dependency, then
	// re-sync). The .bak stays a one-time safety copy of the pre-sync original, not
	// the merge base.
	var baseBytes []byte
	data, rerr := os.ReadFile(pyproject)
	switch {
	case rerr == nil:
		baseBytes = data
	case !errors.Is(rerr, os.ErrNotExist):
		// Only a genuine not-exist means greenfield. Any other read error on an
		// existing pyproject.toml (permission change, transient I/O, delete race
		// after detectManager saw it) must not be misread as greenfield — that
		// would render a fresh file and overwrite the user's project with no
		// backup. Fail instead of destroying unrecoverable state (invariant 2).
		return nil, nil, false, p.fail(PhaseMerge, false, NewError(ErrMerge, rerr, "read pyproject.toml %s failed", filepath.ToSlash(pyproject)))
	}
	greenfield = baseBytes == nil

	// envVersion (empty for cluster targets) is deliberately NOT gated by
	// SkipDBConnect: unlike the databricks-connect pin (a managed *dependency* the
	// mode opts out of), it records the resolved compute *target*, kept so VS Code
	// and serverless Jobs can still discover it.
	//
	// The skip axes govern only what is *written*: provisioning still installs and
	// validates the resolved Python (pyMinor), so a kept requires-python disjoint
	// from the target surfaces as a normal E_PROVISION, not a guessed alternative.
	effective := *c
	effective.EnvironmentVersion = envVersion

	var changedRegions []string
	if greenfield {
		// No existing pyproject.toml — render a fresh one. The project name comes
		// from the directory name as a reasonable default. Only the regions actually
		// rendered are reported (requires-python and tool.uv omitted under
		// --no-constraints; databricks-connect omitted under --no-dbconnect).
		merged = RenderFreshPyproject(projectName(p.ProjectDir), effective, opts)
		if !opts.SkipConstraints {
			changedRegions = append(changedRegions, regionRequiresPython, regionToolUv)
		}
		if !opts.SkipDBConnect && c.DatabricksConnect != "" {
			changedRegions = append(changedRegions, regionDatabricksConnect)
		}
		if envVersion != "" {
			changedRegions = append(changedRegions, regionDatabricksEnvironment)
		}
	} else {
		merged, changedRegions, err = MergeManaged(baseBytes, effective, opts)
		if err != nil {
			return nil, nil, greenfield, p.fail(PhaseMerge, false, NewError(ErrMerge, err, "merge managed regions failed"))
		}
		// Surface merge-quality warnings (overridden, consolidated, or duplicated pins,
		// conflicting user constraints) from the pre-merge file. Greenfield has nothing of
		// the user's to override, so it is skipped. This runs for both dry-run and real
		// runs so the --json consumer sees the same warnings either way. The databricks-connect
		// edits come from the merge itself (planDBConnect), so a warning can never claim a
		// rewrite or removal that did not happen.
		p.res.Warnings = append(p.res.Warnings,
			detectMergeWarnings(baseBytes, effective, planDBConnect(baseBytes, effective, opts), opts)...)
		if !opts.SkipConstraints {
			if opts.ConstraintsAtWorkspaceRoot {
				p.res.Warnings = append(p.res.Warnings,
					memberConstraintsWarnings(merged, pyproject, filepath.Join(p.workspaceRoot, pyprojectFile))...)
			} else {
				p.res.Warnings = append(p.res.Warnings,
					userConstraintsReplacedWarnings(baseBytes, effective.ConstraintDeps, pyproject)...)
			}
		}
	}

	root, err = p.planRootMerge(c.ConstraintDeps, opts)
	if err != nil {
		return nil, nil, greenfield, err
	}
	if root != nil && root.changed {
		changedRegions = append(changedRegions, regionWorkspaceToolUv)
	}

	// Under --dry-run, build the plan (with a diff) for reporting. A real run does
	// not need the diff.
	if p.Check {
		diff := pyprojectDiff(pyprojectFile, baseBytes, merged, greenfield)
		if root != nil {
			diff += pyprojectDiff("uv workspace root "+pyprojectFile, root.base, root.merged, false)
		}
		plan := &Plan{
			WouldWrite:         filepath.ToSlash(pyproject),
			Diff:               diff,
			ChangedRegions:     changedRegions,
			WouldInstallPython: pyMinor,
		}
		// Report a backup only when the run would actually write one (i.e. it changes
		// the file); a no-op re-run writes none.
		if !greenfield && !bytes.Equal(merged, baseBytes) {
			if backupName, statErr := p.plannedBackupName(filepath.Dir(pyproject)); statErr == nil {
				plan.WouldBackup = filepath.ToSlash(backupName)
			}
		}
		// Unlike the member file, the root is reported only when the run changes
		// it; Result.UvWorkspaceRoot already names the root.
		if root != nil && root.changed {
			plan.WouldWriteUvWorkspace = filepath.ToSlash(root.path)
			if backupName, statErr := p.plannedBackupName(p.workspaceRoot); statErr == nil {
				plan.WouldBackupUvWorkspace = filepath.ToSlash(backupName)
			}
		}
		p.res.Plan = plan
	}
	return merged, root, greenfield, nil
}

// rootMerge is the planned change to the workspace root pyproject.toml.
type rootMerge struct {
	path    string
	base    []byte
	merged  []byte
	changed bool
}

// planRootMerge merges the constraint block into the workspace root
// pyproject.toml. It returns nil when there is no workspace root or when
// constraints are not managed (--no-constraints).
func (p *Pipeline) planRootMerge(deps []string, opts MergeOptions) (*rootMerge, error) {
	if p.workspaceRoot == "" || opts.SkipConstraints {
		return nil, nil
	}
	path := filepath.Join(p.workspaceRoot, pyprojectFile)
	base, err := os.ReadFile(path)
	if err != nil {
		return nil, p.fail(PhaseMerge, false, NewError(ErrMerge, err, "read workspace root pyproject.toml %s failed", filepath.ToSlash(path)))
	}
	merged, changed, replaced, err := MergeToolUvBlock(base, deps)
	if err != nil {
		return nil, p.fail(PhaseMerge, false, NewError(ErrMerge, err, "merge workspace root constraints failed"))
	}
	// Earlier pins are replaced, whether an earlier run (maybe for another
	// bundle) wrote them or the user did, and the new ones apply to every member.
	if replaced {
		p.res.Warnings = append(p.res.Warnings, Warning{
			Code:    WarnUvWorkspaceConstraintsReplaced,
			Message: fmt.Sprintf("the constraint pins in %s are replaced; all members of this uv workspace share them", filepath.ToSlash(path)),
		})
	}
	return &rootMerge{path: path, base: base, merged: merged, changed: changed}, nil
}

// pyprojectDiff renders the unified diff the --dry-run plan reports for one
// pyproject.toml. label is the file name shown in the diff headers: an existing
// file diffs label against label+".new"; a greenfield file has empty old content
// and label in both headers.
func pyprojectDiff(label string, base, merged []byte, greenfield bool) string {
	oldStr := ""
	newStr := string(merged)
	oldName := label
	newName := label
	if !greenfield {
		oldStr = string(base)
		newName = label + ".new"
	}
	edits := myers.ComputeEdits(span.URIFromPath(oldName), oldStr, newStr)
	return fmt.Sprint(gotextdiff.ToUnified(oldName, newName, oldStr, edits))
}

// applyMerge writes the merged bytes to disk, backing up the current
// pyproject.toml first. From the backup copy onward, disk has been mutated.
func (p *Pipeline) applyMerge(_ context.Context, mergedBytes []byte, root *rootMerge, greenfield bool) error {
	backup, mutated, perr := p.writePyproject(p.pyprojectPath(), mergedBytes, greenfield)
	// A backup written before a failed write is still reported, so the consumer
	// can restore from it.
	if backup != "" {
		p.res.BackupPath = filepath.ToSlash(backup)
	}
	if perr != nil {
		return p.fail(PhaseMerge, mutated, perr)
	}
	if root != nil && root.changed {
		// The member is written first, so a root failure reports disk as mutated
		// when either write changed it.
		rootBackup, rootMutated, perr := p.writePyproject(root.path, root.merged, false)
		if rootBackup != "" {
			p.res.UvWorkspaceBackupPath = filepath.ToSlash(rootBackup)
		}
		if perr != nil {
			perr.Msg = "uv workspace root: " + perr.Msg
			return p.fail(PhaseMerge, mutated || rootMutated, perr)
		}
	}
	return nil
}

// writePyproject writes merged over the pyproject.toml at path, backing up the
// current file first (into the same folder) unless greenfield. A no-op merge
// writes nothing and returns no backup. diskMutated reports whether disk changed,
// on success and on failure; on failure the caller passes it to p.fail.
func (p *Pipeline) writePyproject(path string, merged []byte, greenfield bool) (backup string, diskMutated bool, perr *PipelineError) {
	if !greenfield {
		// Stat+read up front: mode is preserved onto the backup, content is the
		// no-op base and the backup source. Fail before any write (no mutation yet)
		// rather than swallow a stat/read error on an existing pyproject.toml.
		info, statErr := os.Stat(path)
		if statErr != nil {
			return "", false, NewError(ErrMerge, statErr, "stat pyproject.toml %s failed", filepath.ToSlash(path))
		}
		current, readErr := os.ReadFile(path)
		if readErr != nil {
			return "", false, NewError(ErrMerge, readErr, "read pyproject.toml %s failed", filepath.ToSlash(path))
		}

		// No-op: the merged output already matches disk. On an idempotent re-run
		// mergePlan reproduces the current file byte for byte, so rewriting it would
		// only advance the mtime — spuriously invalidating file watchers and uv.lock
		// freshness checks — without changing content. Skip both the backup and the
		// write, leaving disk (and every existing backup) exactly as it was.
		if bytes.Equal(current, merged) {
			return "", false, nil
		}

		// Back up before overwriting (invariant 2). A partial backup is possible
		// mid-write, so report disk as mutated on error.
		b, backupErr := p.backupCurrent(filepath.Dir(path), current, info.Mode().Perm())
		if backupErr != nil {
			return "", true, NewError(ErrMerge, backupErr, "backup pyproject.toml failed")
		}
		backup = b
	}

	if err := atomicfile.Write(path, merged, 0o644); err != nil {
		code := ErrMerge
		if greenfield {
			code = ErrWrite
		}
		return backup, true, NewError(code, err, "write pyproject.toml failed")
	}
	return backup, true, nil
}

// provision ensures the required Python version is installed, runs uv sync, and
// seeds pip. All three are reported under the provision phase.
func (p *Pipeline) provision(ctx context.Context, pyMinor string) error {
	selection, err := p.PM.EnsurePython(ctx, pyMinor)
	if err != nil {
		return p.fail(PhaseProvision, true, asPipelineError(err, ErrPythonInstall, "ensure python %s failed", pyMinor))
	}
	// Record how Python was resolved before sync: if provisioning fails after an
	// installed fallback was selected, IDE consumers still need that categorical
	// fact to offer the correct manual recovery without receiving the path.
	p.res.PythonResolution = selection.Resolution
	if selection.Resolution == PythonResolutionInstalledFallback {
		// Only the fallback yields a concrete interpreter path; the normal path's
		// Executable is just the minor request. The text summary names it (json:"-").
		p.res.PythonInterpreter = selection.Executable
	}
	if err := p.PM.Provision(ctx, p.ProjectDir, selection.Executable); err != nil {
		return p.fail(PhaseProvision, true, asPipelineError(err, ErrProvision, "provision failed"))
	}
	if err := p.PM.PostProvision(ctx, p.ProjectDir, p.venv); err != nil {
		return p.fail(PhaseProvision, true, asPipelineError(err, ErrProvision, "post-provision failed"))
	}
	p.markOK(PhaseProvision, "")
	return nil
}

// hasConstraintConflictWarning reports whether the merge phase recorded a provable
// user/environment version conflict (W_USER_CONSTRAINT_CONFLICT). It reads the
// warnings already accumulated on the Result, which the merge phase populates
// before provision runs, so it is only meaningful once merge has completed.
func (p *Pipeline) hasConstraintConflictWarning() bool {
	for _, w := range p.res.Warnings {
		if w.Code == WarnUserConstraintConflict {
			return true
		}
	}
	return false
}

// validate reads the Python and databricks-connect versions from the venv and
// populates the venv path. dbcPin is the resolved databricks-connect pin; when it
// is not managed (opts.SkipDBConnect) the databricks-connect assertion and version
// reporting are skipped.
func (p *Pipeline) validate(ctx context.Context, expectedPyMinor, dbcPin string, opts MergeOptions) error {
	info, err := p.PM.Validate(ctx, p.ProjectDir, p.venv)
	if err != nil {
		return p.fail(PhaseValidate, true, asPipelineError(err, ErrValidate, "validation failed"))
	}
	pyVer, dbcVer := info.PythonMinor, info.DBConnect

	// A standalone pyspark installed alongside databricks-connect collides only when the
	// collision is *live*. databricks-connect vendors its own pyspark, so the two share
	// the pyspark namespace and whichever install's files win the overwrite decide
	// whether `import databricks.connect` works. When it does not, the environment
	// genuinely cannot start a session (surfacing to users as an opaque Java or protobuf
	// error), so fail here rather than report it ready. But a stale, orphaned pyspark
	// dist-info left behind by an install databricks-connect's files won leaves the
	// metadata probe reporting a pyspark version while the environment imports fine —
	// failing on that would reject a working setup, so require an actual import failure.
	if dbcVer != "" && info.Pyspark != "" && info.DBConnectImportErr != "" {
		return p.fail(PhaseValidate, true, NewError(ErrValidate, nil,
			"databricks-connect %s cannot be imported (%s) because a standalone pyspark %s is installed alongside it — they share the pyspark package and overwrite each other. Remove the standalone pyspark dependency from your project and re-run setup; if you need a local Spark session, keep it in a separate virtual environment",
			dbcVer, info.DBConnectImportErr, info.Pyspark))
	}

	// Assert the installed Python minor matches the target.
	if pyVer != expectedPyMinor {
		return p.fail(PhaseValidate, true, NewError(ErrValidate, nil,
			"python version mismatch: want %s, got %s", expectedPyMinor, pyVer))
	}

	// When databricks-connect is managed, assert the installed major matches the
	// pin's major. dbcPin is e.g. "databricks-connect~=17.2.0"; dbcVer is "17.2.0".
	if !opts.SkipDBConnect && dbcPin != "" {
		pinMajor := dbcMajorFromPin(dbcPin)
		if pinMajor == "" {
			return p.fail(PhaseValidate, true, NewError(ErrValidate, nil,
				"cannot determine databricks-connect major version from pin %q", dbcPin))
		}
		installedMajor := majorVersion(dbcVer)
		if installedMajor == "" {
			return p.fail(PhaseValidate, true, NewError(ErrValidate, nil,
				"cannot determine installed databricks-connect major version from %q", dbcVer))
		}
		if pinMajor != installedMajor {
			return p.fail(PhaseValidate, true, NewError(ErrValidate, nil,
				"databricks-connect major version mismatch: want %s.x, got %s", pinMajor, dbcVer))
		}
	}

	// Report the installed databricks-connect version only when it is a managed
	// dependency, so the spec omits dbconnectVersion even if the package is present
	// transitively.
	managed := !opts.SkipDBConnect && dbcPin != ""

	detail := "python=" + pyVer
	if managed && dbcVer != "" {
		detail += " databricks-connect=" + dbcVer
	}
	p.markOK(PhaseValidate, detail)

	// venvPath is reported relative to the project root (spec §6.1): the VS Code
	// consumer already knows the project root (it sets the working directory
	// when it shells out). By default it is ".venv", or a path such as
	// "../../.venv" for a workspace member (see discoverWorkspaceRoot); it is
	// absolute only when UV_PROJECT_ENVIRONMENT is absolute.
	p.res.VenvPath = filepath.ToSlash(p.venvRel)
	if p.res.Resolved != nil {
		if managed {
			p.res.Resolved.DBConnectVersion = dbcVer
		} else {
			p.res.Resolved.DBConnectVersion = ""
		}
	}
	return nil
}

// initialPhases returns the canonical phase list with every phase pending.
func initialPhases() []PhaseStatus {
	phases := make([]PhaseStatus, len(allPhases))
	for i, name := range allPhases {
		phases[i] = PhaseStatus{Phase: name, Status: StatusPending}
	}
	return phases
}

// report announces entry into a phase to the Progress reporter, if one is set,
// and logs the transition at debug level so --debug keeps a phase-by-phase trail.
func (p *Pipeline) report(ctx context.Context, name PhaseName) {
	if p.Progress != nil {
		p.Progress.PhaseStarted(name)
	}
	log.Debugf(ctx, CommandName+": entering phase %s", name)
}

// markOK marks a phase ok with an optional human-readable detail.
func (p *Pipeline) markOK(name PhaseName, detail string) {
	for i := range p.res.Phases {
		if p.res.Phases[i].Phase == name {
			p.res.Phases[i].Status = StatusOK
			p.res.Phases[i].Detail = detail
			return
		}
	}
}

// fail marks the given phase as errored, attaches the error (with its phase and
// disk-mutation flag) to the Result, and returns it. Phases after the failing
// one remain pending.
func (p *Pipeline) fail(phase PhaseName, diskMutated bool, pe *PipelineError) error {
	pe.FailurePhase = phase
	pe.DiskMutated = diskMutated
	for i := range p.res.Phases {
		if p.res.Phases[i].Phase == phase {
			p.res.Phases[i].Status = StatusError
			p.res.Phases[i].Detail = pe.Error()
			break
		}
	}
	p.res.Error = pe
	return pe
}

// syncFailureDetail re-copies the recorded error's text into its phase's Detail.
// fail() sets Detail when the failure happens; a caller that rewrites the error
// afterwards (Run's E_CANCELED reclassification) must call this so text output —
// which prints Detail — keeps agreeing with the --json error object.
func (p *Pipeline) syncFailureDetail() {
	if p.res.Error == nil {
		return
	}
	for i := range p.res.Phases {
		if p.res.Phases[i].Phase == p.res.Error.FailurePhase {
			p.res.Phases[i].Detail = p.res.Error.Error()
			return
		}
	}
}

// asPipelineError returns err as a *PipelineError if it already is one, otherwise
// wraps it with the fallback code and message.
func asPipelineError(err error, fallback ErrorCode, format string, args ...any) *PipelineError {
	if pe, ok := errors.AsType[*PipelineError](err); ok {
		return pe
	}
	return NewError(fallback, err, format, args...)
}

// artifactSource maps the from-cache flag to the JSON artifactSource value.
func artifactSource(fromCache bool) string {
	if fromCache {
		return artifactCache
	}
	return artifactNetwork
}

// versionFromPin extracts the bare version from a dependency pin such as
// "databricks-connect~=17.2.0" → "17.2.0". Returns "" when pin is empty or has
// no version component.
func versionFromPin(pin string) string {
	for i, c := range pin {
		if c >= '0' && c <= '9' {
			return pin[i:]
		}
	}
	return ""
}

// dbcMajorFromPin extracts the major version number from a databricks-connect
// pin string such as "databricks-connect~=17.2.0". Returns "" if unparseable.
func dbcMajorFromPin(pin string) string {
	return majorVersion(versionFromPin(pin))
}

// dbcVersionFromPin returns the pin's version only when it is a concrete
// major.minor.patch, so a range-only pin like "~=17.0" (serverless pins by
// major, databricks/environments#15) reports "" rather than the "17.0" floor
// nothing installs. Gating only the reported version keeps dbcMajorFromPin's raw
// versionFromPin extraction intact for the real-run major assertion in validate.
func dbcVersionFromPin(pin string) string {
	v := versionFromPin(pin)
	if !isFullVersion(v) {
		return ""
	}
	return v
}

// isFullVersion reports whether v has at least three numeric dot-separated
// components, e.g. "17.3.0" but not "17.0". This is not a PEP 440 validator:
// only the leading major.minor.patch must be digit-terminated, so suffixed forms
// like "17.3.0.dev1" or "17.3.0.post1" pass through unchecked. That is fine here
// because real pins are either major-only (~=17.0) or a concrete GA (~=17.3.0).
func isFullVersion(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) < 3 {
		return false
	}
	return isAllDigits(parts[0]) && isAllDigits(parts[1]) && isAllDigits(parts[2])
}

// majorVersion returns the major portion of a version string (digits before the
// first dot), e.g. "17" from "17.2.0". A bare integer like "17" returns "17".
// Returns "" for an empty string or a non-numeric major component, so the
// validate phase rejects a malformed version rather than comparing arbitrary
// strings as major versions.
func majorVersion(v string) string {
	if v == "" {
		return ""
	}
	before, _, ok := strings.Cut(v, ".")
	if !ok {
		before = v
	}
	if before == "" || !isAllDigits(before) {
		return ""
	}
	return before
}

// isAllDigits reports whether s is non-empty and every rune is an ASCII digit.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// defaultProjectName is used for a fresh pyproject.toml when the project
// directory yields no usable PEP 508 name (e.g. filesystem root).
const defaultProjectName = "app"

// projectName derives a PEP 508-valid project name from the project directory.
// filepath.Base(".") / ("") is "." and Base("/") is "/", none of which are valid
// [project].name values, so uv sync would reject the rendered file. Resolve to an
// absolute path first so "." picks up the real directory name, then sanitize to a
// valid identifier, falling back to defaultProjectName when nothing usable remains.
func projectName(dir string) string {
	base := filepath.Base(dir)
	if base == "." || base == string(filepath.Separator) || base == "" {
		if abs, err := filepath.Abs(dir); err == nil {
			base = filepath.Base(abs)
		}
	}
	return sanitizeProjectName(base)
}

// sanitizeProjectName maps an arbitrary directory name to a valid PEP 508 name:
// runs of non-alphanumeric characters collapse to a single "-", and leading and
// trailing separators are trimmed (a PEP 508 name must start and end with an
// alphanumeric). Returns defaultProjectName when nothing usable remains.
func sanitizeProjectName(name string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range name {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		default:
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return defaultProjectName
	}
	return out
}

// writeNew creates path with content, failing (os.ErrExist) rather than
// overwriting an existing file. This no-clobber guarantee (O_EXCL) is why a
// backup can never destroy an earlier one. mode sets the new file's permission
// bits, so a backup keeps a locked-down pyproject.toml's permissions.
func writeNew(path string, content []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, werr := f.Write(content)
	if err := errors.Join(werr, f.Close()); err != nil {
		// Drop the partial file so it can't pose as a complete backup and, being
		// O_EXCL-occupied, block a later run from reclaiming the name. Best-effort.
		_ = os.Remove(path)
		return err
	}
	return nil
}
