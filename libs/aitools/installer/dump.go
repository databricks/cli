package installer

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/skills"
)

// DumpSkillsToPath writes resolved skill files into destDir and returns the
// number of skills written. It returns ErrNoSkillsResolved, writing nothing,
// when every skill is filtered out. It is a dumb dump: no agents, no .state.json, no
// lifecycle (update/list/uninstall ignore it). It honors DATABRICKS_SKILLS_REF,
// the cli-compat version pin, --skills cherry-picks, and --experimental exactly
// as the agent install path does, since it reuses resolveSkills.
func DumpSkillsToPath(ctx context.Context, src ManifestSource, destDir string, opts InstallOptions) (int, error) {
	rel, err := skills.ResolveRelease(ctx, "", true)
	if err != nil {
		return 0, err
	}
	warnLookupFallback(ctx, rel)
	cmdio.LogString(ctx, "Using skills version "+DisplaySkillsVersion(rel.Ref))

	manifest, ref, err := FetchSkillsManifestWithFallback(ctx, src, rel.Ref, !rel.Pinned)
	if err != nil {
		return 0, err
	}

	targetSkills, err := resolveSkills(ctx, manifest.Skills, opts)
	if err != nil {
		return 0, err
	}
	if len(targetSkills) == 0 {
		return 0, ErrNoSkillsResolved
	}

	names := slices.Sorted(maps.Keys(targetSkills))
	for _, name := range names {
		meta := targetSkills[name]
		if _, err := installSkillToDir(ctx, ref, meta.RepoDir, meta.SourceName, filepath.Join(destDir, name), meta.Files); err != nil {
			return 0, err
		}
	}

	noun := "skills"
	if len(names) == 1 {
		noun = "skill"
	}
	cmdio.LogString(ctx, fmt.Sprintf("Wrote %d %s to %s", len(names), noun, filepath.ToSlash(destDir)))
	return len(names), nil
}
