package aircmd

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/log"
)

// The Standard environment dropped PyTorch in this version.
const firstStandardVersionWithoutTorch = 5

// missingTorchWarning returns a warning when the code_source imports torch but
// the environment can't provide it, or "" when it can or the check doesn't apply.
// A run like that fails only after it waits for a GPU and then retries, so
// catching it locally saves the whole queue-and-retry cycle.
func missingTorchWarning(ctx context.Context, cfg *runConfig, configPath string) string {
	if env := cfg.Environment; env != nil {
		if env.UnityCatalogImage != "" {
			return ""
		}
		if slices.ContainsFunc(env.Dependencies.list, mayProvideTorch) {
			return ""
		}
	}
	// Resolve the version the way submission does, so a DATABRICKS_DL_RUNTIME_IMAGE
	// override is honored when environment.version is unset.
	cfgVersion, _ := cfg.runtimeVersion()
	version := strings.ToLower(dlRuntimeImage(ctx, cfgVersion))
	if strings.HasPrefix(version, databricksAIPrefix) {
		return ""
	}
	if major, err := strconv.Atoi(version); err != nil || major < firstStandardVersionWithoutTorch {
		return ""
	}

	repoPath, plan, ok := resolveCodeSource(ctx, cfg, configPath)
	if !ok {
		return ""
	}
	file, err := findPyFileMatchingAll(ctx, repoPath, plan, torchImportPattern)
	if err != nil {
		log.Debugf(ctx, "air: skipping torch import check: %v", err)
		return ""
	}
	if file == "" {
		return ""
	}
	return fmt.Sprintf("Warning: %s imports torch, but Standard environment %s does not include PyTorch and no direct torch dependency is declared. Add torch to environment.dependencies or use %s%s unless another dependency installs torch.",
		file, version, databricksAIPrefix, version)
}

// mayProvideTorch reports whether an environment.dependencies entry could install
// PyTorch: torch itself, or a requirements file or editable package that the
// check can't see into. Options that only configure package lookup, such as
// --extra-index-url, install nothing.
func mayProvideTorch(dep string) bool {
	dep = strings.TrimSpace(dep)
	if !strings.HasPrefix(dep, "-") {
		return strings.HasPrefix(strings.ToLower(dep), "torch")
	}
	opt := strings.Fields(dep)[0]
	// Short options may be glued to their value, as in -rrequirements.txt.
	if strings.HasPrefix(opt, "-r") || strings.HasPrefix(opt, "-e") {
		return true
	}
	opt, _, _ = strings.Cut(opt, "=")
	return opt == "--requirement" || opt == "--editable"
}

// torchImportPattern matches a top-level import of torch.
const torchImportPattern = `^[[:space:]]*(import[[:space:]]+torch|from[[:space:]]+torch)([^[:alnum:]_]|$)`
