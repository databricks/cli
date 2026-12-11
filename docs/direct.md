## Status

Status: Generally Available (GA). The direct engine is the only deployment engine since Databricks CLI v1.20.0; existing Terraform deployments are migrated to it automatically.
Known issues: https://github.com/databricks/cli/issues?q=state%3Aopen%20label%3ADABs

## Reporting bugs

Click "new issue" on [https://github.com/databricks/cli/issues](https://github.com/databricks/cli/issues) and select "Bug report for Declarative Automation Bundles".

Please ensure you are on the latest version of CLI when reporting an issue.

## Background

Declarative Automation Bundles were originally implemented on top of databricks-terraform-provider.
Version 0.279.0 added a second deployment engine, "direct", which does not make use of Terraform.
It was designed as a drop-in replacement, and since v1.20.0 it is the only engine: the Terraform engine was removed
(see https://github.com/databricks/cli/issues/6765).

## Advantages

The new engine implements resources CRUD directly on top of SDK Go and provides the following benefits over the original one:

* Self-contained binary that does not require downloading Terraform and terraform-provider-databricks before deployment.
  * Avoid issues with firewalls/proxies/custom provider registries.
* Faster deployment.
* Simplified development of new resources, implement CRUD directly in CLI repo, no need to coordinate with terraform provider release.
* New features:
  - Detailed plan with explanation why a given action is taken in `databricks bundle plan -o json > plan.json`.
  - Ability to deploy previously generated plan with `databricks bundle deploy --plan plan.json`.

## Disadvantages

There are known issues, see https://github.com/databricks/cli/issues?q=state%3Aopen%20label%3ADABs

## Usage

### Migrating the existing deployment

The direct engine uses its own state file, also JSON, but with a different schema from terraform state file.
When a bundle still has Terraform state (`.databricks/bundle/<target>/terraform/terraform.tfstate` or its copy in the workspace), the CLI converts it to direct state in memory before running the command. Commands that only read state (e.g. `bundle plan`, `bundle summary`) work on the converted state without writing it. `bundle deploy` and `bundle destroy` commit the migration: the direct state is written locally and to the workspace, and the Terraform state is retired: the workspace copy is backed up and the local `terraform.tfstate` is renamed to `terraform.tfstate.backup`. `bundle destroy` removes all local state for the target, including that backup.

If the automatic migration fails, the command fails with an error; please report it to dabs-feedback@databricks.com. To keep deploying with Terraform in the meantime, use Databricks CLI v1.19.x, the last version that ships the Terraform engine.

#### Manual migration via "bundle deployment migrate" command

Migrating via this command is still possible, but no longer necessary. The command writes local state only and does not push it to the workspace.

The full sequence of operations:

1. Migrate state file locally: `databricks bundle deployment migrate -t my_target`
2. Verify that migration was successful: bundle plan should work and should not show any changes to be planned: `databricks bundle plan -t my_target`
3. If not satisfied with the result, remove new state file and restore terraform state file from the backup:
```
mv .databricks/bundle/my_target/terraform/terraform.tfstate.backup .databricks/bundle/my_target/terraform/terraform.tfstate
rm .databricks/bundle/my_target/resources.json
```
4. If satisfied with the result, do a deployment to synchronize the state file to the workspace: `databricks bundle deploy -t my_target`

### Using on new bundles

New bundles use the direct engine, so no configuration is needed. The migrate command does not apply here; it is only for bundles previously deployed with Terraform.

Setting `bundle.engine` (or `targets.*.engine`) or `DATABRICKS_BUNDLE_ENGINE` to "terraform" is an error. To keep using Terraform, use Databricks CLI v1.19.x.

### Deploying all but selected resources

Use `databricks bundle deploy --exclude genie_spaces.my_space` to deploy the other resources first, then `databricks bundle deploy --select genie_spaces.my_space` when its prerequisites are ready. `databricks bundle plan --exclude genie_spaces.my_space` previews the first stage. You can save that filtered plan with `-o json > plan.json` and apply it with `databricks bundle deploy --plan plan.json`.

Both selectors accept a unique resource name, a qualified `type.name`, or a pattern such as `jobs.*`, and can be repeated or comma-separated. Unknown names, unmatched patterns, or ambiguous bare names fail. Excluding a resource also excludes its grants and permissions. If a resource kept in the plan depends on an excluded resource, the command fails with both names, even when the retained resource is unchanged. A retained action also fails if it would change a value still referenced by an excluded deployed resource, based on the recorded state dependencies. A stable ID reference permits an in-place update; a reference to a changing name does not. Recreating an immutable bundle snapshot keeps its old path available, so excluded jobs can keep using it while other jobs and bundle metadata move to the new snapshot, as with `--select`. While immutable sync remains enabled, excluding all snapshot consumers leaves snapshot state and metadata on the deployed version. Ordering-only `lifecycle.depends_on` entries do not retain a prerequisite's ID when their dependent resource is excluded. `--exclude` cannot be combined with `--select` or passed when applying a saved `--plan`.

Dependency expressions are recorded even when their resolved resource values are unchanged. For older state that lacks these edges, run a normal deploy with the references intact before using `--exclude`. References already removed from the configuration cannot be recovered from that state.

For mutable fields reached through numeric list indices, any change under the outermost containing list requires deploying the consumer together with its prerequisite. Terraform-style field names follow the same rules as bundle field names. Updates that only refresh deployment state do not invalidate references.

## Differences from terraform

### Diff calculation

Unlike Terraform which maintains a single "resource state" (a mix of local configuration and remote state), the new engine keeps these separate and only records local configuration in its state file.

The diff calculation is done in 2 steps:

* Step 1: local changes: local config is compared to the snapshot of config used for the most recent deployment. The remote state plays no role there.
* Step 2: remote changes: remote state is compared to the snapshot of config used for the most recent deployment.

The consequences of this are:

* Changes in databricks.yml resource configuration are never ignored and will always trigger an update.
* Resource fields behaving "inconsistently" and not handled by the implementation do not trigger ["Provider produced inconsistent result after apply"](https://github.com/databricks/terraform-provider-databricks/issues?q=is%3Aissue%20%22Provider%20produced%20inconsistent%20result%20after%20apply%22) error. Such resources will be deployed successfully by direct engine. This can result in a drift: the deployed resources will be marked as "to be updated" during the next plan/deploy.

### $resources references lookup

Note, the most common use of $resources is resolving ID ($resources.jobs.foo.id) which behaves identically between terraform and direct engine. The differences can happen in other fields.

The resolution of $resources references in direct engine (e.g. $resources.pipelines.foo.name) is performed in two steps:

1. References pointing to fields that are present in the config ("local") are resolved during the plan phase to the value provided in the local config.
2. References that are not present in the config, are resolved from remote state, that is state fetched via appropriate GET request for a given resource.

The schema that is used for $resource resolution is available in [acceptance/bundle/refschema/output](https://github.com/databricks/cli/blob/main/acceptance/bundle/refschema/output). The fields marked as "ALL" and "STATE" can be used for local resolution. The fields marked as "ALL" or "REMOTE" can be used for remote resolution.
