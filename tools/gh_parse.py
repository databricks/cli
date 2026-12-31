#!/usr/bin/env python3
# /// script
# requires-python = ">=3.12"
# ///
"""
Analyze downloaded GH logs and print a report. Use gh_report.py instead of this script directly.
"""

import argparse
import json
import sys
from collections import Counter
from pathlib import Path

# Total number of environments expected
TOTAL_ENVS = 10

# \u200b is zero-width space. It is added so that len of the string corresponds to real width.
# ❌, ✅, 🔄 each take space of 2 characters.
FLAKY = "🔄\u200bflaky"
FAIL = "❌\u200bFAIL"
PASS = "✅\u200bpass"
SKIP = "🙈\u200bskip"

# FAIL is replaced with BUG when test fails in all environments (and when we have >=TOTAL_ENVS-1 environments)
# This indicate that it's very likely that PR did broke this test rather than environment being flaky.
BUG = "🪲\u200bBUG"

# This happens when Eventually is used - there is output for the test but no result.
MISSING = "🤯\u200bMISS"
PANIC = "💥\u200bPANIC"

# These happen if test matches known_failures.txt
KNOWN_FAILURE = "🟨\u200bKNOWN"
RECOVERED = "💚\u200bRECOVERED"
KNOWN_SKIP = "🙈\u200bSKIP"

# The order is important - in case of ambiguity, earlier one gets preference.
# For examples, each environment gets a summary icon which is earliest action in this list among all tests.
INTERESTING_ACTIONS = (PANIC, BUG, FAIL, KNOWN_FAILURE, MISSING, FLAKY, RECOVERED, KNOWN_SKIP)
ACTIONS_WITH_ICON = (*INTERESTING_ACTIONS, PASS, SKIP)

# Minimum elapsed time for test to be in slowest tests table.
SLOWEST_MIN_MINUTES = 2

# Maximum number of tests in slowest tests table
SLOWEST_MAX_ENTRIES = 50

ACTION_MESSAGES = {
    "fail": FAIL,
    "pass": PASS,
    "skip": SKIP,
}


class KnownFailuresConfig:
    def __init__(self, rules):
        self.rules = rules

    def matches(self, package_name, test_name):
        # Prefer a direct match across all rules so an earlier ancestor-only
        # rule cannot shadow a later direct one.
        ancestor = None
        for rule in self.rules:
            match = rule.matches(package_name, test_name)
            if match == "direct":
                return "direct"
            if match == "ancestor":
                ancestor = "ancestor"
        return ancestor


class KnownFailuresRule:
    def __init__(self, package_pattern, test_pattern, package_prefix, test_prefix):
        self.package_pattern = package_pattern
        self.test_pattern = test_pattern
        self.package_prefix = package_prefix
        self.test_prefix = test_prefix

    def matches(self, package_name, test_name):
        """Return "direct" for a match on the test itself, "ancestor" if test_name
        is a parent of the rule's test, None otherwise."""
        # Check package pattern
        if self.package_prefix:
            package_match = self._matches_path_prefix(package_name, self.package_pattern)
        else:
            package_match = package_name == self.package_pattern

        if not package_match:
            return None

        # Direct match: the test itself, or a descendant of a prefix rule.
        if self.test_prefix:
            direct = self._matches_path_prefix(test_name, self.test_pattern)
        else:
            direct = test_name == self.test_pattern
        if direct:
            return "direct"

        # A parent of a listed test fails when that test fails. As in the Go
        # test runner, its FAIL counts as known when any of its subtests failed;
        # its PASS or SKIP says nothing about the listed test.
        if self._matches_path_prefix(self.test_pattern, test_name):
            return "ancestor"

        return None

    def _matches_path_prefix(self, s, pattern):
        """
        Check if string s matches pattern as a path prefix.

        Matches if pattern is empty (wildcard), s equals pattern exactly,
        or s starts with pattern followed by a "/".

        >>> rule = KnownFailuresRule("", "", False, False)
        >>> rule._matches_path_prefix("bundle", "")
        True

        >>> rule._matches_path_prefix("bundle", "bundle")
        True

        >>> rule._matches_path_prefix("libs/auth", "libs")
        True

        >>> rule._matches_path_prefix("libsother", "libs")
        False

        >>> rule._matches_path_prefix("bundle", "bundle/subtest")
        False
        """
        if pattern == "":
            return True
        if s == pattern:
            return True
        return s.startswith(pattern + "/")


