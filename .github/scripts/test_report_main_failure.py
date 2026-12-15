#!/usr/bin/env python3
"""Exercise main-health incidents with fake REST state; never publish test alerts."""

import copy
import io
import json
import os
import re
import subprocess
import tempfile
import textwrap
import unittest
from contextlib import redirect_stdout
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

import report_main_failure as alert

NOW = datetime(2026, 12, 7, 12, tzinfo=timezone.utc)


def run(number=100, conclusion="success", age=30, **changes):
    # The script ignores updated_at: `age` exists so a test can show that a run's age changes nothing.
    result = {
        "id": number,
        "event": "push",
        "head_branch": "main",
        "head_repository": {"full_name": alert.REPOSITORY},
        "status": "completed",
        "conclusion": conclusion,
        "updated_at": (NOW - timedelta(minutes=age)).isoformat(),
        "run_attempt": 1,
        "head_sha": f"{number:040x}",
        "html_url": f"https://github.com/{alert.REPOSITORY}/actions/runs/{number}",
    }
    return result | changes


def python_jobs(conclusion):
    return [{"name": "changes", "conclusion": "success"}] + [
        {"name": name, "conclusion": conclusion} for name in ["tests (3.13)", "lint", "docs"]
    ]


class FakeGitHub:
    def __init__(self):
        self.runs = {workflow: [run()] for workflow in alert.WORKFLOWS}
        self.attempts = {}
        self.jobs = {(99, 1): python_jobs("success"), (100, 1): python_jobs("success")}
        self.issues = []
        self.labels = []
        self.writes = []
        self.reads = []
        self.fail_read = None
        self.lose_create_response = False

    def __call__(self, method, path, body=None):
        parsed = urlsplit(path)
        route = parsed.path.removeprefix(alert.ROOT)
        query = parse_qs(parsed.query)
        if method == "GET":
            self.reads.append(path)
            if self.fail_read and self.fail_read in route:
                raise subprocess.CalledProcessError(1, ["gh", "api", path])
            if route.startswith("/actions/runs/") and not route.endswith("/jobs"):
                parts = route.split("/")
                return copy.deepcopy(self.attempts[int(parts[3]), int(parts[5])])
            page = int(query["page"][0])
            size = int(query["per_page"][0])
            start = (page - 1) * size
            if route.endswith("/jobs"):
                parts = route.split("/")
                return {"jobs": copy.deepcopy(self.jobs[int(parts[3]), int(parts[5])][start : start + size])}
            if route.startswith("/actions/workflows/"):
                assert query["branch"] == ["main"]
                return {"workflow_runs": copy.deepcopy(self.runs[route.split("/")[3]][start : start + size])}
            if route == "/issues":
                assert query["state"] == ["all"]
                assert query["labels"] == [alert.LABEL]
                items = self.issues
            elif route == "/labels":
                items = self.labels
            else:
                raise AssertionError(f"Unexpected read: {path}")
            return copy.deepcopy(items[start : start + size])

        self.writes.append((method, route, copy.deepcopy(body)))
        if method == "POST" and route == "/labels":
            self.labels.append(copy.deepcopy(body))
            return body
        if method == "POST" and route == "/issues":
            issue = {
                **copy.deepcopy(body),
                "number": len(self.issues) + 1,
                "state": "open",
                "user": {"login": "github-actions[bot]"},
                "html_url": "https://github.com/databricks/cli/issues/1",
            }
            self.issues.append(issue)
            if self.lose_create_response:
                self.lose_create_response = False
                raise subprocess.CalledProcessError(1, ["gh", "api", path])
            return copy.deepcopy(issue)
        if method == "PATCH" and route.startswith("/issues/"):
            issue = next(issue for issue in self.issues if issue["number"] == int(route.split("/")[-1]))
            issue.update(copy.deepcopy(body))
            return copy.deepcopy(issue)
        raise AssertionError(f"Unexpected write: {method} {path}")


