#!/usr/bin/env bash
# Runs the acceptance tests a merge group changes since DATABRICKS_TEST_SELECT_BASE once
# (task test-acc-changed), in the deployment variants that ENVFILTER selects, or in all of
# them when it is empty. Then reruns failed tests one at a time, each alone in its own
# go test process, as the full test run reruns a failed test. The step fails only when a
# test also failed in each of those reruns, and names it in the step summary. A test that
# passes alone, such as one that failed only beside another, leaves the decision to the
# full test run, as do a rerun that ran another test too, an error before the tests ran
# and a step longer than the budget.
# The base commit is fetched because the merge queue's checkout is shallow.
set -euo pipefail

# The full test run's reruns of a failed test (gotestsum --rerun-fails, Taskfile.yml).
reruns=2
# The failed tests to rerun at most, so that many failures add little time.
shortlist=3
# Bounds the delay that the step adds, in seconds: the fetch, the runs and the reruns.
budget=300

deadline=$((SECONDS + budget))

# Runs a command in the remaining budget. It exits 124, or 137 if it ignores SIGTERM for
# 30 seconds, when the budget runs out.
bounded() {
  local left=$((deadline - SECONDS))
  [ "$left" -gt 0 ] || return 124
  timeout --kill-after=30s "${left}s" "$@"
}

# Runs task test-acc-changed in the remaining budget, with the given variables set.
run_changed() {
  bounded env "$@" go tool -modfile=tools/task/go.mod task test-acc-changed
}

if ! bounded git fetch --no-tags --depth=1 origin "$DATABRICKS_TEST_SELECT_BASE"; then
  echo "::warning::Could not fetch the base commit; the full test run decides."
  exit 0
fi
# A stale file, such as from a failed task, must not stand in for this run's results.
rm -f test-output-changed*.json
rc=0
run_changed || rc=$?
if [ "$rc" -eq 124 ] || [ "$rc" -eq 137 ]; then
  echo "::warning::The changed tests took over ${budget}s; the full test run decides."
  exit 0
fi
failures=tools/changed_test_failures.py
if ! candidates=$(bounded uv run "$failures" candidates test-output-changed.json); then
  echo "::warning::Could not read the results; the full test run decides."
  exit 0
fi
if [ -z "$candidates" ]; then
  if [ "$rc" -ne 0 ]; then
    echo "::warning::No failed test to rerun; the full test run decides."
  fi
  exit 0
fi

n=0
while IFS=$'\t' read -r -u 3 test pattern; do
  n=$((n + 1))
  [ "$n" -le "$shortlist" ] || break
  confirmed=1
  for i in $(seq "$reruns"); do
    jsonfile="test-output-changed-$n-$i.json"
    echo "Rerunning $test alone ($i of $reruns)."
    rc=0
    run_changed CHANGED_TEST_RUN="$pattern" CHANGED_TEST_JSONFILE="$jsonfile" || rc=$?
    if [ "$rc" -eq 124 ] || [ "$rc" -eq 137 ]; then
      echo "::warning::The reruns took over ${budget}s; the full test run decides."
      exit 0
    fi
    if ! result=$(bounded uv run "$failures" outcome "$jsonfile" "$test"); then
      echo "::warning::Could not read a rerun's results; the full test run decides."
      exit 0
    fi
    if [ "$result" != fail ]; then
      echo "$test did not fail alone ($result); the full test run decides on it."
      confirmed=0
      break
    fi
  done
  if [ "$confirmed" -eq 1 ]; then
    {
      echo "## A changed acceptance test failed in every run"
      echo
      echo "- \`$test\` failed in all $((reruns + 1)) runs, the last $reruns alone."
    } | tee -a "$GITHUB_STEP_SUMMARY"
    exit 1
  fi
done 3<<<"$candidates"
