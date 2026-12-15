#!/usr/bin/env python3
"""Reconcile main's current CI health with one reusable issue; default to a dry run."""

import argparse
import json
import os
import subprocess
from dataclasses import dataclass, field
from pathlib import Path

REPOSITORY = "databricks/cli"
ROOT = f"repos/{REPOSITORY}"
LABEL = "main-failure"
MARKER = "<!-- main-ci-health -->"
STATUS_MARKER = "<!-- main-ci-health-status -->"
# A single red run usually clears on the next run, so main counts as broken
# only after this many consecutive failed runs of one workflow. Time plays no
# part: a workflow that rarely runs on main (path-filtered `python build` and
# `conftest`) alerts on its third failed run, however much later that is.
FAILURE_STREAK = 3
HISTORY_READ_LIMIT = 20
# Share notification ownership with the scheduled dependency bumpers.
ASSIGNEES = Path(__file__).with_name("ci_owners.txt").read_text().strip().split(",")
# Keep these names in sync with report-main-failure.yml's completion triggers.
WORKFLOWS = {
    "push.yml": "build",
    "check.yml": "check",
    "python_push.yml": "python build",
    "changelog-preview.yml": "Changelog Preview",
    "conftest.yml": "conftest",
    "release-build.yml": "release-build",
}
PYTHON_CHECKS = {"tests", "lint", "docs"}
FAILURES = {"failure", "timed_out", "action_required", "startup_failure", "stale"}
INCONCLUSIVE = {"cancelled", "skipped", "neutral"}


def github_api(method, path, body=None):
    """Use the workflow's existing token; let API errors stop reconciliation."""
    # https://cli.github.com/manual/gh_api
    command = ["gh", "api", "--method", method, path]
    if body is not None:
        command += ["--input", "-"]
    return json.loads(subprocess.check_output(command, input=json.dumps(body) if body is not None else None, text=True))


def paginate(path, api, key=None):
    """Yield items from every page of a REST collection."""
    page = 1
    separator = "&" if "?" in path else "?"
    while True:
        response = api("GET", f"{path}{separator}per_page=100&page={page}")
        items = response[key] if key else response
        yield from items
        if len(items) < 100:
            return
        page += 1


@dataclass
class Health:
    name: str
    status: str
    run: dict | None = None
    # The newest failed attempt of each consecutively failed run, newest run first.
    failures: list = field(default_factory=list)


class HistoryLimitReached(Exception):
    """Stop a workflow's history scan without treating uncertainty as recovery."""


def python_checks_succeeded(run, api):
    """Require an executed Python check before accepting the workflow's success."""
    # The main push filter admits only relevant changes, but rollout still reads
    # older no-op runs; reruns use their original SHA and can still skip all checks.
    # https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs
    # An attempt may also rerun just one previously failed check.
    # https://docs.github.com/en/rest/actions/workflow-jobs#list-jobs-for-a-workflow-run-attempt
    jobs = paginate(f"{ROOT}/actions/runs/{run['id']}/attempts/{run['run_attempt']}/jobs", api, "jobs")
    return any(job["name"].split(" (", 1)[0] in PYTHON_CHECKS and job["conclusion"] == "success" for job in jobs)


def definitive_attempts(run, api):
    """Yield definitive attempts newest first, preserving failures across retries."""
    # A retry replaces the run's status/conclusion in list responses. Read its
    # previous attempt rather than mistaking an older run's success for recovery.
    # https://docs.github.com/en/rest/actions/workflow-runs#get-a-workflow-run-attempt
    while True:
        if run["status"] == "completed" and run["conclusion"] not in INCONCLUSIVE:
            if run["conclusion"] not in FAILURES | {"success"}:
                raise ValueError(f"Unexpected workflow conclusion: {run['conclusion']}")
            yield run
        if run["run_attempt"] == 1:
            return
        run = api("GET", f"{ROOT}/actions/runs/{run['id']}/attempts/{run['run_attempt'] - 1}")