def parse_known_failures(content):
    """
    Parse known failures config content.

    >>> _test_parse_known_failures()
    """
    rules = []
    for _line_num, line in enumerate(content.splitlines(), 1):
        line = line.strip()
        if not line or line.startswith("#"):
            continue

        # Remove comments
        if "#" in line:
            line = line[: line.index("#")].strip()
            if not line:
                continue

        parts = line.split()
        if len(parts) != 2:
            continue

        package_pattern, test_pattern = parts
        package_pattern, package_prefix = _parse_pattern(package_pattern)
        test_pattern, test_prefix = _parse_pattern(test_pattern)

        rule = KnownFailuresRule(package_pattern, test_pattern, package_prefix, test_prefix)
        rules.append(rule)

    return KnownFailuresConfig(rules)


def _parse_pattern(pattern):
    """
    Parse a pattern string, extracting the base and a prefix flag.

    Returns (base, is_prefix) where is_prefix indicates if the pattern
    ended with "/" (directory prefix match) or was "*" (wildcard).

    >>> _parse_pattern("bundle")
    ('bundle', False)

    >>> _parse_pattern("*")
    ('', True)

    >>> _parse_pattern("libs/")
    ('libs', True)

    >>> _parse_pattern("foo/bar/")
    ('foo/bar', True)
    """
    if pattern == "*":
        return "", True
    if pattern.endswith("/"):
        return pattern[:-1], True
    return pattern, False


def _test_parse_known_failures():
    """Test cases from Go testrunner/main_test.go as table tests."""
    # Table of test cases: (input, package_name, testcase, expected) where
    # expected is "direct", "ancestor" or None. Rows where the Go testrunner
    # does not match a parent of the listed test expect "ancestor" here; the
    # parent's cascading failure is handled separately (see mark_known_failures).
    test_cases = [
        # Exact matches
        ("bundle TestDeploy", "bundle", "TestDeploy", "direct"),
        ("bundle TestDeploy", "libs", "TestDeploy", None),
        ("bundle TestDeploy", "bundle", "TestSomethingElse", None),
        # Package prefix matches
        ("libs/ TestSomething", "libs/auth", "TestSomething", "direct"),
        ("libs/ TestSomething", "libs", "TestSomething", "direct"),
        ("libs/ TestSomething", "libsother", "TestSomething", None),
        # Test prefix matches
        ("bundle TestAccept/", "bundle", "TestAcceptDeploy", None),
        ("bundle TestAccept/", "bundle", "TestAccept", "direct"),
        ("bundle TestAccept/", "bundle", "TestAccept/Deploy", "direct"),
        # Wildcard matches
        ("* *", "any/package", "AnyTest", "direct"),
        ("* TestAccept/", "any/package", "TestAcceptDeploy", None),
        ("* TestAccept/", "any/package", "TestAccept/Deploy", "direct"),
        ("libs/ *", "libs/auth", "AnyTest", "direct"),
        # Path prefix edge cases
        ("TestAccept/ TestAccept/", "TestAccept", "TestAccept", "direct"),
        ("TestAccept/ TestAccept/", "TestAccept/bundle", "TestAccept/deploy", "direct"),
        ("TestAccept/ TestAccept/", "TestAcceptSomething", "TestAcceptSomething", None),
        # Empty values cases
        ("* TestDeploy", "", "TestDeploy", "direct"),
        ("bundle *", "bundle", "", "direct"),
        # The rule matches a parent of the listed test only as an ancestor
        (
            "acceptance TestAccept/bundle/templates/default-python/combinations/classic",
            "acceptance",
            "TestAccept",
            "ancestor",
        ),
        (
            "acceptance TestAccept/bundle/templates/default-python/combinations/classic",
            "acceptance",
            "TestAnother",
            None,
        ),
        (
            "acceptance TestAccept/bundle/templates/default-python/combinations/classic",
            "acceptance",
            "TestAccept/bundle/templates/default-python/combinations/classic/x",
            None,
        ),
        # Pattern version
        (
            "acceptance TestAccept/bundle/templates/default-python/combinations/classic/",
            "acceptance",
            "TestAccept",
            "ancestor",
        ),
        (
            "acceptance TestAccept/bundle/templates/default-python/combinations/classic/",
            "acceptance",
            "TestAnother",
            None,
        ),
        (
            "acceptance TestAccept/bundle/templates/default-python/combinations/classic/",
            "acceptance",
            "TestAccept/bundle/templates/default-python/combinations/classic/x",
            "direct",
        ),
        (
            "acceptance TestAccept/bundle/templates/default-python/combinations/classic/",
            "acceptance",
            "TestAccept/bundle/templates/default-python/combinations/classic",
            "direct",
        ),
        (
            "acceptance TestAccept/bundle/templates/default-python/combinations/classic/",
            "acceptance",
            "TestAccept/bundle/templates/default-python/combinations",
            "ancestor",
        ),
    ]

    for input_str, package_name, testcase, expected in test_cases:
        config = parse_known_failures(input_str)
        result = config.matches(package_name, testcase)

        if result != expected:
            raise AssertionError(
                f"Test failed for input='{input_str}', package='{package_name}', test='{testcase}': "
                f"expected {expected}, got {result}"
            )


