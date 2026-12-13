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
"""

import argparse
from collections import Counter, defaultdict

from summarize_failed_tests import last_action_by_key, load_events

PREFIX = "TestAccept/"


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


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("jsonfile", help="Path to the go test -json output")
    parser.add_argument("--depth", type=int, default=3, help="Path segments below TestAccept to group by (default 3)")
    args = parser.parse_args()

    events = list(load_events(args.jsonfile))
    results = leaf_results(events)
    failed = sorted(name for name, action in results.items() if action == "fail")
    print(render(summarize(results, args.depth), failed))
    others = failures_without_leaf(events, results)
    if others:
        print("\nFailed without a failed test (build error, panic or harness check):")
        print("\n".join(others))


if __name__ == "__main__":
    main()
