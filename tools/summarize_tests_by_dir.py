#!/usr/bin/env python3
# /// script
# requires-python = ">=3.12"
# ///
"""
Count passed, failed and skipped acceptance tests per directory.

Reads go test -json output (one event per line), for example from

    go test ./acceptance -run TestAccept/bundle -fakeworkspace -json > out.json

and prints one line per directory, cut to --depth path segments below TestAccept, then
the failed tests. Only leaf tests count: a parent fails whenever one of its subtests does.
EnvMatrix variants (path segments with "=") count separately but group with their directory.

A failed test is labeled harness-only, with the reasons, when it depends on the harness's own
test server: recorded requests, server stubs, faults, kills, hooks, a replayed Terraform state,
curl or an old CLI release. A run in fake workspace mode cannot match such a test's output. The
label comes from what the test's files use, not from its failure: a test that also fails for
another reason is labeled the same, so read the failure before taking the label as its cause.
"""

import argparse
import re
from collections import Counter, defaultdict
from pathlib import Path

from summarize_failed_tests import last_action_by_key, load_events

PREFIX = "TestAccept/"

ACCEPTANCE_DIR = Path(__file__).resolve().parent.parent / "acceptance"

# Found in a test's script, its test.toml or the script.prepare files above it. The root
# script.prepare only defines helpers, so calls to the ones that read the recording or reach the
# server count instead.
HARNESS_MARKERS = {
    "recorded requests": re.compile(r"print_requests\.py|OUT_REQUESTS|print_telemetry_(events|bool_values)"),
    "server stubs": re.compile(r"^\s*\[\[Server\]\]", re.MULTILINE),
    "faults": re.compile(r"fault\.py|INJECT_ERROR"),
    "kills": re.compile(r"kill_after\.py|kill_port\.py|KillCaller"),
    "hooks": re.compile(r"hook\.py"),
    "replayed Terraform state": re.compile(r"replay_tfstate\.py"),
    "curl": re.compile(r"\bcurl\s|setup_custom_host"),
    "old CLI": re.compile(r"\$\{?CLI_\d"),
}

# The tests of fake workspace mode itself: they use the recording to check the mode.
FAKE_WORKSPACE_TESTS = "bundle/fake_workspace"


def harness_files(test_dir):
    """Return the files, relative to the acceptance directory, that show whether the test in
    test_dir depends on the harness's server: its script and test.toml, and the script.prepare
    of each directory above it, which is prepended to the script. The test.toml of a parent is
    not read: a stub or RecordRequests there is shared by every test below it, and a failing
    test that records requests without reading them failed for another reason.

    >>> harness_files("bundle/resources/jobs")
    ['bundle/resources/jobs/script', 'bundle/resources/jobs/test.toml', 'bundle/script.prepare', 'bundle/resources/script.prepare', 'bundle/resources/jobs/script.prepare']
    """
    segments = test_dir.split("/")
    prepares = ["/".join([*segments[:i], "script.prepare"]) for i in range(1, len(segments) + 1)]
    return [test_dir + "/script", test_dir + "/test.toml", *prepares]


def harness_reasons(test_dir, root=ACCEPTANCE_DIR):
    """Return why the test in test_dir (relative to root) depends on the harness's server.

    >>> import tempfile
    >>> root = Path(tempfile.mkdtemp())
    >>> (root / "bundle/a").mkdir(parents=True)
    >>> _ = (root / "bundle/a/script").write_text("trace $CLI bundle deploy\\nprint_requests.py //jobs\\n")
    >>> _ = (root / "bundle/test.toml").write_text("RecordRequests = true\\n[[Server]]\\n")
    >>> harness_reasons("bundle/a", root)
    ['recorded requests']
    >>> (root / "bundle/b").mkdir()
    >>> _ = (root / "bundle/b/script").write_text("trace $CLI bundle deploy\\n")
    >>> harness_reasons("bundle/b", root)
    []
    """
    if (test_dir + "/").startswith(FAKE_WORKSPACE_TESTS + "/"):
        return []
    reasons = set()
    for name in harness_files(test_dir):
        f = root / name
        if f.is_file():
            text = f.read_text(encoding="utf-8", errors="replace")
            reasons.update(reason for reason, pattern in HARNESS_MARKERS.items() if pattern.search(text))
    return sorted(reasons)