def load_known_failures():
    try:
        known_failures_path = Path(".gh-logs/known_failures.txt")
        if known_failures_path.exists():
            content = known_failures_path.read_text()
            return parse_known_failures(content)
    except Exception:
        pass
    return None


def cleanup_env(name):
    """
    >>> cleanup_env("test-output-aws-cli-is-linux-ubuntu-latest")
    'aws linux'

    >>> cleanup_env("test-output-gcp-cli-is-windows-server-latest")
    'gcp windows'

    >>> cleanup_env("test-output-aws-prod-is-linux-ubuntu-latest")
    'aws linux'

    >>> cleanup_env("test-output-azure-prod-ucws-is-linux-ubuntu-latest")
    'azure-ucws linux'
    """
    if not name.startswith("test-output-"):
        return ""
    name = name.removeprefix("test-output-")
    name = name.replace("-prod-ucws-is-", "-ucws-")
    name = name.replace("-prod-is-", "-")
    name = name.replace("-cli-is-", "-")
    name = name.replace("-linux-ubuntu-latest", " linux")
    name = name.replace("-windows-server-latest", " windows")
    return name


def iter_path(filename):
    p = Path(filename)
    if p.is_file():
        yield filename
        return
    for dirpath, _dirnames, filenames in p.walk():
        for f in filenames:
            yield dirpath / f


def iter_paths(paths):
    for path in paths:
        for filename in iter_path(path):
            yield filename


