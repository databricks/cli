package pkgmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/apps/packagejson"
	"github.com/databricks/cli/libs/log"
	"golang.org/x/mod/semver"
)

const (
	// pnpmPin is used when the template does not provide a pnpm pin.
	pnpmPin = "pnpm@11.0.8"

	// pnpmDualPMThreshold is the first AppKit template version that supports dual package manager
	// (pnpm and npm). Template versions below this threshold only support npm.
	pnpmDualPMThreshold = "0.82.0"
)

// Manager represents a package manager with its properties.
type Manager struct {
	Name                string   // e.g., "npm", "pnpm"
	InstallCommand      string   // e.g., "npm ci", "pnpm install --frozen-lockfile"
	InstallArgs         []string // exec args after the binary name (e.g., ["ci", "--no-audit", ...])
	LockfileNames       []string // In precedence order; npm prefers npm-shrinkwrap.json over package-lock.json.
	WorkspaceConfigName string   // pnpm-workspace.yaml for pnpm, unused for npm
	Pin                 string   // "name@version"; npm is empty until ResolvePin is called for an install.
}

// managers is the internal registry of supported package managers.
var managers = map[string]Manager{
	"pnpm": {
		Name:           "pnpm",
		InstallCommand: "pnpm install --frozen-lockfile",
		// Include dev dependencies regardless of production settings.
		// https://pnpm.io/cli/install#--prod--p
		InstallArgs:         []string{"install", "--frozen-lockfile", "--prod=false"},
		LockfileNames:       []string{"pnpm-lock.yaml"},
		WorkspaceConfigName: "pnpm-workspace.yaml",
		Pin:                 pnpmPin,
	},
	"npm": {
		Name:                "npm",
		InstallCommand:      "npm ci",
		InstallArgs:         []string{"ci", "--include=dev", "--no-audit", "--no-fund", "--prefer-offline"},
		LockfileNames:       []string{"npm-shrinkwrap.json", "package-lock.json"},
		WorkspaceConfigName: "",
	},
}

// Resolve returns the Manager descriptor for the given package manager name.
// An empty name selects the default manager (pnpm).
// Returns an error if the name is unknown.
func Resolve(name string) (Manager, error) {
	if name == "" {
		return Default(), nil
	}
	if m, ok := managers[name]; ok {
		return m, nil
	}
	// Build the list of allowed values from the managers map for a deterministic error message.
	allowed := make([]string, 0, len(managers))
	for k := range managers {
		allowed = append(allowed, k)
	}
	slices.Sort(allowed)
	return Manager{}, fmt.Errorf("unknown package manager %q (allowed: %s)", name, strings.Join(allowed, ", "))
}

// Default returns the default package manager (pnpm).
func Default() Manager {
	return managers["pnpm"]
}

// unsupportedLockfiles belong to package managers that are not supported.
var unsupportedLockfiles = []string{
	// https://classic.yarnpkg.com/lang/en/docs/yarn-lock/
	"yarn.lock",
	// https://bun.sh/docs/install/lockfile
	"bun.lock",
	"bun.lockb",
}

// Detection is the result of Detect.
type Detection struct {
	Manager Manager
	// Source is package.json when its packageManager field selected Manager, the lockfile
	// that selected it, or empty when Manager is the fallback.
	Source string
	// Ignored lists lockfiles of the supported manager that was not selected.
	Ignored []string
	// Unsupported lists lockfiles of unsupported package managers (Yarn, Bun).
	Unsupported []string
	// UnsupportedDeclaration is package.json's packageManager value when it names neither npm nor pnpm.
	UnsupportedDeclaration string
	// InvalidDeclaration reports a packageManager value that is not a string.
	InvalidDeclaration bool
}

// Detect selects the package manager of the Node.js project or template in dir.
// An npm or pnpm packageManager declaration in package.json wins. Otherwise the first
// lockfile found selects the manager, checking fallback's lockfiles first, so lockfiles
// for both managers select fallback. Without either, Detect selects fallback.
// With lockfileRequired, for callers that install from the lockfile, the declaration
// wins only when its manager's lockfile exists or no supported lockfile exists.
// Warning about ignored lockfiles and declarations is left to the caller.
func Detect(ctx context.Context, dir string, fallback Manager, lockfileRequired bool) (Detection, error) {
	d := Detection{Manager: fallback}
	readDeclaredManager(ctx, dir, &d)

	order := []Manager{fallback}
	for _, name := range []string{"pnpm", "npm"} {
		if name != fallback.Name {
			order = append(order, managers[name])
		}
	}
	type lockfile struct {
		name    string
		manager Manager
	}
	var found []lockfile
	for _, m := range order {
		for _, name := range m.LockfileNames {
			info, err := os.Stat(filepath.Join(dir, name))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return Detection{}, fmt.Errorf("failed to inspect %s: %w", name, err)
			}
			if !info.Mode().IsRegular() {
				return Detection{}, fmt.Errorf("lockfile %s must be a regular file", name)
			}
			found = append(found, lockfile{name: name, manager: m})
		}
	}

	if lockfileRequired && d.Source != "" && len(found) > 0 &&
		!slices.ContainsFunc(found, func(l lockfile) bool { return l.manager.Name == d.Manager.Name }) {
		d.Manager, d.Source = fallback, ""
	}
	for _, l := range found {
		if d.Source == "" {
			d.Manager, d.Source = l.manager, l.name
		}
		if l.manager.Name != d.Manager.Name {
			d.Ignored = append(d.Ignored, l.name)
		}
	}

	// These are only reported, so an entry that cannot be inspected still counts.
	for _, name := range unsupportedLockfiles {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			d.Unsupported = append(d.Unsupported, name)
		}
	}
	return d, nil
}