def leaf_results(events):
    """Map each leaf test of TestAccept to its last result.

    >>> events = [
    ...     {"Test": "TestAccept", "Action": "fail"},
    ...     {"Test": "TestAccept/bundle/a", "Action": "fail"},
    ...     {"Test": "TestAccept/bundle/a/DMS=true", "Action": "pass"},
    ...     {"Test": "TestAccept/bundle/a/DMS=", "Action": "fail"},
    ...     {"Test": "TestAccept/bundle/b", "Action": "skip"},
    ...     {"Test": "TestAccept/bundle/c/DMS=true/READPLAN=1", "Action": "pass"},
    ...     {"Test": "TestAccept/bundle/c/DMS=true", "Action": "pass"},
    ...     {"Test": "TestAccept/bundle/c", "Action": "pass"},
    ...     {"Test": "TestOther", "Action": "pass"},
    ... ]
    >>> sorted(leaf_results(events).items())
    [('bundle/a/DMS=', 'fail'), ('bundle/a/DMS=true', 'pass'), ('bundle/b', 'skip'), ('bundle/c/DMS=true/READPLAN=1', 'pass')]
    """
    tests = [e for e in events if (e.get("Test") or "").startswith(PREFIX)]
    last = last_action_by_key(tests, lambda e: e["Test"].removeprefix(PREFIX))
    parents = set()
    for name in last:
        segments = name.split("/")
        parents.update("/".join(segments[:i]) for i in range(1, len(segments)))
    return {name: action for name, action in last.items() if name not in parents}


def failures_without_leaf(events, results):
    """Return the packages and top-level tests that failed with no failed leaf test of TestAccept:
    a build error, a panic, or a check in the harness itself.

    >>> events = [
    ...     {"Package": "acc", "Test": "TestAccept", "Action": "fail"},
    ...     {"Package": "acc", "Action": "fail"},
    ... ]
    >>> failures_without_leaf(events, {})
    ['acc', 'acc TestAccept']
    >>> failures_without_leaf(events, {"bundle/a": "fail"})
    []
    """
    if any(action == "fail" for action in results.values()):
        return []
    top = [e for e in events if "/" not in (e.get("Test") or "")]
    last = last_action_by_key(top, lambda e: " ".join(filter(None, [e.get("Package"), e.get("Test")])))
    return sorted(key for key, action in last.items() if action == "fail")


def directory_of(name, depth):
    """Return the first depth segments of a test name, without its variant segments.

    >>> directory_of("bundle/resources/jobs/update/DMS=true/READPLAN=1", 3)
    'bundle/resources/jobs'
    >>> directory_of("bundle/validate/DMS=", 3)
    'bundle/validate'
    """
    segments = [s for s in name.split("/") if "=" not in s]
    return "/".join(segments[:depth])


def summarize(results, depth):
    """Count results per directory.

    >>> summarize({"bundle/a/x": "pass", "bundle/a/y": "fail", "bundle/b": "skip"}, 2)
    {'bundle/a': Counter({'pass': 1, 'fail': 1}), 'bundle/b': Counter({'skip': 1})}
    """
    counts = defaultdict(Counter)
    for name, action in results.items():
        counts[directory_of(name, depth)][action] += 1
    return dict(sorted(counts.items()))


def render(counts, failed):
    """Render the counts and the failed tests.

    >>> print(render({"bundle/a": Counter({"pass": 1, "fail": 1})}, ["bundle/a/y"]))
    pass  fail  skip  directory
       1     1     0  bundle/a
       1     1     0  total
    <BLANKLINE>
    Failed:
    bundle/a/y
    """
    lines = ["pass  fail  skip  directory"]
    total = Counter()
    for directory, c in counts.items():
        total.update(c)
        lines.append(f"{c['pass']:4}  {c['fail']:4}  {c['skip']:4}  {directory}")
    lines.append(f"{total['pass']:4}  {total['fail']:4}  {total['skip']:4}  total")
    if failed:
        lines += ["", "Failed:", *failed]
    return "\n".join(lines)


def label_failed(failed, reasons_of):
    """Label each failed test that depends on the harness's server, and count them.

    >>> reasons = {"bundle/a": ["curl"], "bundle/b": []}
    >>> label_failed(["bundle/a/DMS=true", "bundle/b"], lambda d: reasons[d])
    (['bundle/a/DMS=true  [harness-only: curl]', 'bundle/b'], 1)
    """
    labeled = []
    harness_only = 0
    for name in failed:
        reasons = reasons_of(directory_of(name, len(name)))
        if reasons:
            harness_only += 1
            name += f"  [harness-only: {', '.join(reasons)}]"
        labeled.append(name)
    return labeled, harness_only


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("jsonfile", help="Path to the go test -json output")
    parser.add_argument("--depth", type=int, default=3, help="Path segments below TestAccept to group by (default 3)")
    args = parser.parse_args()

    events = list(load_events(args.jsonfile))
    results = leaf_results(events)
    failed = sorted(name for name, action in results.items() if action == "fail")
    labeled, harness_only = label_failed(failed, harness_reasons)
    print(render(summarize(results, args.depth), labeled))
    if failed:
        print(f"\n{len(failed)} failed, {harness_only} of them harness-only, {len(failed) - harness_only} other")
    others = failures_without_leaf(events, results)
    if others:
        print("\nFailed without a failed test (build error, panic or harness check):")
        print("\n".join(others))


if __name__ == "__main__":
    main()