def parse_file(path, filter):
    results = {}
    outputs = {}
    durations = {}  # test_key -> elapsed time in seconds
    timestamps = []  # list of all timestamps from this file
    for line in path.open():
        if not line.strip():
            continue
        try:
            data = json.loads(line)
        except Exception as ex:
            print(f"{path}: {ex}\n{line!r}\n")
            break

        # Collect timestamp
        timestamp = data.get("Time")
        if timestamp:
            timestamps.append(timestamp)

        testname = data.get("Test")
        if not testname:
            continue
        if filter and filter not in testname:
            continue

        package_name = data.get("Package", "").removeprefix("github.com/databricks/cli/")
        test_key = (package_name, testname)

        action = data.get("Action")
        action = ACTION_MESSAGES.get(action, action)

        if action in (FAIL, PASS, SKIP):
            prev = results.get(test_key)
            if prev == FAIL and action == PASS:
                results[test_key] = FLAKY
            else:
                results[test_key] = action

            # Store elapsed time if available
            elapsed = data.get("Elapsed")
            if elapsed and action == PASS:
                durations[test_key] = elapsed

        out = data.get("Output")
        if out:
            outputs.setdefault(test_key, []).append(out.rstrip())

    for test_key, lines in outputs.items():
        if test_key in results:
            continue
        if "panic: " in str(lines):
            results.setdefault(test_key, PANIC)
        else:
            results.setdefault(test_key, MISSING)

    return results, outputs, durations, timestamps


def _has_failed_subtest(results, package_name, testname):
    """Report whether any failing test is a strict subtest of testname."""
    prefix = testname + "/"
    return any(
        pkg == package_name and name.startswith(prefix) and action == FAIL for (pkg, name), action in results.items()
    )


def mark_known_failures(results, known_failures_config):
    r"""Mark tests as KNOWN_FAILURE, RECOVERED or KNOWN_SKIP per known failures config.

    A ``None`` config leaves every result unchanged:

    >>> mark_known_failures({("pkg", "TestA"): FAIL}, None) == {("pkg", "TestA"): FAIL}
    True

    A direct match remaps FAIL/PASS/SKIP to their known variants; non-matching
    tests are left as-is:

    >>> cfg = parse_known_failures("pkg TestA")
    >>> mark_known_failures({("pkg", "TestA"): FAIL, ("pkg", "TestB"): FAIL}, cfg) == {
    ...     ("pkg", "TestA"): KNOWN_FAILURE,
    ...     ("pkg", "TestB"): FAIL,
    ... }
    True
    >>> mark_known_failures({("pkg", "TestA"): PASS}, cfg) == {("pkg", "TestA"): RECOVERED}
    True

    An ancestor match (a parent of the listed test) keeps a PASS or SKIP, and
    remaps a FAIL only when a subtest under it actually failed:

    >>> cfg = parse_known_failures("pkg TestA/sub")
    >>> mark_known_failures({("pkg", "TestA"): PASS}, cfg) == {("pkg", "TestA"): PASS}
    True
    >>> mark_known_failures({("pkg", "TestA"): SKIP}, cfg) == {("pkg", "TestA"): SKIP}
    True
    >>> mark_known_failures({("pkg", "TestA"): FAIL}, cfg) == {("pkg", "TestA"): FAIL}
    True
    >>> mark_known_failures({("pkg", "TestA"): FAIL, ("pkg", "TestA/sub"): FAIL}, cfg) == {
    ...     ("pkg", "TestA"): KNOWN_FAILURE,
    ...     ("pkg", "TestA/sub"): KNOWN_FAILURE,
    ... }
    True
    >>> mark_known_failures({("pkg", "TestA"): FAIL, ("pkg", "TestA/sub"): PASS}, cfg) == {
    ...     ("pkg", "TestA"): FAIL,
    ...     ("pkg", "TestA/sub"): RECOVERED,
    ... }
    True

    A subtest that passed on rerun did not fail, so the parent's FAIL stays:

    >>> mark_known_failures({("pkg", "TestA"): FAIL, ("pkg", "TestA/sub"): FLAKY}, cfg) == {
    ...     ("pkg", "TestA"): FAIL,
    ...     ("pkg", "TestA/sub"): FLAKY,
    ... }
    True
    >>> mark_known_failures({("pkg", "TestA"): FAIL, ("other", "TestA/sub"): FAIL}, cfg) == {
    ...     ("pkg", "TestA"): FAIL,
    ...     ("other", "TestA/sub"): FAIL,
    ... }
    True

    A direct match wins over an ancestor-only rule regardless of rule order:

    >>> mark_known_failures(
    ...     {("pkg", "TestA"): PASS}, parse_known_failures("pkg TestA/sub\npkg TestA")
    ... ) == {("pkg", "TestA"): RECOVERED}
    True
    >>> mark_known_failures(
    ...     {("pkg", "TestA"): PASS}, parse_known_failures("pkg TestA\npkg TestA/sub")
    ... ) == {("pkg", "TestA"): RECOVERED}
    True

    Wildcard rules match every test directly:

    >>> mark_known_failures({("pkg", "TestA"): PASS}, parse_known_failures("* *")) == {
    ...     ("pkg", "TestA"): RECOVERED
    ... }
    True

    A prefix rule keeps treating its descendants as direct matches, while a
    parent of the prefix is only an ancestor match:

    >>> cfg = parse_known_failures("pkg TestA/")
    >>> mark_known_failures({("pkg", "TestA/sub"): PASS}, cfg) == {("pkg", "TestA/sub"): RECOVERED}
    True
    >>> cfg = parse_known_failures("pkg TestA/sub/")
    >>> mark_known_failures({("pkg", "TestA"): PASS}, cfg) == {("pkg", "TestA"): PASS}
    True
    """
    marked_results = {}
    for test_key, action in results.items():
        package_name, testname = test_key
        match = known_failures_config and known_failures_config.matches(package_name, testname)
        if match and (match != "ancestor" or (action == FAIL and _has_failed_subtest(results, package_name, testname))):
            action = {FAIL: KNOWN_FAILURE, PASS: RECOVERED, SKIP: KNOWN_SKIP}.get(action, action)
        marked_results[test_key] = action
    return marked_results