// readDeclaredManager selects the manager from package.json's packageManager field when
// it names npm or pnpm, and records an unsupported or invalid value in d.
func readDeclaredManager(ctx context.Context, dir string, d *Detection) {
	fields, err := packagejson.Read(dir)
	if err != nil {
		// Leave manifest diagnostics to the package manager instead of failing detection.
		log.Debugf(ctx, "cannot read package manager metadata: %v", err)
		return
	}
	value, ok := fields["packageManager"]
	if !ok {
		return
	}
	var declaration string
	if err := json.Unmarshal(value, &declaration); err != nil {
		d.InvalidDeclaration = true
		return
	}
	if declaration == "" {
		return
	}

	// Only select the tool; its version policy remains native:
	// https://nodejs.org/api/packages.html#packagemanager.
	name, _, _ := strings.Cut(declaration, "@")
	m, ok := managers[name]
	if !ok {
		d.UnsupportedDeclaration = declaration
		return
	}
	d.Manager, d.Source = m, packagejson.FileName
}

// IsNodeTemplate reports whether the template contains a Node.js package manifest.
func IsNodeTemplate(dir string) (bool, error) {
	for _, name := range []string{"package.json", "package.json.tmpl"} {
		if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return false, fmt.Errorf("check %s: %w", name, err)
		}
		return true, nil
	}
	return false, nil
}

// ValidateExecutable checks that the selected package manager is available.
func (m Manager) ValidateExecutable() error {
	if _, err := exec.LookPath(m.Name); err != nil {
		if m.Name == "pnpm" {
			// https://pnpm.io/installation
			return fmt.Errorf("pnpm is unavailable; use databricks apps init --package-manager npm, install pnpm with corepack enable pnpm or npx get-pnpm, or use databricks apps init --skip-install: %w", err)
		}
		return fmt.Errorf("%s is unavailable; install it and retry, or use databricks apps init --skip-install to scaffold without running setup: %w", m.Name, err)
	}
	return nil
}

// ResolvePin records the installed npm version for Node.js templates.
// Call only when installing; scaffolding with --skip-install must not require npm.
func (m Manager) ResolvePin(ctx context.Context, templateDir string) (Manager, error) {
	if m.Name != "npm" {
		return m, nil
	}
	isNode, err := IsNodeTemplate(templateDir)
	if err != nil || !isNode {
		return m, err
	}

	cmd := exec.CommandContext(ctx, m.Name, "--version")
	// Ignore inherited template/project pins when selecting the installed npm.
	// https://github.com/nodejs/corepack#environment-variables
	cmd.Env = append(os.Environ(), "COREPACK_ENABLE_PROJECT_SPEC=0")
	output, err := cmd.Output()
	if err != nil {
		return m, fmt.Errorf("detect npm version; ensure npm is installed and working, or use --skip-install: %w", err)
	}
	version := strings.TrimSpace(string(output))
	if !semver.IsValid("v" + version) {
		return m, fmt.Errorf("npm --version returned invalid version %q; ensure npm is working, or use --skip-install", version)
	}
	m.Pin = "npm@" + version
	return m, nil
}

// EffectiveManager applies version-based constraints to determine the actual package manager to use.
// For pnpm requests against template versions below the dual-PM support threshold, it downgrades to npm.
// For npm requests, no downgrade occurs (npm is always supported).
// Returns the effective Manager and a downgraded bool (true only when a pnpm request becomes npm).
// Non-concrete versions (main, latest, empty, or branch names) are treated as >= threshold (no downgrade).
func EffectiveManager(selected Manager, resolvedVersion string) (Manager, bool) {
	// If the selected manager is already npm, no downgrade possible.
	if selected.Name != "pnpm" {
		return selected, false
	}

	// Extract the semantic version from template-v prefix if present.
	version := resolvedVersion
	const prefix = "template-v"
	version = strings.TrimPrefix(version, prefix)
	if !strings.HasPrefix(version, "v") {
		version = "v" + version
	}

	// Non-concrete versions (main, latest, empty, or branch names) are treated as supporting dual-PM.
	// Only concrete semantic versions are subject to the threshold check.
	if !semver.IsValid(version) {
		return selected, false
	}

	// Compare the version against the threshold.
	// If version < threshold, downgrade to npm; otherwise honor the selection.
	threshold := "v" + pnpmDualPMThreshold
	if semver.Compare(version, threshold) < 0 {
		return managers["npm"], true
	}

	return selected, false
}