class MainHealthTest(unittest.TestCase):
    def setUp(self):
        self.api = FakeGitHub()

    def reconcile(self, apply=True):
        with redirect_stdout(io.StringIO()) as output:
            alert.reconcile(self.api, apply=apply)
        return output.getvalue()

    def fail_workflow(self, workflow="push.yml", newest=102, **changes):
        """Fail the three newest runs, which opens an incident."""
        self.api.runs[workflow] = [
            run(newest, "failure", **changes),
            run(newest - 1, "failure"),
            run(newest - 2, "failure"),
            run(99),
        ]

    def test_one_issue_for_concurrent_workflows_and_repeated_attempts(self):
        self.fail_workflow()
        self.fail_workflow("check.yml")
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        issue = self.api.issues[0]
        self.assertEqual(issue["assignees"], alert.ASSIGNEES)
        self.assertIn("No Autoclose", issue["labels"])
        self.assertIn("build | failure", issue["body"])
        self.assertIn("check | failure", issue["body"])
        self.assertIn("/attempts/1", issue["body"])
        self.api.writes.clear()
        self.reconcile()
        self.reconcile()
        self.assertEqual(self.api.writes, [])

        self.fail_workflow(newest=103, run_attempt=2)
        self.api.attempts[103, 1] = run(103, "failure")
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        self.assertEqual([(method, route) for method, route, _ in self.api.writes], [("PATCH", "/issues/1")])
        self.assertIn("run 102, attempt 1", issue["body"])
        self.assertIn("run 103, attempt 2", issue["body"])

    def test_closes_only_when_every_workflow_recovers_and_reuses_closed_issue(self):
        self.fail_workflow()
        self.fail_workflow("check.yml")
        self.reconcile()
        self.api.runs["check.yml"] = [run(103)]
        self.reconcile()
        issue = self.api.issues[0]
        self.assertEqual(issue["state"], "open")

        self.api.runs["push.yml"] = [run(103)]
        self.reconcile()
        self.assertEqual(issue["state"], "closed")
        self.assertEqual(issue["state_reason"], "completed")
        self.assertIn("All monitored main-branch workflows have recovered", issue["body"])
        self.assertIn("run 102, attempt 1", issue["body"])
        self.api.writes.clear()
        self.reconcile()
        self.assertEqual(self.api.writes, [])

        self.fail_workflow("check.yml", newest=106)
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        self.assertEqual(issue["state"], "open")
        self.assertEqual([(method, route) for method, route, _ in self.api.writes], [("PATCH", "/issues/1")])

    def test_alerts_on_the_third_consecutive_failed_run(self):
        # Age plays no part: a day-old failure stays quiet and the third failure alerts at once.
        self.api.runs["push.yml"] = [run(101, "failure", age=24 * 60), run(100)]
        self.reconcile()
        self.assertEqual(self.api.writes, [])

        self.api.runs["push.yml"].insert(0, run(102, "failure", age=12 * 60))
        output = self.reconcile()
        self.assertEqual(self.api.writes, [])
        self.assertIn("build: failure, 2 of 3", output)

        self.api.runs["push.yml"].insert(0, run(103, "failure", age=0))
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        initial = self.api.issues[0]["body"].split(alert.STATUS_MARKER, 1)[0]
        for number in [103, 102, 101]:
            self.assertIn(f"run {number}, attempt 1", initial)

    def test_streak_counts_a_retried_run_once_and_stops_at_the_third_run(self):
        self.api.runs["push.yml"] = [
            run(104, "failure"),
            run(103, "failure", run_attempt=2),
            run(102, "failure"),
            run(101, "failure"),
            run(100),
        ]
        self.api.attempts[103, 1] = run(103, "failure")
        self.reconcile()
        initial = self.api.issues[0]["body"].split(alert.STATUS_MARKER, 1)[0]
        for link in ["run 104, attempt 1", "run 103, attempt 2", "run 102, attempt 1"]:
            self.assertIn(link, initial)
        for link in ["run 103, attempt 1", "run 101, attempt 1"]:
            self.assertNotIn(link, initial)

    def test_refreshes_assignees_only_when_reopening_an_incident(self):
        self.fail_workflow()
        self.reconcile()
        issue = self.api.issues[0]
        issue["assignees"] = ["previous-maintainer"]
        self.fail_workflow("check.yml")
        self.reconcile()
        self.assertEqual(issue["assignees"], ["previous-maintainer"])
        self.assertNotIn("assignees", self.api.writes[-1][2])

        issue["state"] = "closed"
        self.api.writes.clear()
        self.reconcile()
        self.assertEqual(issue["state"], "open")
        self.assertEqual(issue["assignees"], alert.ASSIGNEES)
        self.assertEqual(len(self.api.issues), 1)
        self.assertEqual([(method, route) for method, route, _ in self.api.writes], [("PATCH", "/issues/1")])

    def test_initial_evidence_only_lists_workflows_with_a_streak(self):
        self.fail_workflow()
        self.api.runs["check.yml"] = [run(102, "failure"), run(101, "failure"), run(100)]
        self.reconcile()
        body = self.api.issues[0]["body"]
        initial = body.split(alert.STATUS_MARKER, 1)[0]
        self.assertIn("- build:", initial)
        self.assertNotIn("- check:", initial)
        self.assertIn("| check | failure |", body)

    def test_failed_retries_count_as_one_failed_run(self):
        for conclusion in ["failure", *sorted(alert.INCONCLUSIVE)]:
            with self.subTest(intermediate_conclusion=conclusion):
                self.api = FakeGitHub()
                self.api.runs["push.yml"] = [run(102, "failure", run_attempt=3), run(99)]
                self.api.attempts[102, 2] = run(102, conclusion, run_attempt=2)
                self.api.attempts[102, 1] = run(102, "failure")
                self.reconcile()
                self.assertEqual(self.api.writes, [])

                self.api.runs["push.yml"][1:1] = [run(101, "failure"), run(100, "failure")]
                self.reconcile()
                self.assertEqual(len(self.api.issues), 1)
                self.assertIn("run 102, attempt 3", self.api.issues[0]["body"])

    def test_successful_prior_attempt_ends_the_streak(self):
        self.api.runs["push.yml"] = [run(102, "failure", run_attempt=3), run(101, "failure"), run(100, "failure")]
        self.api.attempts[102, 2] = run(102, "success", run_attempt=2)
        self.api.attempts[102, 1] = run(102, "failure")
        self.reconcile()
        self.assertEqual(self.api.writes, [])

    def test_prior_attempt_read_error_stops_before_writes(self):
        self.fail_workflow(run_attempt=2)
        self.api.fail_read = "/actions/runs/102"
        with self.assertRaises(subprocess.CalledProcessError):
            self.reconcile()
        self.assertEqual(self.api.writes, [])

    def test_success_between_failures_ends_the_streak(self):
        self.api.runs["push.yml"] = [
            run(104, "failure"),
            run(103, "failure"),
            run(102),
            run(101, "failure"),
            run(100, "failure"),
        ]
        self.reconcile()
        self.assertEqual(self.api.writes, [])

    def test_obsolete_failure_with_late_rerun_does_not_reopen(self):
        self.api.runs["push.yml"] = [
            run(103),
            run(102, "failure", run_attempt=5),
            run(101, "failure"),
            run(100, "failure"),
        ]
        self.reconcile()
        self.assertEqual(self.api.writes, [])

    def test_successful_retry_of_same_run_closes(self):
        self.fail_workflow()
        self.reconcile()
        self.api.runs["push.yml"][0] = run(102, run_attempt=2)
        self.reconcile()
        self.assertEqual(self.api.issues[0]["state"], "closed")

    def test_python_success_without_executed_checks_cannot_close_incident(self):
        for jobs in [[], [{"name": "changes", "conclusion": "success"}], python_jobs("skipped")]:
            with self.subTest(jobs=jobs):
                self.api = FakeGitHub()
                self.fail_workflow("python_push.yml")
                self.reconcile()
                self.api.writes.clear()
                self.api.runs["python_push.yml"].insert(0, run(103))
                self.api.jobs[103, 1] = jobs
                self.reconcile()
                self.assertEqual(self.api.issues[0]["state"], "open")
                self.assertEqual(self.api.writes, [])

    def test_only_an_executed_python_success_ends_the_streak(self):
        for checks, issues in [("skipped", 1), ("success", 0)]:
            with self.subTest(checks=checks):
                self.api = FakeGitHub()
                self.api.runs["python_push.yml"] = [
                    run(102, "failure"),
                    run(101),
                    run(100, "failure"),
                    run(99, "failure"),
                ]
                self.api.jobs[101, 1] = python_jobs(checks)
                self.reconcile()
                self.assertEqual(len(self.api.issues), issues)

    def test_successful_partial_python_retry_closes_incident(self):
        self.fail_workflow("python_push.yml")
        self.reconcile()
        self.api.runs["python_push.yml"][0] = run(102, run_attempt=2)
        self.api.jobs[102, 2] = [{"name": "lint", "conclusion": "success"}]
        self.reconcile()
        self.assertEqual(self.api.issues[0]["state"], "closed")

    def test_skipped_python_retry_preserves_failed_attempt(self):
        self.api.runs["python_push.yml"] = [
            run(102, run_attempt=2),
            run(101, "failure"),
            run(100, "failure"),
            run(99),
        ]
        self.api.jobs[102, 2] = python_jobs("skipped")
        self.api.attempts[102, 1] = run(102, "failure")
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        self.assertIn("run 102, attempt 1", self.api.issues[0]["body"])

    def test_bounded_python_history_allows_alerts_but_cannot_prove_recovery(self):
        self.api.runs["python_push.yml"] = [run(i) for i in range(130, 99, -1)]
        self.api.jobs.update({(i, 1): python_jobs("skipped") for i in range(101, 131)})
        with patch.object(alert, "HISTORY_READ_LIMIT", 5), redirect_stdout(io.StringIO()):
            health = alert.workflow_health("python_push.yml", "python build", self.api)
            self.assertEqual(health.status, "unknown")
            self.assertEqual(len(self.api.reads), 5)
            self.fail_workflow()
            self.reconcile()
            self.assertEqual(len(self.api.issues), 1)
            self.api.runs["push.yml"] = [run(103)]
            self.reconcile()
            self.assertEqual(self.api.issues[0]["state"], "open")
            self.assertIn("| python build | unknown |", self.api.issues[0]["body"])
            self.api.runs["python_push.yml"] = [run(131)] + self.api.runs["python_push.yml"]
            self.api.jobs[131, 1] = python_jobs("success")
            self.reconcile()
            self.assertEqual(self.api.issues[0]["state"], "closed")

    def test_history_budget_includes_prior_attempts_and_retains_known_failure(self):
        self.api.runs["push.yml"] = [run(100, "failure", run_attempt=10), run(99)]
        self.api.attempts.update({(100, i): run(100, "cancelled", run_attempt=i) for i in range(1, 10)})
        with patch.object(alert, "HISTORY_READ_LIMIT", 3), redirect_stdout(io.StringIO()) as output:
            health = alert.workflow_health("push.yml", "build", self.api)
        self.assertEqual(health.status, "failure")
        self.assertEqual([(failure["id"], failure["run_attempt"]) for failure in health.failures], [(100, 10)])
        self.assertEqual(len(self.api.reads), 3)
        # A streak cut short by the budget cannot alert, so the run is annotated with a warning.
        self.assertIn("::warning::build: main history scan stopped at the limit of 3 API reads", output.getvalue())

    def test_history_budget_includes_job_pages(self):
        self.api.jobs[100, 1] = [{"name": "changes", "conclusion": "success"}] * 300 + [
            {"name": "docs", "conclusion": "success"}
        ]
        with patch.object(alert, "HISTORY_READ_LIMIT", 2), redirect_stdout(io.StringIO()):
            health = alert.workflow_health("python_push.yml", "python build", self.api)
        self.assertEqual(health.status, "unknown")
        self.assertEqual(len(self.api.reads), 2)

    def test_pending_or_cancelled_retry_cannot_erase_failure(self):
        for status, conclusion in [("queued", None), ("in_progress", None), ("completed", "cancelled")]:
            with self.subTest(status=status, conclusion=conclusion):
                self.api = FakeGitHub()
                self.fail_workflow()
                self.reconcile()
                self.api.runs["push.yml"][0] = run(102, conclusion, status=status, run_attempt=2)
                self.api.attempts[102, 1] = run(102, "failure")
                self.reconcile()
                self.assertEqual(self.api.issues[0]["state"], "open")
                self.assertIn("| build | failure | [run 102, attempt 1]", self.api.issues[0]["body"])

    def test_active_retry_still_counts_as_a_failed_run(self):
        self.api.runs["push.yml"] = [
            run(102, None, status="in_progress", run_attempt=3),
            run(101, "failure"),
            run(100, "failure"),
            run(99),
        ]
        self.api.attempts[102, 2] = run(102, "cancelled", run_attempt=2)
        self.api.attempts[102, 1] = run(102, "failure")
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)

    def test_new_work_after_proven_recovery_does_not_hold_incident_open(self):
        self.fail_workflow()
        self.reconcile()
        self.api.runs["push.yml"][0:0] = [run(104, None, status="in_progress"), run(103)]
        self.reconcile()
        self.assertEqual(self.api.issues[0]["state"], "closed")

    def test_pending_runs_neither_extend_nor_break_a_streak(self):
        self.api.runs["push.yml"] = [
            run(104, None, status="in_progress"),
            run(103, "failure"),
            run(102, None, status="queued"),
            run(101, "failure"),
            run(100),
        ]
        self.reconcile()
        self.assertEqual(self.api.writes, [])

        self.api.runs["push.yml"][-1] = run(100, "failure")
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)

    def test_non_failures_do_not_open_or_clear_incidents(self):
        for conclusion in alert.INCONCLUSIVE:
            with self.subTest(conclusion=conclusion):
                self.api = FakeGitHub()
                self.api.runs["push.yml"] = [run(103, "failure"), run(102, conclusion), run(101, "failure"), run(100)]
                self.reconcile()
                self.assertEqual(self.api.writes, [])
                self.fail_workflow()
                self.reconcile()
                self.api.runs["push.yml"].insert(0, run(103, conclusion))
                self.reconcile()
                self.assertEqual(self.api.issues[0]["state"], "open")

    def test_failure_conclusions_and_schedule_are_monitored(self):
        for conclusion in alert.FAILURES:
            with self.subTest(conclusion=conclusion):
                self.api = FakeGitHub()
                self.api.runs["push.yml"] = [run(number, conclusion, event="schedule") for number in [102, 101, 100]]
                self.reconcile()
                self.assertEqual(len(self.api.issues), 1)

    def test_irrelevant_events_branches_and_forks_are_excluded(self):
        for changes in [
            {"event": "pull_request", "head_repository": None},
            {"event": "merge_group"},
            {"event": "workflow_dispatch"},
            {"head_branch": "feature"},
            {"head_repository": {"full_name": "fork/cli"}},
        ]:
            with self.subTest(changes=changes):
                self.api = FakeGitHub()
                self.api.runs["push.yml"] = [
                    run(103, "failure"),
                    run(102, "failure", **changes),
                    run(101, "failure"),
                    run(100),
                ]
                self.reconcile()
                self.assertEqual(self.api.writes, [])

    def test_out_of_order_irrelevant_run_does_not_block_main(self):
        self.api.runs["push.yml"] = [
            run(100, "cancelled"),
            run(102, "failure", event="pull_request", head_repository=None),
            run(99, "failure"),
            run(98, "failure"),
            run(97, "failure"),
        ]
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        self.assertIn("run 99, attempt 1", self.api.issues[0]["body"])

    def test_unknown_or_missing_results_never_prove_recovery(self):
        self.fail_workflow()
        self.reconcile()
        self.api.runs["push.yml"] = []
        self.reconcile()
        self.assertEqual(self.api.issues[0]["state"], "open")
        self.api.runs["push.yml"] = [run(conclusion="new-unknown-value")]
        self.api.writes.clear()
        with self.assertRaises(ValueError):
            self.reconcile()
        self.assertEqual(self.api.writes, [])

    def test_paginates_runs_issues_and_labels(self):
        self.api.runs["push.yml"] = [run(i, "cancelled") for i in range(201, 101, -1)] + [
            run(i, "failure") for i in [101, 100, 99]
        ]
        self.api.issues = [
            {"number": i, "user": {"login": "human"}, "body": "Other incident", "state": "open"} for i in range(1, 101)
        ]
        self.api.labels = [{"name": f"other-{i}"} for i in range(100)] + [{"name": alert.LABEL}]
        self.api.jobs[100, 1] = [{"name": "changes", "conclusion": "success"}] * 100 + [
            {"name": "docs", "conclusion": "success"}
        ]
        self.reconcile()
        self.assertEqual(len(self.api.issues), 101)
        self.assertEqual([(method, route) for method, route, _ in self.api.writes], [("POST", "/issues")])
        self.assertIn("| python build | success |", self.api.issues[-1]["body"])
        self.api.issues[-1]["state"] = "closed"
        self.api.writes.clear()
        self.reconcile()
        self.assertEqual(len(self.api.issues), 101)
        self.assertEqual(self.api.writes[0][1], "/issues/101")

    def test_marked_pull_requests_and_unmarked_bot_issues_are_left_alone(self):
        self.fail_workflow()
        self.api.issues = [
            {"number": 1, "pull_request": {}, "user": {"login": "github-actions[bot]"}, "body": alert.MARKER},
            {"number": 2, "user": {"login": "github-actions[bot]"}, "body": "Another automation"},
        ]
        self.reconcile()
        self.assertEqual(len(self.api.issues), 3)

    def test_reuses_noted_tracking_issue_created_by_bot_or_maintainer(self):
        for author in ["github-actions[bot]", "maintainer"]:
            with self.subTest(author=author):
                self.api = FakeGitHub()
                self.fail_workflow()
                self.reconcile()
                issue = self.api.issues[0]
                issue["user"]["login"] = author
                issue["body"] = "Maintainer note.\n\n" + issue["body"]
                self.api.writes.clear()
                self.api.runs["push.yml"] = [run(103)]
                self.reconcile()
                self.assertEqual(len(self.api.issues), 1)
                self.assertEqual(issue["state"], "closed")
                self.assertTrue(issue["body"].startswith("Maintainer note.\n\n"))
                self.assertEqual([(method, route) for method, route, _ in self.api.writes], [("PATCH", "/issues/1")])

    def test_reopening_preserves_notes_and_replaces_initial_evidence(self):
        for manual_close in [False, True]:
            with self.subTest(manual_close=manual_close):
                self.api = FakeGitHub()
                self.fail_workflow()
                self.reconcile()
                issue = self.api.issues[0]
                issue["body"] = "Maintainer note.\n\n" + issue["body"]
                if manual_close:
                    issue["state"] = "closed"
                else:
                    self.api.runs["push.yml"] = [run(103)]
                    self.reconcile()
                    self.assertEqual(issue["state"], "closed")

                self.fail_workflow(newest=106)
                self.api.writes.clear()
                self.reconcile()
                self.assertEqual(len(self.api.issues), 1)
                self.assertEqual(issue["state"], "open")
                self.assertTrue(issue["body"].startswith("Maintainer note.\n\n"))
                initial = issue["body"].split(alert.STATUS_MARKER, 1)[0]
                self.assertIn("run 106, attempt 1", initial)
                self.assertNotIn("run 102, attempt 1", initial)
                self.assertEqual([(method, route) for method, route, _ in self.api.writes], [("PATCH", "/issues/1")])

    def test_all_read_errors_stop_before_writes(self):
        for route in ["/actions/workflows/release-build.yml", "/attempts/1/jobs", "/issues", "/labels"]:
            with self.subTest(route=route):
                self.api = FakeGitHub()
                self.fail_workflow()
                self.api.fail_read = route
                with self.assertRaises(subprocess.CalledProcessError):
                    self.reconcile()
                self.assertEqual(self.api.writes, [])

    def test_retry_after_ambiguous_create_response_does_not_duplicate(self):
        self.fail_workflow()
        self.api.lose_create_response = True
        with self.assertRaises(subprocess.CalledProcessError):
            self.reconcile()
        self.api.writes.clear()
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        self.assertEqual(self.api.writes, [])

    def test_manual_close_while_broken_reopens_same_issue(self):
        self.fail_workflow()
        self.reconcile()
        self.api.issues[0]["state"] = "closed"
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        self.assertEqual(self.api.issues[0]["state"], "open")

    def test_dry_run_never_writes(self):
        self.fail_workflow()
        self.assertIn("Dry run: would create", self.reconcile(apply=False))
        self.assertEqual(self.api.writes, [])
        self.reconcile()
        self.api.writes.clear()
        self.api.runs["push.yml"] = [run(103)]
        self.assertIn("Dry run: would update", self.reconcile(apply=False))
        self.assertEqual(self.api.issues[0]["state"], "open")
        self.assertEqual(self.api.writes, [])

    def test_unexpected_history_order_is_unknown_without_an_alert(self):
        for history in [
            [run(100, "cancelled"), run(103, "failure"), run(102, "failure"), run(101, "failure")],
            [run(100, "failure"), run(101)],
        ]:
            with self.subTest(history=history):
                self.api = FakeGitHub()
                self.api.runs["push.yml"] = history
                output = self.reconcile()
                self.assertIn("build: unknown", output)
                self.assertEqual(self.api.writes, [])

    def test_unexpected_history_order_does_not_block_other_workflows(self):
        self.api.runs["push.yml"] = [run(100, "cancelled"), run(101, "failure")]
        self.fail_workflow("check.yml")
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        issue = self.api.issues[0]
        self.assertEqual(issue["state"], "open")
        self.assertIn("| build | unknown |", issue["body"])
        self.assertIn("| check | failure |", issue["body"])
        self.api.writes.clear()
        self.reconcile()
        self.assertEqual(self.api.writes, [])

        self.api.runs["check.yml"] = [run(103)]
        self.reconcile()
        self.assertEqual(issue["state"], "open")
        self.assertIn("| check | success |", issue["body"])

        self.api.writes.clear()
        self.api.runs["push.yml"] = [run(104)]
        self.reconcile()
        self.assertEqual(len(self.api.issues), 1)
        self.assertEqual(issue["state"], "closed")
        self.assertEqual([(method, route) for method, route, _ in self.api.writes], [("PATCH", "/issues/1")])