def print_report(filenames, filter, filter_env, show_output, markdown=False, omit_repl=False):
    known_failures_config = load_known_failures()
    outputs = {}  # test_key -> env -> [output]
    per_test_per_env_stats = {}  # test_key -> env -> action -> count
    durations_by_env = {}  # env -> test_key -> duration
    timestamps_by_env = {}  # env -> list of timestamps
    all_test_keys = set()
    all_envs = set()
    count_files = 0
    count_results = 0
    for filename in iter_paths(filenames):
        p = Path(filename)
        env = cleanup_env(p.parent.name)
        if not env:
            print(f"Ignoring {filename}: cannot extract env")
            continue
        if filter_env and filter_env not in env:
            continue
        all_envs.add(env)
        test_results, test_outputs, test_durations, test_timestamps = parse_file(p, filter)
        test_results = mark_known_failures(test_results, known_failures_config)
        count_files += 1
        count_results += len(test_results)
        for test_key, action in test_results.items():
            per_test_per_env_stats.setdefault(test_key, {}).setdefault(env, Counter())[action] += 1
        for test_key, output in test_outputs.items():
            outputs.setdefault(test_key, {}).setdefault(env, []).extend(output)
        for test_key, duration in test_durations.items():
            durations_by_env.setdefault(env, {})[test_key] = duration
        timestamps_by_env.setdefault(env, []).extend(test_timestamps)
        all_test_keys.update(test_results)

    print(f"Parsed {count_files} files: {count_results} results", file=sys.stderr, flush=True)

    # Check for missing tests
    for test_key in all_test_keys:
        package_name, testname = test_key
        # It is possible for test to be missing if it's parent is skipped, ignore test cases with a parent.
        # For acceptance tests, ignore tests with subtests produced via EnvMatrix
        if testname.startswith("TestAccept/") and "=" in testname:
            continue
        # For non-acceptance tests ignore all subtests.
        if not testname.startswith("TestAccept/") and "/" in testname:
            continue
        test_results = per_test_per_env_stats.get(test_key, {})
        for e in all_envs:
            if e not in test_results:
                test_results.setdefault(e, Counter())[MISSING] += 1

    # Check if we can convert FAIL to BUG
    def is_bug(test_results):
        if len(test_results) < TOTAL_ENVS - 1:
            # incomplete results
            return False
        count = 0
        for _e, env_results in test_results.items():
            if PASS in env_results:
                return False
            if FLAKY in env_results:
                return False
            if SKIP in env_results:
                count -= 1
            else:
                count += 1
        return count >= 0

    for test_key in all_test_keys:
        test_results = per_test_per_env_stats.get(test_key, {})
        if not is_bug(test_results):
            continue
        for _e, env_results in sorted(test_results.items()):
            if env_results[FAIL] > 0:
                env_results[FAIL] -= 1
                if not env_results[FAIL]:
                    env_results.pop(FAIL)
                env_results[BUG] += 1

    per_env_stats = {}  # env -> action -> count
    for _test_key, items in per_test_per_env_stats.items():
        for env, stats in items.items():
            per_env_stats.setdefault(env, Counter()).update(stats)

    table = []
    columns = {" ", "Env"}
    for env, stats in sorted(per_env_stats.items()):
        status = "??"
        for action in ACTIONS_WITH_ICON:
            if action in stats:
                status = action[:2]
                break

        # Find slowest test, mean duration, and time span for this environment
        env_durations = durations_by_env.get(env, {})
        time_span = ""

        # Calculate time span (max timestamp - min timestamp)
        env_timestamps = timestamps_by_env.get(env, [])
        if env_timestamps:
            from datetime import datetime

            # Parse timestamps and find span
            parsed_timestamps = []
            for ts in env_timestamps:
                try:
                    parsed_timestamps.append(datetime.fromisoformat(ts.replace("Z", "+00:00")))
                except Exception:
                    continue

            if parsed_timestamps:
                time_span_seconds = (max(parsed_timestamps) - min(parsed_timestamps)).total_seconds()
                time_span = format_duration(time_span_seconds)

        table.append(
            {
                " ": status,
                "Env": env,
                "Time": time_span,
                **stats,
            }
        )
        columns.update(stats)

    def key(column):
        try:
            return (ACTIONS_WITH_ICON.index(column), "")
        except Exception:
            return (-1, str(column))

    columns = sorted(columns, key=key)
    columns.append("Time")

    print(format_table(table, markdown=markdown, columns=columns))

    interesting_envs = set()
    for env, stats in per_env_stats.items():
        for act in INTERESTING_ACTIONS:
            if act in stats:
                interesting_envs.add(env)
                break

    simplified_results = {}  # test_key -> env -> action
    for test_key, items in sorted(per_test_per_env_stats.items()):
        package_name, testname = test_key
        per_testkey_result = simplified_results.setdefault(test_key, {})
        # first select tests with interesting actions (anything but pass or skip)
        for env, counts in items.items():
            for action in INTERESTING_ACTIONS:
                if action in counts:
                    per_testkey_result.setdefault(env, action)
                    break

        # Once we know test is interesting, complete the row
        if per_testkey_result:
            for env, counts in items.items():
                if env not in interesting_envs:
                    continue
                for action in (PASS, SKIP):
                    if action in counts:
                        per_testkey_result.setdefault(env, action)
                        break

        if not per_testkey_result:
            per_testkey_result = simplified_results.pop(test_key)

    table = []
    summary = {}
    for test_key, items in simplified_results.items():
        package_name, testname = test_key
        status = "??"
        for action in ACTIONS_WITH_ICON:
            if action in items.values():
                status, info = action[:2], action[2:]
                summary[info] = summary.get(info, 0) + 1
                break
        items_proc = {k: short_action(v) for (k, v) in items.items()}
        table.append(
            {
                " ": status,
                "Test Name": testname,
                **items_proc,
            }
        )
    table_txt = format_table(table, markdown=markdown)
    if len(table) > 5:
        summary_msg = make_summary_message(table, summary)
        table_txt = wrap_in_details(table_txt, summary_msg)
    if table_txt:
        print(table_txt)

    # Generate slowest tests table (tests slower than 10 minutes)
    all_durations = []  # [(env, package, testname, duration), ...]
    for env, env_durations in durations_by_env.items():
        for test_key, duration in env_durations.items():
            package_name, testname = test_key
            if duration >= SLOWEST_MIN_MINUTES * 60:
                all_durations.append((env, package_name, testname, duration))

    all_durations.sort(key=lambda x: x[3], reverse=True)
    top_slowest = all_durations[:SLOWEST_MAX_ENTRIES]

    if top_slowest:
        slowest_table = []
        for env, _package_name, testname, duration in top_slowest:
            slowest_table.append({"duration": format_duration(duration), "env": env, "testname": testname})

        slowest_table_txt = format_table(slowest_table, columns=["duration", "env", "testname"], markdown=markdown)
        slowest_table_txt = wrap_in_details(
            slowest_table_txt, f"Top {len(top_slowest)} slowest tests (at least {SLOWEST_MIN_MINUTES} minutes):"
        )
        print(slowest_table_txt)

    if show_output:
        for test_key, stats in simplified_results.items():
            package_name, testname = test_key
            for env, action in stats.items():
                if action not in INTERESTING_ACTIONS:
                    continue
                output_lines = outputs.get(test_key, {}).get(env, [])
                if omit_repl:
                    output_lines = [
                        line
                        for line in output_lines
                        if not line.strip().startswith("REPL") and "Available replacements:" not in line
                    ]
                out = "\n".join(output_lines)

                if markdown:
                    print(f"### {env} {testname} {action}\n```\n{out}\n```")
                else:
                    print(f"### {env} {testname} {action}\n{out}")
                if out:
                    print()