// FindLockfile returns the lockfile used by the manager, or an empty name if none exists.
// npm's precedence is documented at https://docs.npmjs.com/cli/configuring-npm/npm-shrinkwrap-json.
func (m Manager) FindLockfile(dir string) (string, error) {
	for _, name := range m.LockfileNames {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return name, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("check %s: %w", name, err)
		}
	}
	return "", nil
}

// ValidateTemplate rejects templates with a lockfile only for another supported manager.
// Templates without lockfiles can still be scaffolded with --skip-install.
func (m Manager) ValidateTemplate(dir string, skipInstall bool) error {
	name, err := m.FindLockfile(dir)
	if err != nil || name != "" {
		return err
	}
	for _, other := range managers {
		if other.Name == m.Name {
			continue
		}
		name, err := other.FindLockfile(dir)
		if err != nil {
			return err
		}
		if name != "" {
			lockfiles := strings.Join(m.LockfileNames, " or ")
			return fmt.Errorf("template has %s but no %s required by %q; use --package-manager %s or add %s to the template", name, lockfiles, m.InstallCommand, other.Name, lockfiles)
		}
	}
	if skipInstall {
		return nil
	}
	isNode, err := IsNodeTemplate(dir)
	if err != nil {
		return err
	}
	if isNode {
		lockfiles := strings.Join(m.LockfileNames, " or ")
		return fmt.Errorf("template has no %s required by %q; add %s to the template or use --skip-install to scaffold without installing dependencies", lockfiles, m.InstallCommand, lockfiles)
	}
	return nil
}

// Prune removes non-selected package manager artifacts from the given directory.
// It builds the universe of all PM-specific artifacts from the capability map,
// then removes all artifacts not belonging to the selected manager.
// The operation is idempotent: no error is returned if a target artifact is absent.
func (m Manager) Prune(dir string) error {
	// Build the universe: all PM-specific artifacts across all managers.
	universe := make(map[string]bool)
	for _, mgr := range managers {
		for _, name := range mgr.LockfileNames {
			universe[name] = true
		}
		if mgr.WorkspaceConfigName != "" {
			universe[mgr.WorkspaceConfigName] = true
		}
	}

	// For the selected manager, identify which files to keep.
	keep := make(map[string]bool)
	for _, name := range m.LockfileNames {
		keep[name] = true
	}
	if m.WorkspaceConfigName != "" {
		keep[m.WorkspaceConfigName] = true
	}

	// Remove all artifacts in the universe that are not in the keep set.
	for artifact := range universe {
		if !keep[artifact] {
			path := filepath.Join(dir, artifact)
			// Ignore not-exist errors for idempotency.
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("failed to remove %s: %w", artifact, err)
			}
		}
	}

	return nil
}

// Rewrite mutates a decoded package.json (map[string]any) with package-manager-specific
// transformations: updates "packageManager" and normalizes scripts. It preserves
// matching pnpm pins; npm uses the installed version when available.
// Script invocations, including those in command chains, use explicit "run" form.
// Native package-manager operations and non-string script values are preserved.
// Rewrite modifies the map in place and returns it for convenience.
func Rewrite(pkg map[string]any, m Manager) map[string]any {
	pin, _ := pkg["packageManager"].(string)
	if m.Name == "pnpm" && strings.HasPrefix(pin, "pnpm@") {
		// Templates may require a different pnpm version or an integrity suffix.
		m.Pin = pin
	}
	if m.Pin != "" {
		pkg["packageManager"] = m.Pin
	} else if !strings.HasPrefix(pin, m.Name+"@") {
		delete(pkg, "packageManager")
	}

	// Normalize script invocations without changing native package-manager operations.
	scripts, ok := pkg["scripts"].(map[string]any)
	if !ok {
		// No scripts or not a map — nothing to normalize.
		return pkg
	}

	for key, val := range scripts {
		scriptStr, ok := val.(string)
		if !ok {
			// Skip non-string script values (they may be arrays or objects in some esoteric setups).
			continue
		}

		scripts[key] = rewriteScript(scriptStr, m, scripts)
	}

	return pkg
}
