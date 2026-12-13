## Status

Status: Experimental. The behavior described here can change or be removed in any release.

## What it is

With the environment variable `DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE` set, the CLI runs against a fake workspace built into the CLI instead of a real one. The CLI itself sends no request to a workspace or account and needs no credential. Programs it starts, such as bundle scripts and builds, keep their network access (see [Child processes](#child-processes)). What a command creates in the fake, such as the jobs of a `bundle deploy`, is kept on disk, so the next command sees it.

This lets you, or a coding agent, run `bundle validate`, `bundle plan`, `bundle deploy` and inspect the result with commands such as `databricks jobs get`, without access to a workspace.

## What it is not

The fake answers the workspace APIs the way the CLI's own tests need them answered. It is not a copy of a real workspace:

* It does not run anything: a job run, a pipeline update or an app does not execute your code.
* It does not apply all the defaults, validations and permission checks of a real workspace. A deploy that works against the fake can fail against a real workspace.
* An API it does not model fails with an error such as `the built-in fake workspace does not model GET /api/2.0/...`.

## Turning it on

```
export DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE=
databricks bundle deploy
```

* Unset: off. The CLI behaves as it does without this feature.
* Set to an empty value or to `internal`: the fake built into the CLI.
* Set to any other value: the name of a profile in `~/.databrickscfg` whose `host` is a fake workspace server that runs on this machine, such as `http://127.0.0.1:8080`. Only loopback addresses are accepted. Requests still name the workspace being stood in for as their host, so the server has to answer for that host. The only credential it ever receives is a dummy token.

A command that uses the fake prints one line on stderr, for example:

```
Using fake workspace "internal" in place of https://my-workspace.cloud.databricks.com
```

## Which workspace the fake stands in for

The CLI works out which workspace a command targets exactly as it does normally: from `--profile`, the target's `workspace.host` and `workspace.profile`, and the `DATABRICKS_*` environment variables, with the same checks. The fake then stands in for that host. Output shows that host, but no request goes to it.

If nothing names a host, the fake stands in for `https://fake-workspace.test`.

No credential is needed or used. Finding the host can read a profile, but any token or secret found on the way is dropped before a client is built, and none is sent anywhere. A profile with only a `host` line is enough.

## Where the fake keeps its state

Each workspace host has its own fake, kept in a directory under the bundle root:

```
.databricks/fake-workspace/<name>/<host>/
```

`<name>` is `internal` for the built-in fake. Outside a bundle, the directory is under the bundle root above the working directory, or under the working directory if there is none. Inside it, `world/` holds what the fake workspace contains and `bundle/<target>/` holds the bundle's local deployment state for this fake.

The real local state in `.databricks/bundle/<target>/` is never written in this mode, and the normal mode never reads the fake's state. If the CLI's config file lies inside the bundle's sync root, file sync does not upload it in this mode.

To start over with an empty fake, delete its directory:

```
rm -r .databricks/fake-workspace
```

Deleting `.databricks` deletes the fake as well. This is unlike a real workspace, whose resources are still there after the local state is removed.

Only one command at a time can use a fake. A second command waits up to 10 seconds and then fails with a message that another command is using it.

## Commands

These commands work against the fake:

* `bundle` and `pipelines` commands. `bundle open` and `pipelines open` print the URL instead of opening a browser: it is on the host the fake is used in place of, which need not exist.
* The workspace API commands, such as `databricks jobs get`, `databricks current-user me` and `databricks workspace list`.
* `fs`.
* `api`, for workspace-level calls. Account-level calls, `--account`, and a path that names a host refuse.
* `version`, `completion` and `help`.

Every other command refuses, with an error that names the command and the variable:

```
Error: "databricks auth login" is not available in fake workspace mode (DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE is set)
```

Among them: `account` commands, `auth`, `configure`, `sync`, `labs`, `ssh`, `psql`, the local development commands of `apps` (such as `apps init`, `apps logs`, `apps run-local`), `genie ask`, `version --check`, `bundle init` with the `app-appkit` template, and shell completion of command arguments.

The CLI also sends no telemetry and does not install or recommend AI tools in this mode.

## Child processes

Bundle scripts, artifact builds, the bundle's Python code and the project validation of `apps deploy` run as usual and keep their network access, so that builds can download dependencies. Their environment is changed so that they cannot reach a real workspace with a credential the CLI was started with:

* `DATABRICKS_HOST` is `https://fake-workspace.test`, `DATABRICKS_TOKEN` is a dummy token and `DATABRICKS_AUTH_TYPE` is `pat`.
* Every other `DATABRICKS_*` variable that selects or authenticates a workspace is empty.
* `DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE` and `DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE_HOST` are passed on, and, when the fake answers as a service principal, `DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE_PRINCIPAL` with its application ID, so that a `databricks` command started by the child would use the same fake as the same identity. It cannot do so while the command that started it is still running, because only one command at a time can use a fake.
* Variables that are not specific to Databricks, such as `ARM_*` or `GOOGLE_CREDENTIALS`, and `DATABRICKS_CONFIG_FILE` are left as they are.

A template that `bundle init` fetches with `git` is fetched over the network as usual, without Databricks credentials.

## Plan files

A plan written with `bundle plan -o json` in this mode records the fake and the host it stood in for. `bundle deploy --plan` refuses such a plan outside this mode, and in this mode refuses a plan made outside it or for another fake or host.

## Starting from a real deployment

This applies to the built-in fake only.

If the checkout holds the local state of a real deployment of a target (`.databricks/bundle/<target>/resources.json`), the first command in this mode that loads the bundle for that target, `bundle validate` included, seeds the fake from it. The fake then holds the resources of the real deployment, so that `bundle plan` shows what a change would do to it. This happens once per fake and target, and only if the fake has no deployment of its own for that target.

Seeding reads only that local state directory. It reads no remote state, makes no request and never writes the real directory. Each resource is created in the fake in dependency order; the fake gives it IDs of its own. The user name the fake answers with is taken from the paths in the state, so that paths and development mode names match the real deployment.

The command that seeds prints a line on stderr, such as:

```
Seeded fake workspace "internal" from the local state of target "dev": 4 resources
```

It adds, where it applies, which resources could not be created (`plan` shows them as new), that the state does not record its host and which host was assumed, or that no user name was found in the state, so that paths and development mode names show as changed.

The fake is not seeded, with a line `Not seeding fake workspace "internal" from target "<target>": <reason>`, if the state belongs to another host, the target uses deployment history, the real state has an unfinished write, or the state is empty. Without a real local state, the fake starts empty.

The fake is not seeded again when the real deployment changes. A command then prints that the real deployment changed since the fake was seeded and which directory to delete. To seed again, delete the fake's directory. Seeding cannot be turned off.

A secret always plans an update of its value, because the state does not hold it.

## Objects the bundle refers to

This applies to the built-in fake only.

An empty fake has no warehouses, clusters or service principals. When the CLI looks up an object that the bundle does not define and the fake does not have, the fake creates a minimal one and says so, once per command, the same each time:

```
Assuming warehouse "Shared Unity Catalog Serverless" exists in the fake workspace
```

This happens for `lookup` variables of every kind (alert, cluster, cluster policy, dashboard, instance pool, job, metastore, notification destination, pipeline, query, service principal, usage policy and warehouse) and for a `workspace.artifact_path` in a volume the bundle does not define. The object is kept, so later commands resolve the name to the same ID. A misspelled name is accepted too, which is why the line is printed every time.

Objects referred to by ID, such as an `existing_cluster_id` or a `warehouse_id`, and principals in permissions and grants, are accepted without a check and without a line.

## The fake's user

The fake answers as:

1. the user found in a real deployment's local state, if the fake was seeded from one;
2. otherwise, if the configuration the command resolves names a service principal, that service principal, with its application ID as the user name, for that command only;
3. otherwise the built-in test user `tester@databricks.com`.

A configuration names a service principal when, without `auth_type`, it has a client ID and a client secret and no token or basic credentials (OAuth M2M). With `auth_type` set, it does for `oauth-m2m`, for `azure-client-secret` and `azure-msi` on an Azure host, and for the OIDC kinds when a client ID is set. The secret is only checked for presence and is never used.

This matters because some checks differ by identity. For example, a `mode: production` target without `workspace.root_path` is an error for a user and a recommendation for a service principal.

A service principal's display name is not known without the network, so development mode names use the application ID. On a CI runner that authenticates as a service principal through GitHub OIDC, an Azure client secret or a managed identity, without `auth_type` set, the fake answers as the test user; set `auth_type` to get the service principal's behavior. A Google service account is always taken for a user.

## Known limitations

* The fake models the APIs that bundle deployments use; other APIs fail with a "does not model" error.
* The fake has one user, and one workspace per host: two workspaces on the same host share one fake.
* A job run or pipeline update starts but does not execute anything.
* Interrupting a command, for example with Ctrl-C, loses what that command changed in the fake.
* A `databricks` command that a bundle script starts while the bundle command runs cannot use the fake.
* A `preinit` script runs before the bundle's host is known, so a `databricks` command it starts would use a fake for `https://fake-workspace.test`, not the bundle's.
* Build outputs in the source tree, such as `dist/` and `build/`, are shared with the normal mode.
* `bundle generate` writes configuration for objects that exist only in the fake.
* The checks that keep a command off the network are best effort. Child processes keep their network access.
* Commands are refused by default; a command that is not listed above refuses even when it would make no request.
