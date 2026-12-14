#!/usr/bin/env python3
"""
Report each Go package's init() clock time (GODEBUG=inittrace=1) on stderr and, on Linux,
fail if the total init time exceeds --max-ms.

The total is the sum of each package's minimum over several runs, since load from parallel
tests inflates individual runs but slow inits are slow on every run. Taking the minimum per
package rather than of the per-run totals matters on CI: every run has some package hit by
noise, so the minimum total stays well above the sum of the minimums. While the total is over
the threshold, more runs are added (up to --max-runs) to ride out bursts of load.

A -cover build (CI on main) writes its coverage metadata to GOCOVERDIR from the init of package
main, which has no init work otherwise: about 1 ms locally and 3 ms on CI runners, growing with
the code. Release builds are not instrumented, so main is left out of the total for coverage builds.
"""

import argparse
import os
import re
import shutil
import subprocess
import sys

INIT_LINE = re.compile(r"^init (\S+) @\S+ ms, (\S+) ms clock")


def measure(command):
    env = dict(os.environ, GODEBUG="inittrace=1")
    cp = subprocess.run(command, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    if cp.returncode != 0:
        sys.exit(f"command failed with exit code {cp.returncode}:\n{cp.stderr}")
    clocks = {m.group(1): float(m.group(2)) for m in map(INIT_LINE.match, cp.stderr.splitlines()) if m}
    if not clocks:
        sys.exit(f"no inittrace output from {command}:\n{cp.stderr}")
    return clocks


def is_coverage_build(command):
    # Resolve the binary as subprocess.run does; go version -m doesn't search PATH.
    path = shutil.which(command)
    if path is None:
        sys.exit(f"command not found: {command}")
    try:
        cp = subprocess.run(["go", "version", "-m", path], capture_output=True, text=True, check=True)
    except (OSError, subprocess.CalledProcessError) as e:
        # A wrapper script or a missing go toolchain: measure as a normal build, but say why
        # main is counted in case the check then fails.
        detail = getattr(e, "stderr", None) or e
        print(f"Cannot tell whether {path} is a coverage build, counting package main: {detail}", file=sys.stderr)
        return False
    return any(line.split() == ["build", "-cover=true"] for line in cp.stdout.splitlines())


def min_clocks(runs, ignored):
    return {pkg: min(r[pkg] for r in runs) for pkg in runs[0] if pkg not in ignored}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--runs", type=int, default=5)
    parser.add_argument("--max-runs", type=int, default=20)
    parser.add_argument("--max-ms", type=float, required=True)
    parser.add_argument("command", nargs="+")
    args = parser.parse_args()

    # The limit is only enforced on Linux (see below), so only look for a coverage build there.
    ignored = {"main"} if sys.platform == "linux" and is_coverage_build(args.command[0]) else set()
    runs = [measure(args.command) for _ in range(args.runs)]
    while len(runs) < args.max_runs and sum(min_clocks(runs, ignored).values()) > args.max_ms:
        runs.append(measure(args.command))

    clocks = min_clocks(runs, ignored)
    total = sum(clocks.values())
    if ignored:
        print("Coverage build: package main (coverage registration) is not counted", file=sys.stderr)
    print(f"Minimum init() clock time in ms over {len(runs)} runs:", file=sys.stderr)
    print(f"{total:5.2f} total", file=sys.stderr)
    for pkg, ms in sorted(clocks.items(), key=lambda kv: (-kv[1], kv[0])):
        print(f"{ms:5.2f} {pkg}", file=sys.stderr)

    # Clocks elsewhere are too coarse or noisy to enforce (on Windows they can be quantized
    # to the ~15.6 ms system tick).
    if total > args.max_ms and sys.platform == "linux":
        print(
            f"FAIL: package init() takes {total:.2f} ms in total, over {args.max_ms:g} ms; this delays every CLI invocation."
        )
        print("To investigate:")
        print("  GODEBUG=inittrace=1 databricks --version 2>&1 | sort -k5 -n -r | head")
        print("  go mod why -m <module>")
        sys.exit(1)
    print(f"OK: total package init() time is within {args.max_ms:g} ms")


if __name__ == "__main__":
    main()