def workflow_health(workflow, name, api):
    """Use bounded history to find main's newest definitive result and failure streak."""
    failures = []
    pending = None
    previous_id = None
    reads_left = HISTORY_READ_LIMIT

    def read_history(method, path):
        nonlocal reads_left
        # Attempts and job pages can grow too, so count API reads, not just runs.
        if reads_left == 0:
            raise HistoryLimitReached
        reads_left -= 1
        return api(method, path)

    try:
        # Expect newest run IDs first. updated_at changes on old reruns, so
        # it cannot decide which revision supersedes another.
        # https://docs.github.com/en/rest/actions/workflow-runs#list-workflow-runs-for-a-workflow
        runs = paginate(f"{ROOT}/actions/workflows/{workflow}/runs?branch=main", read_history, "workflow_runs")
        for run in runs:
            if (
                run["event"] not in {"push", "schedule"}
                or run["head_branch"] != "main"
                or run["head_repository"]["full_name"] != REPOSITORY
            ):
                continue
            if previous_id is not None and run["id"] > previous_id:
                # An inconsistent scan cannot establish a failure streak or recovery.
                print(f"{name}: out-of-order main history ({previous_id} before {run['id']}); health is unknown.")
                return Health(name, "unknown")
            previous_id = run["id"]
            if run["status"] != "completed":
                if pending is None:
                    pending = run
            for attempt in definitive_attempts(run, read_history):
                if attempt["conclusion"] == "success":
                    if workflow == "python_push.yml" and not python_checks_succeeded(attempt, read_history):
                        continue
                    if not failures:
                        return Health(name, "success", attempt)
                    return Health(name, "failure", failures[0], failures)
                # Retries share their run's ID, so a run counts once however many
                # attempts failed, and still counts while a retry is in progress.
                # A run with no definitive attempt (pending or inconclusive) yields
                # nothing above, so it neither extends nor breaks the streak: only
                # success proves recovery.
                if not failures or failures[-1]["id"] != attempt["id"]:
                    failures.append(attempt)
                if len(failures) >= FAILURE_STREAK:
                    return Health(name, "failure", failures[0], failures)
    except HistoryLimitReached:
        # Keep known failures; incomplete history must never prove recovery.
        # A streak cut short here cannot reach FAILURE_STREAK, so annotate the run.
        # https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-commands#setting-a-warning-message
        print(
            f"::warning::{name}: main history scan stopped at the limit of {HISTORY_READ_LIMIT} API reads; "
            "older runs are not counted."
        )
    if failures:
        return Health(name, "failure", failures[0], failures)
    return Health(name, "pending", pending) if pending else Health(name, "unknown")


def tracking_issue(api):
    """Reuse the oldest labeled, marked tracking issue, including after recovery."""
    issues = paginate(f"{ROOT}/issues?labels={LABEL}&state=all&sort=created&direction=asc", api)
    for issue in issues:
        # Maintainers control the label and may add a note above the marker or
        # create the tracking issue with --apply before the workflow first runs.
        if "pull_request" not in issue and MARKER in (issue["body"] or ""):
            return issue
    return None


def run_link(run):
    return f"[run {run['id']}, attempt {run['run_attempt']}]({run['html_url']}/attempts/{run['run_attempt']})"


