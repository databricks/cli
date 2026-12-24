#!/usr/bin/env python3
# /// script
# requires-python = ">=3.12"
# ///
"""
Read the merge queue's runs of the changed acceptance tests (gotestsum --jsonfile output).

`candidates FILE` prints the failed tests of the first run that can be rerun alone, one
per line as the name, a tab and an exact -run pattern for that test, in the order they
failed. `outcome FILE TEST` prints the last result of TEST in a rerun of it: pass, fail,
skip, none, or shared when another test ran in that rerun too. A run that timed out
yields no candidates and the outcome none, because the timeout, not the test, may be at
fault. A failed prerequisites check yields no candidates: it is the runner's toolchain,
not a changed test, that is broken. A top-level test that failed on its own failed in its
setup, which the full test run reports.
"""

import argparse
import json
import re

RESULT_ACTIONS = ("pass", "fail", "skip")
TIMEOUT_PANIC = "panic: test timed out after"
PREREQUISITES = "TestAccept/prerequisites"
# The characters that Go's regexp.QuoteMeta escapes.
REGEXP_SPECIAL = set(r"\.+*?()|[]{}^$")
# The name of a fault run, a subtest that runs a test again with one request failed.
FAULT_RUN = re.compile(r"fault_[0-9]+")


def load_events(lines):
    """Parse go test -json events, one JSON object per line, skipping blank lines.

    >>> load_events(['{"Action": "pass", "Test": "T"}', "", '{"Action": "run"}'])
    [{'Action': 'pass', 'Test': 'T'}, {'Action': 'run'}]
    """
    return [json.loads(line) for line in lines if line.strip()]


def timed_out(events):
    """Report whether any test binary panicked on its timeout.

    >>> panic = "panic: test timed out after 5m0s\\n"
    >>> timed_out([{"Action": "output", "Output": panic}])
    True
    >>> timed_out([{"Action": "output", "Output": "ok"}, {"Action": "fail", "Test": "T"}])
    False
    """
    outputs = (e.get("Output") or "" for e in events if e.get("Action") == "output")
    return any(TIMEOUT_PANIC in output for output in outputs)


def results(events):
    """Map each test to its results in order.

    >>> events = [{"Test": "T", "Action": "run"}, {"Test": "T", "Action": "fail"}]
    >>> results(events + [{"Action": "pass"}])
    {'T': ['fail']}
    """
    out = {}
    for event in events:
        test = event.get("Test")
        if test and event.get("Action") in RESULT_ACTIONS:
            out.setdefault(test, []).append(event["Action"])
    return out


def is_subtest(parent, test):
    """Report whether test is a subtest of parent rather than a test beside it.

    A test directory may be nested in another, such as X/local beside X, so the elements
    of a name up to its first variant (KEY=value) or fault run name test directories, and
    the rest name subtests. Test directory names never contain "=".
    >>> is_subtest("T/x", "T/x/DMS=true/READPLAN="), is_subtest("T/x", "T/x/fault_1")
    (True, True)
    >>> is_subtest("T/x", "T/x/local"), is_subtest("T/x", "T/x/local/DMS=true")
    (False, False)
    >>> is_subtest("T/x/local", "T/x/local/DMS=true"), is_subtest("T/x", "T/xy/DMS=true")
    (True, False)

    Subtests below a variant, such as an invariant suite's node, step and before or after:
    >>> leaf = "T/s/V=1/jobs.foo/jobs-create/after"
    >>> [is_subtest(p, leaf) for p in ["T/s", "T/s/V=1", "T/s/V=1/jobs.foo"]]
    [True, True, True]
    >>> is_subtest("T/s/V=1/jobs.foo/jobs-create/before", leaf)
    False
    """
    if not test.startswith(parent + "/"):
        return False
    return parent.count("/") + 1 >= directory_length(test)


def directory_length(test):
    """Count the elements of test's name up to its test directory, the root included.

    >>> directory_length("T/x/local/DMS=true/n/after"), directory_length("T/x/fault_2")
    (3, 2)
    >>> directory_length("T/x/local")
    3
    """
    elements = test.split("/")
    for i, element in enumerate(elements[1:], 1):
        if "=" in element or FAULT_RUN.fullmatch(element):
            return i
    return len(elements)