def make_summary_message(table, summary):
    """
    Create a summary message from test results.

    Formats as "N interesting tests: count1 info1, count2 info2, ..."
    with results sorted by count (highest first).

    >>> make_summary_message([{}, {}, {}], {"failed": 2, "flaky": 1})
    '3 interesting tests: 2 failed, 1 flaky'

    >>> make_summary_message([{}], {"panic": 5})
    '1 interesting tests: 5 panic'

    >>> make_summary_message([], {})
    '0 interesting tests: '
    """
    items = list(summary.items())
    items.sort(key=lambda x: x[1], reverse=True)
    items = ", ".join(f"{count} {info}" for (info, count) in items)
    return f"{len(table)} interesting tests: " + items


# For test table, use shorter version of action.
# We have full action name in env table, so that is used as agenda.
def short_action(action):
    """
    Return short version of action for table display.

    If the action has a zero-width space at position 1 (emoji format),
    return first 3 characters (emoji + zero-width space + first letter).
    Otherwise return the action unchanged.

    >>> short_action("\u274c\\u200bFAIL")
    '\u274c\\u200bF'

    >>> short_action("\u2705\\u200bpass")
    '\u2705\\u200bp'

    >>> short_action("regular_text")
    'regular_text'

    >>> short_action("AB")
    'AB'
    """
    if len(action) >= 4 and action[1] == "\u200b":
        # include first non-emoji letter in case emoji rendering is broken
        return action[:3]
    return action


