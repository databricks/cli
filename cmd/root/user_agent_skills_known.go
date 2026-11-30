package root

import (
	"context"
	"slices"
	"sync"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
)

// knownSkills lists every skill name Databricks has published, current and
// retired. Only these names are reported in skill/<name> user agent pairs.
//
// The skills-invoked value comes from whatever agent runs the CLI, and agents
// pass all the skills they loaded, not only Databricks ones. A third-party or
// customer-written skill name can identify a customer or describe their
// internal work, so it must never leave the machine. A prefix check is not
// enough: customers name their own skills "databricks-<something>" too.
//
// Sources:
//   - https://github.com/databricks/databricks-agent-skills: every SKILL.md
//     directory name across the repository's history, including skills that were
//     renamed (databricks -> databricks-core, databricks-bundles -> databricks-dabs)
//     or retired, so older installs keep reporting.
//   - The databricks-quickstart skill printed by `databricks quickstart --skill`.
//
// A skill that is not listed here is still reported when it is in the skills
// release bundled with the binary (see isKnownSkill). That only works once the
// release build fills the bundled snapshot
// (https://github.com/databricks/cli/pull/8075). Until then the snapshot is
// empty, so add every new skill here. Retired and renamed names must always
// stay, because no current release lists them. It is a slice, not a map, so it
// costs nothing at startup.
var knownSkills = []string{
	"data-app-design",
	"databricks",
	"databricks-agent-bricks",
	"databricks-ai-functions",
	"databricks-ai-runtime",
	"databricks-aibi-dashboards",
	"databricks-app-design",
	"databricks-apps",
	"databricks-apps-python",
	"databricks-bundles",
	"databricks-cli",
	"databricks-cli-auth",
	"databricks-cli-install",
	"databricks-config",
	"databricks-core",
	"databricks-dabs",
	"databricks-data-discovery",
	"databricks-dbsql",
	"databricks-docs",
	"databricks-execution-compute",
	"databricks-genie",
	"databricks-genie-agents",
	"databricks-iceberg",
	"databricks-jobs",
	"databricks-lakebase",
	"databricks-lakebase-autoscale",
	"databricks-lakebase-provisioned",
	"databricks-lakeflow-connect",
	"databricks-lakeflow-connect-saas",
	"databricks-lakehouse-mcp",
	"databricks-metric-view-advisor",
	"databricks-metric-views",
	"databricks-ml-training",
	"databricks-mlflow-evaluation",
	"databricks-mlflow-tracing",
	"databricks-model-serving",
	"databricks-pipelines",
	"databricks-python-sdk",
	"databricks-quickstart",
	"databricks-sandbox",
	"databricks-serverless",
	"databricks-serverless-migration",
	"databricks-serverless-migration-api",
	"databricks-setup-local",
	"databricks-spark-declarative-pipelines",
	"databricks-spark-structured-streaming",
	"databricks-synthetic-data-gen",
	"databricks-unity-catalog",
	"databricks-unity-gateway",
	"databricks-unstructured-pdf-generation",
	"databricks-vector-search",
	"databricks-zerobus-ingest",
	"lakeflow-unstructured",
	"spark-python-data-source",
}

// releasedSkillNames reads the released skill names once per process. It is
// only called for a name that misses knownSkills, so commands whose skills are
// all listed never read the release. A variable so tests can swap the loader.
var releasedSkillNames = sync.OnceValues(loadBundledSkillNames)

// loadBundledSkillNames returns the skill names in the skills release compiled
// into the binary. It reads only a source that can't name a customer's own
// skill and needs no network call: the bundled snapshot, not
// DATABRICKS_SKILLS_DIR or GitHub. An empty snapshot returns an error.
func loadBundledSkillNames() ([]string, error) {
	// The result is shared by every caller in the process, so it does not take
	// one caller's context. Reading the embedded snapshot does no I/O that a
	// context could cancel.
	catalog, err := skills.NewBundledSource().Catalog(context.Background()) //nolint:gocritic // see above
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(catalog.Skills))
	for _, s := range catalog.Skills {
		names = append(names, s.Name)
	}
	return names, nil
}

// isKnownSkill reports whether name is in knownSkills or in the skills release
// bundled with the binary.
func isKnownSkill(ctx context.Context, name string) bool {
	if slices.Contains(knownSkills, name) {
		return true
	}
	names, err := releasedSkillNames()
	if err != nil {
		log.Debugf(ctx, "no released skills catalog for skill telemetry: %v", err)
		return false
	}
	return slices.Contains(names, name)
}