def candidates(events):
    """Return the failed tests to rerun alone, in the order they failed.

    A test with a failed subtest is not one, as rerunning it would rerun its subtests
    together. Nor is a top-level test:
    >>> fails = ["T/b", "T/a/V=1", "T/a", "T"]
    >>> candidates([{"Test": t, "Action": "fail"} for t in fails])
    ['T/b', 'T/a/V=1']

    A nested test directory is a separate test, whatever its result:
    >>> runs = [("T/x/local", "pass"), ("T/x", "fail"), ("T/y/local", "fail")]
    >>> runs.append(("T/y", "fail"))
    >>> candidates([{"Test": t, "Action": a} for t, a in runs])
    ['T/x', 'T/y/local', 'T/y']

    A failed subtest below a variant is the one candidate of its chain of parents:
    >>> chain = ["T/s/V=1/n/st/after", "T/s/V=1/n/st", "T/s/V=1/n", "T/s/V=1", "T/s", "T"]
    >>> candidates([{"Test": t, "Action": "fail"} for t in chain])
    ['T/s/V=1/n/st/after']

    A passed or skipped test is not a candidate, and a timeout or a failed prerequisites
    check yields none:
    >>> candidates([{"Test": "T/p", "Action": "pass"}, {"Test": "T/s", "Action": "skip"}])
    []
    >>> panic = {"Action": "output", "Output": "panic: test timed out after 5m0s"}
    >>> candidates([{"Test": "T/a", "Action": "fail"}, panic])
    []
    >>> events = [{"Test": t, "Action": "fail"} for t in [PREREQUISITES, "TestAccept/a"]]
    >>> candidates(events)
    []
    """
    if timed_out(events):
        return []
    by_test = results(events)
    if "fail" in by_test.get(PREREQUISITES, []):
        return []
    failed = []
    for event in events:
        test = event.get("Test")
        if event.get("Action") == "fail" and test and "/" in test and test not in failed:
            failed.append(test)
    return [t for t in failed if not any(is_subtest(t, other) for other in failed)]


def exact_run_pattern(test):
    """Return a go test -run pattern that selects test without any test nested in it.

    Each element of the name is quoted and anchored, as in acceptance_test.go's
    exactRunPattern. The final empty element leaves out the test directories nested in
    this one, which -run would select too. A test beside it whose name is a prefix of
    this one still runs; outcome reports that.
    >>> exact_run_pattern("TestAccept/bundle/a.b/INPUT_CONFIG=job.yml.tmpl")
    '^TestAccept$/^bundle$/^a\\\\.b$/^INPUT_CONFIG=job\\\\.yml\\\\.tmpl$/^$'
    """

    def quote(element):
        return "".join("\\" + c if c in REGEXP_SPECIAL else c for c in element)

    return "/".join("^" + quote(element) + "$" for element in test.split("/")) + "/^$"


def outcome(events, test):
    """Return the last result of test in a run of it alone.

    The result is pass, fail or skip; none if it has none or the run timed out; shared
    if a test other than it, its top-level test, the tests it is a subtest of and its own
    subtests ran too.
    >>> outcome([{"Test": "T/a", "Action": "fail"}], "T/a"), outcome([], "T/a")
    ('fail', 'none')
    >>> outcome([{"Test": "T/a", "Action": a} for a in ["fail", "pass"]], "T/a")
    'pass'
    >>> panic = {"Action": "output", "Output": "panic: test timed out after 5m0s"}
    >>> outcome([{"Test": "T/a", "Action": "fail"}, panic], "T/a")
    'none'
    >>> ran = ["T", "T/x", "T/x/V=1", "T/x/V=1/fault_1"]
    >>> outcome([{"Test": t, "Action": "fail"} for t in ran], "T/x/V=1")
    'fail'
    >>> ran = ["T/x", "T/x/local"]
    >>> outcome([{"Test": t, "Action": "fail"} for t in ran], "T/x/local")
    'shared'
    >>> ran = ["T", "T/s", "T/s/V=1", "T/s/V=1/n", "T/s/V=1/n/st", "T/s/V=1/n/st/after"]
    >>> outcome([{"Test": t, "Action": "fail"} for t in ran], ran[-1])
    'fail'
    >>> beside = ran + [ran[-2] + "/before"]
    >>> outcome([{"Test": t, "Action": "fail"} for t in beside], ran[-1])
    'shared'
    """
    if timed_out(events):
        return "none"
    ran = {e["Test"] for e in events if e.get("Test")}
    if any(other != test and "/" in other and not related(test, other) for other in ran):
        return "shared"
    return (results(events).get(test) or ["none"])[-1]


def related(test, other):
    """Report whether one of the two tests is a subtest of the other."""
    return is_subtest(other, test) or is_subtest(test, other)


def main():
    parser = argparse.ArgumentParser(description=__doc__.strip().splitlines()[0])
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("candidates").add_argument("jsonfile")
    outcome_parser = sub.add_parser("outcome")
    outcome_parser.add_argument("jsonfile")
    outcome_parser.add_argument("test")
    args = parser.parse_args()
    with open(args.jsonfile, encoding="utf-8") as f:
        events = load_events(f)
    if args.command == "candidates":
        for test in candidates(events):
            print(f"{test}\t{exact_run_pattern(test)}")
    else:
        print(outcome(events, args.test))


if __name__ == "__main__":
    main()