def format_table(table, columns=None, markdown=False):
    """
    Pretty-print a list-of-dicts as an aligned text table.

    Args:
        table (list[dict]): the data rows
        columns (list[str]): header names & column order
        markdown (bool): whether to output in markdown format

    Columns are padded to a common width (``.splitlines()`` keeps the alignment
    padding out of this file's own trailing whitespace):

    >>> format_table([{"a": "1", "b": "hello"}], columns=["a", "b"]).splitlines()
    ['a    b  ', '1  hello']

    >>> print(format_table([{"Env": "aws", "x": "1"}], columns=["Env", "x"], markdown=True))
    | Env | x |
    | --- | - |
    | aws | 1 |
    <BLANKLINE>

    An empty table yields an empty list rather than a string:

    >>> format_table([])
    []
    """
    if not table:
        return []

    if columns is None:
        columns = []
        seen = set()
        for row in table:
            for key in row:
                if key in seen:
                    continue
                seen.add(key)
                columns.append(key)
        columns.sort()

    widths = [len(col) for col in columns]
    for row in table:
        for i, col in enumerate(columns):
            widths[i] = max(widths[i], len(str(row.get(col, ""))))

    result = []
    write = result.append

    if markdown:
        # Header
        write("| " + " | ".join(autojust(str(col), w) for col, w in zip(columns, widths, strict=False)) + " |")
        # Separator
        write("| " + " | ".join("-" * w for w in widths) + " |")
        # Data rows
        for row in table:
            write(
                "| " + " | ".join(autojust(row.get(col, ""), w) for col, w in zip(columns, widths, strict=False)) + " |"
            )
    else:
        write(fmt(columns, widths))
        for _ind, row in enumerate(table):
            write(fmt([row.get(col, "") for col in columns], widths))

    write("")

    return "\n".join(result)


