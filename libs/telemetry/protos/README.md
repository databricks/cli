The types in this package are equivalent to the lumberjack protos defined in Universe.
You can find all lumberjack protos for the Databricks CLI in the `proto/logs/frontend/databricks_cli` directory.

`databricks air run` logs one `air_run_event` per submission: requested compute,
which config options were set, the outcome and latency, and how long packaging and
uploading the code snapshot took. It never includes code, paths, names, parameters,
or image references. Set `DATABRICKS_CLI_DISABLE_TELEMETRY=1` to opt out.

The CLI logs an `aitools_hint_event` for each install-hint line it prints for a coding agent
(Claude Code's native `<claude-code-hint>` line and its text line are one event each; another
agent's text line is one event) and for the `apps init` skills tip or install prompt. The install
hint is never printed on hint-exempt commands (`hintExemptCommands` in
`libs/aitools/agents/hint.go`: aitools, `auth`, one-shot lookups, help, completion) or in CLI
processes the CLI started itself. It carries only the kind of hint (`hint_kind`); the command it was
shown on is the entry's `execution_context.command`. The event uploads at exit only when the command
resolved auth. The text line prints at most once per hour per agent session (or per agent on the
machine, for agents without a session id). Claude Code's native line prints at most once per 10
minutes per session, but its event is logged at most once per text-line print: only for the first
native line printed since the text line last printed. So when the command that printed a line
resolves no auth (e.g. `databricks bundle schema`), no event for that line is uploaded until the
text line prints again, even though the agent saw the hint.

`databricks feedback` sends one `fast_feedback_log` entry, the event the in-product feedback widget
records, instead of a `databricks_cli_log`. This command explicitly submits feedback, so it uploads
immediately in a single attempt even when `DATABRICKS_CLI_DISABLE_TELEMETRY` is set. AI agents can
submit directly without user confirmation. A successful submission prints a receipt. Agent and
run context ride in the entry's `user_agent`.

`databricks aitools` install, update, list, version and uninstall log an `aitools_command_event`
funnel per run: STARTED, one STEP_COMPLETED per install step reached (install only), and FINISHED
with the outcome and error category. The CLI sets no calling-agent field on it: the upload's
User-Agent carries the agent (`agent/<name>`), its Databricks tooling (`aitools-agent/...`) and the
`cmd-exec-id` that every event of the run shares. It uploads at exit only when the command resolved
auth. `list` and `version` upload only if auth has already resolved when they finish; they never
wait for it. Neither does a run of `install`, `update` or `uninstall` that ends before its plan or
confirmation step (a flag error, a canceled prompt, no agent detected, a `--path` dump), nor an
`update` or `uninstall` that finds nothing installed. A run that does not wait still uploads,
within the upload timeout, when auth has already resolved.

At most once a day, or on the first run of a new CLI version, the CLI can install or update
Databricks AI tools for the coding agents on the machine (see `databricks aitools auto-install --help`).
It logs an `aitools_auto_install_event` with the outcome (`INSTALLED`, `UP_TO_DATE`, `KEPT`,
`SKIPPED_CI`, `SKIPPED_OPTOUT`, `SKIPPED_HOLDOUT`, `SKIPPED_NO_AGENTS`, `FAILED`, `RETRIES_EXHAUSTED`),
the machine's holdout arm and, for a failure, its error category: at most once per day and machine (or
on a CLI upgrade), plus once per retry of a failed attempt; terminal CI and opt-out skips are settled
once per CLI version. `DECLINED` and `UNANSWERED` are no longer sent: auto-install no longer asks.
Nothing is logged within the daily cooldown of a settled run, on Databricks Runtime, or while the
feature is turned off remotely (the CI and opt-out checks come first and are logged either way). A run
on a machine whose user has not agreed to auto-install logs nothing and leaves the version to a later
run. An install with no tools installed yet also logs an `aitools_install_event` with `trigger`
`AUTO_FIRST_RUN`; installs by `databricks aitools install` leave `trigger` unset. The holdout arm comes
from a random machine id kept in `~/.databricks/aitools/auto-install.json`; the id itself is never sent.
Like the other aitools events, these upload at exit only when the command resolved auth, or after the
`auth login` question (see below).

Auto-install runs only on a machine whose user agreed to it. The CLI logs an `aitools_consent_event`
whenever it puts that question to the user or stores a different answer, with the `occasion`
(`AUTH_LOGIN_QUESTION`, `APPS_INIT_QUESTION`, `INSTALL` for a global `databricks aitools install`
that set an agent up, `AUTO_INSTALL_ENABLE`, `AUTO_INSTALL_DISABLE`, `UNINSTALL` for a global
`databricks aitools uninstall` that removed something, `EXISTING_INSTALL` for a global installation
that the CLI made, found on a machine whose user never answered), the `answer` (`CONSENTED`,
`OPTED_OUT` or `UNANSWERED`) and the consent stored before (`previous`: `UNKNOWN`, `CONSENTED`,
`OPTED_OUT`). The two questions log it whatever the answer. At the `auth login` question, which
defaults to yes, `UNANSWERED` is a timeout (one minute), Ctrl+C, a closed stdin or a reply that is
neither yes nor no. The `apps init` prompt defaults to no and has no timeout: any reply but yes,
Enter included, is `OPTED_OUT`, `UNANSWERED` is only a failed read such as a closed stdin, and
Ctrl+C ends the CLI before anything is logged. A question logs the user's answer also when storing
it failed; `previous` is then `UNKNOWN` if the stored consent could not be read either (the state
was locked or unreadable). Every other occasion logs it only when it changed the stored consent, so `databricks
aitools auto-install enable` on a machine that already agreed logs nothing. A "yes" at a question, a
global install and an existing installation never replace an opt-out: a `CONSENTED` answer with
`previous` `OPTED_OUT` leaves the machine opted out. Its fields are enums only. It uploads at exit
only when the command resolved auth: `aitools install`, `uninstall` and `auto-install enable` and
`disable` resolve it in the background and wait for it up to 3 seconds from the start of the
command, then upload within the upload timeout, `apps init` resolves it before it runs, and the
existing-installation event uploads only if the command after which auto-install ran resolved auth.
`databricks auth login` resolves no auth of its own: a login that showed the question uploads its
events with the profile it just saved, as `databricks aitools mcp` uploads with the profile it
bound. That covers the event of the question and the events of the auto-install run after the login:
the install and auto-install events after a "yes", `SKIPPED_OPTOUT` after a "no". The upload never
refreshes a token. Its host metadata lookup runs while the question waits for the answer: once the
question has ended, the login waits for the lookup at most until 3 seconds after the question was
shown, then uploads within the upload timeout. After Ctrl+C it does not wait for the lookup at all,
so the `UNANSWERED` event of a Ctrl+C uploads only if the lookup has finished by then. A login that
asked nothing uploads nothing, unless its success page suggested Genie Code CLI (see below).

`databricks auth login` logs an `aitools_hint_event` with `hint_kind` `GENIE_CODE_CLI_AUTH_PAGE` each
time the page the browser shows after a successful login has the Genie Code CLI install card. The page
shows no card, and logs nothing, with `DATABRICKS_CLI_DISABLE_AGENT_FEATURES`, and only says Genie Code
CLI is ready, logging nothing either, when `genie` is on PATH. A login that saved a profile uploads the
event with that profile, within the same 3-second budget, like the events of the question above, and the
events of the auto-install run after the login upload with it. A login that saved no profile uploads
nothing.