class WorkflowConfigurationTest(unittest.TestCase):
    workflows = Path(__file__).resolve().parents[1] / "workflows"

    def test_monitored_workflow_paths_and_names_match(self):
        for filename, name in alert.WORKFLOWS.items():
            with self.subTest(workflow=filename):
                source = (self.workflows / filename).read_text()
                self.assertEqual(re.search(r"(?m)^name: (.+)$", source)[1], name)

    def test_completion_triggers_match_monitored_names(self):
        source = (self.workflows / "report-main-failure.yml").read_text()
        triggers = re.search(r"(?m)^    workflows:\n((?:      - .+\n)+)", source)[1]
        self.assertCountEqual(re.findall(r"(?m)^      - (.+)$", triggers), alert.WORKFLOWS.values())

    def test_python_signal_job_names_match(self):
        source = (self.workflows / "python_push.yml").read_text()
        self.assertCountEqual(re.findall(r"(?m)^    name: (.+)$", source), alert.PYTHON_CHECKS)

    def test_python_push_filter_matches_selector_and_keeps_required_events_unrestricted(self):
        source = (self.workflows / "python_push.yml").read_text()
        push = re.search(r"(?ms)^  push:\n(.*?)(?=^\S)", source)[1]
        paths = re.findall(r"(?m)^      - '([^']+)'$", push)
        selected = re.findall(r"(?m)^            (\S+) \\", source)
        self.assertTrue(selected)
        self.assertCountEqual(paths, [path + "**" if path.endswith("/") else path for path in selected])
        for event in ["pull_request", "merge_group"]:
            trigger = re.search(rf"(?ms)^  {event}:\n(.*?)(?=^  \S)", source)[1]
            self.assertNotIn("paths:", trigger)

    def test_bumpers_load_the_shared_owner_roster(self):
        for filename in ["bump-go-toolchain.yml", "bump-vuln-deps.yml"]:
            source = (self.workflows / filename).read_text()
            owners = source.split("        id: owners\n", 1)[1].split("\n      - name:", 1)[0]
            script = textwrap.dedent(owners.split("        run: |\n", 1)[1])
            for newline in ["\n", ""]:
                with self.subTest(workflow=filename, newline=newline), tempfile.TemporaryDirectory() as directory:
                    roster = Path(directory) / ".github" / "scripts" / "ci_owners.txt"
                    roster.parent.mkdir(parents=True)
                    roster.write_text(",".join(alert.ASSIGNEES) + newline)
                    output = Path(directory) / "outputs"
                    subprocess.run(
                        ["bash", "-e", "-c", script],
                        cwd=directory,
                        env=os.environ | {"GITHUB_OUTPUT": str(output)},
                        check=True,
                        capture_output=True,
                        text=True,
                    )
                    self.assertEqual(output.read_text().strip(), "assignees=" + ",".join(alert.ASSIGNEES))
            self.assertIn("reviewers: ${{ steps.owners.outputs.assignees }}", source)
            self.assertIn("assignees: ${{ steps.owners.outputs.assignees }}", source)

    def test_python_selection_runs_on_main_and_filters_prs_and_merge_queue(self):
        source = (self.workflows / "python_push.yml").read_text()
        selector = source.split("        id: changes\n", 1)[1].split("\n  python_tests:", 1)[0]
        script = textwrap.dedent(selector.split("        run: |\n", 1)[1])
        for event, changed_files, expected in [
            ("push", "", "python=true"),
            ("push", "python/example.py", "python=true"),
            ("pull_request", "", "python=false"),
            ("pull_request", "python/example.py", "python=true"),
            ("merge_group", "", "python=false"),
            ("merge_group", "python/example.py", "python=true"),
        ]:
            with self.subTest(event=event, changed_files=changed_files), tempfile.TemporaryDirectory() as directory:
                env = os.environ | {
                    "GITHUB_EVENT_NAME": event,
                    "TEST_CHANGED_FILES": changed_files,
                    "BASE_SHA": "base",
                    "HEAD_SHA": "head",
                    "GITHUB_OUTPUT": "outputs",
                }
                subprocess.run(
                    ["bash", "-e", "-c", "git() { printf '%s' \"$TEST_CHANGED_FILES\"; }\n" + script],
                    cwd=directory,
                    env=env,
                    check=True,
                    capture_output=True,
                    text=True,
                )
                self.assertEqual((Path(directory) / "outputs").read_text().strip(), expected)


class ApiTest(unittest.TestCase):
    def test_write_json_is_passed_as_stdin(self):
        body = {"body": "literal $() `shell`\nnewline", "state": "closed"}
        with patch("subprocess.check_output", return_value="{}") as command:
            alert.github_api("PATCH", "repos/databricks/cli/issues/1", body)
        args, kwargs = command.call_args
        self.assertEqual(args[0], ["gh", "api", "--method", "PATCH", "repos/databricks/cli/issues/1", "--input", "-"])
        self.assertEqual(json.loads(kwargs["input"]), body)

    def test_entry_point_defaults_to_read_only_and_reports_mode(self):
        for arguments, apply in [([], False), (["--apply"], True)]:
            with self.subTest(arguments=arguments), tempfile.TemporaryDirectory() as directory:
                summary = Path(directory) / "summary.md"
                with (
                    patch("sys.argv", ["report_main_failure.py", *arguments]),
                    patch.object(alert, "reconcile") as reconcile,
                    patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": str(summary)}),
                ):
                    alert.main()
                self.assertEqual(reconcile.call_args.kwargs, {"apply": apply})
                self.assertEqual("dry run" in summary.read_text(), not apply)


if __name__ == "__main__":
    unittest.main()