def fmt(cells, widths):
    """
    Format cells as a single table row with specified column widths.

    Joins cells with two spaces, applying autojust to each cell.

    >>> fmt(["Name", "123", "Status"], [8, 5, 6])
    'Name       123   Status'

    >>> fmt(["A", "B"], [3, 3])
    ' A    B '

    >>> fmt([], [])
    ''
    """
    return "  ".join(autojust(cell, w) for cell, w in zip(cells, widths, strict=False))


def autojust(value, width):
    """
    Right-align numeric and short values, left-align longer text.

    For terminal display: numeric strings and values with 3 or fewer
    characters are centered. Longer strings are left-justified.

    >>> autojust("123", 5)
    ' 123 '

    >>> autojust("test", 6)
    'test  '

    >>> autojust("AB", 4)
    ' AB '

    >>> autojust("", 3)
    '   '

    >>> autojust(0, 3)
    ' 0 '
    """
    # Note, this has no effect on how markdown is rendered, only relevant for terminal output
    value = str(value)
    if value.isdigit():
        return value.center(width)
    if len(value) <= 3:  # short action name
        return value.center(width)
    return value.ljust(width)


def wrap_in_details(txt, summary):
    r"""Wrap ``txt`` in a collapsible GitHub-markdown ``<details>`` block.

    >>> wrap_in_details("BODY", "3 interesting tests")
    '<details><summary>3 interesting tests</summary>\n\nBODY\n\n</details>'
    """
    return f"<details><summary>{summary}</summary>\n\n{txt}\n\n</details>"


def format_duration(seconds):
    """
    Format duration from seconds to MM:SS format.

    Returns empty string for None input. Handles fractional seconds
    by truncating to integers.

    >>> format_duration(65)
    '1:05'

    >>> format_duration(3661)
    '61:01'

    >>> format_duration(0)
    '0:00'

    >>> format_duration(59)
    '0:59'

    >>> format_duration(None)
    ''

    >>> format_duration(3.7)
    '0:03'
    """
    if seconds is None:
        return ""
    minutes = int(seconds // 60)
    secs = int(seconds % 60)
    return f"{minutes}:{secs:02d}"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("filenames", nargs="+", help="Filenames or directories to parse")
    parser.add_argument("--filter", help="Filter results by test name (substring match)")
    parser.add_argument("--filter-env", help="Filter results by env name (substring match)")
    parser.add_argument("--output", help="Show output for failed tests", action="store_true")
    parser.add_argument("--markdown", help="Output in GitHub-flavored markdown format", action="store_true")
    parser.add_argument(
        "--omit-repl",
        help="Omit lines starting with 'REPL' and containing 'Available replacements:'",
        action="store_true",
    )
    args = parser.parse_args()
    print_report(
        args.filenames,
        filter=args.filter,
        filter_env=args.filter_env,
        show_output=args.output,
        markdown=args.markdown,
        omit_repl=args.omit_repl,
    )


if __name__ == "__main__":
    main()