def issue_body(health, issue, recovered):
    if issue and issue["state"] == "open":
        # Preserve the incident's first evidence when the current status changes.
        initial = issue["body"].split(STATUS_MARKER, 1)[0]
    else:
        # Maintainer notes precede the generated section and survive later incidents.
        prefix = issue["body"].split(MARKER, 1)[0] if issue else ""
        failures = "\n".join(
            f"- {h.name}: {', '.join(run_link(run) for run in h.failures)}"
            for h in health
            if len(h.failures) >= FAILURE_STREAK
        )
        initial = (
            f"{prefix}{MARKER}\n\nEach workflow below failed on {FAILURE_STREAK} consecutive main runs.\n\n"
            f"{failures}\n\n"
        )
    message = (
        "All monitored main-branch workflows have recovered."
        if recovered
        else "This issue closes automatically when all monitored workflows succeed. Further failures update this body."
    )
    lines = [
        initial + STATUS_MARKER,
        "",
        "Maintainer notes: put notes at the very top of this body or in an issue comment. "
        "Generated sections are overwritten.",
        "",
        message,
        "",
        "| Workflow | Status | Evidence | Commit |",
        "| --- | --- | --- | --- |",
    ]
    for item in health:
        if item.run:
            run = item.run
            sha = run["head_sha"]
            status = run["conclusion"] if item.status == "failure" else item.status
            lines.append(
                f"| {item.name} | {status} | {run_link(run)} | "
                f"[`{sha[:9]}`](https://github.com/{REPOSITORY}/commit/{sha}) |"
            )
        else:
            lines.append(f"| {item.name} | {item.status} | No definitive main result in the scanned history | |")
    lines += [
        "",
        "Only main pushes and scheduled runs are monitored; cross-repository integration tests are excluded.",
        "Python runs that skip every check leave health unchanged; recovery requires an executed Python check.",
        "`python build` and `conftest` run only for watched main paths. If they fail, "
        "[rerun the failed workflow](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs) "
        "after addressing the cause; recovery needs a successful rerun or a successful run from a relevant main push.",
        "",
    ]
    return "\n".join(lines)


def reconcile(api=github_api, *, apply):
    """Read the entire health snapshot before making an idempotent issue update."""
    health = [workflow_health(workflow, name, api) for workflow, name in WORKFLOWS.items()]
    issue = tracking_issue(api)
    for item in health:
        streak = f", {len(item.failures)} of {FAILURE_STREAK} consecutive failed runs" if item.failures else ""
        print(f"{item.name}: {item.status}{streak}" + (f" ({run_link(item.run)})" if item.run else ""))
    sustained = any(len(item.failures) >= FAILURE_STREAK for item in health)
    recovered = all(item.status == "success" for item in health)
    if not sustained and (issue is None or issue["state"] == "closed"):
        print("No sustained failure; no issue change.")
        return

    body = issue_body(health, issue, recovered)
    state = "closed" if recovered else "open"
    if issue and issue["body"] == body and issue["state"] == state:
        print("Tracking issue is current; no issue change.")
        return
    if not apply:
        print(f"Dry run: would {'create' if issue is None else 'update'} the tracking issue ({state}).")
        return

    if issue is None:
        # Read labels before the first write, so an API failure cannot create a
        # partially informed alert. Existing labels need no update.
        labels = list(paginate(f"{ROOT}/labels", api))
        if not any(label["name"] == LABEL for label in labels):
            api("POST", f"{ROOT}/labels", {"name": LABEL, "color": "B60205", "description": "Main-branch CI failures"})
        result = api(
            "POST",
            f"{ROOT}/issues",
            {
                "title": "Main branch CI failures",
                "body": body,
                # close-stale-issues.yml exempts this label; recovery owns closure.
                "labels": [LABEL, "No Autoclose"],
                "assignees": ASSIGNEES,
            },
        )
    else:
        payload = {"body": body, "state": state}
        if recovered:
            payload["state_reason"] = "completed"
        elif issue["state"] == "closed":
            # Use the current roster for a new incident, without reassigning
            # an open incident on every status update.
            payload["assignees"] = ASSIGNEES
        result = api("PATCH", f"{ROOT}/issues/{issue['number']}", payload)
    print(f"Tracking issue: {result['html_url']} ({state}).")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--apply", action="store_true", help="Update the tracking issue (default: read-only dry run)")
    args = parser.parse_args()
    reconcile(apply=args.apply)
    # https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-commands#adding-a-job-summary
    if "GITHUB_STEP_SUMMARY" in os.environ:
        with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as summary:
            summary.write("Main CI health reconciliation completed" + (" (dry run).\n" if not args.apply else ".\n"))


if __name__ == "__main__":
    main()
