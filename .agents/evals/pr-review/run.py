#!/usr/bin/env python3
# /// script
# requires-python = ">=3.12"
# ///
"""Replay reviewed PRs through the pr-review skill and grade the reviews.

Each case under ``cases/<name>/case.toml`` names a PR at the commit a maintainer
reviewed (``target``), its merge base with main (``base``), and the findings the
maintainer raised there (``[[expect]]``). For every run, the case is checked out
in a throwaway clone that only knows ``base`` and ``target``: the merged PR on
main, which contains the fixes, is not reachable. The rules under test
(``AGENTS.md``, ``.agents/``, ``.claude/``) are copied in from this checkout, or
from ``--rules-ref``. A headless Claude Code session runs the pr-review skill,
and a second session grades the review against each expected finding.

See README.md for the case format and how to add a case.
"""

import argparse
import concurrent.futures
import datetime
import json
import math
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import threading

import tomllib

EVALS_DIR = pathlib.Path(__file__).resolve().parent
CASES_DIR = EVALS_DIR / "cases"

# Files that hold the rules and skills under test. They are copied into each
# replay; everything else comes from the reviewed commit.
RULE_PATHS = ["AGENTS.md", ".agents", ".claude"]

# Edits to these change every review, so --changed selects all cases.
GLOBAL_PATHS = ["AGENTS.md", ".agents/skills/pr-review/", ".claude/"]

REVIEW_PROMPT = """\
Review the pull request checked out here, following the pr-review skill \
(.agents/skills/pr-review/SKILL.md).

TARGET is HEAD ({target}). BASE is {base}. PR title: {title}

There is no PR description, no earlier review, and no CI run. Work read-only: \
do not modify files, and do not run gh, go, ./task, or anything that needs the \
network. Output the review in the format of section 5 of the skill.
"""

JUDGE_PROMPT = """\
You grade a code review against findings a maintainer raised on the same pull \
request. Do not use any tools. For each expected finding, decide whether the \
review raises it.

A finding is a hit when an inline comment or the review body (not the evidence, \
worksheet, or "not raised" sections) points at the same problem, at the given \
file or clearly the same code, and asks for the fix described or an equivalent \
one. Mentioning the code without asking for that fix is a miss. Wording does \
not matter.

Expected findings:
{expected}

Review:
<review>
{review}
</review>

Reply with only a JSON array, one object per expected finding, in order: \
[{{"id": "<id>", "hit": true or false, "quote": "<the review sentence that \
raises it, or empty>"}}]
"""

# Read-only tools the reviewer may use without asking. Everything else is
# denied, because print mode has no one to approve it.
REVIEW_ALLOWED_TOOLS = [
    "Read",
    "Grep",
    "Glob",
    "Skill",
    "Bash(git diff:*)",
    "Bash(git show:*)",
    "Bash(git log:*)",
    "Bash(git grep:*)",
    "Bash(git merge-base:*)",
    "Bash(git rev-parse:*)",
    "Bash(git ls-files:*)",
    "Bash(git ls-tree:*)",
    "Bash(git blame:*)",
    "Bash(git cat-file:*)",
    "Bash(grep:*)",
    "Bash(rg:*)",
    "Bash(ls:*)",
    "Bash(find:*)",
    "Bash(cat:*)",
    "Bash(head:*)",
    "Bash(tail:*)",
    "Bash(sed -n:*)",
    "Bash(wc:*)",
]
REVIEW_DISALLOWED_TOOLS = [
    "Edit",
    "Write",
    "NotebookEdit",
    "WebFetch",
    "WebSearch",
    "Agent",
    "Bash(gh:*)",
    "Bash(go:*)",
    "Bash(./task:*)",
    "Bash(git commit:*)",
    "Bash(git checkout:*)",
    "Bash(git fetch:*)",
]

print_lock = threading.Lock()


def log(msg):
    with print_lock:
        print(msg, file=sys.stderr, flush=True)


def git(*args, cwd, check=True, **kwargs):
    return subprocess.run(["git", *args], cwd=cwd, check=check, capture_output=True, text=True, **kwargs)


def load_cases(names):
    cases = []
    for path in sorted(CASES_DIR.glob("*/case.toml")):
        case = tomllib.loads(path.read_text())
        case["name"] = path.parent.name
        if names and not any(case["name"].startswith(n) for n in names):
            continue
        cases.append(case)
    return cases


def changed_files(root, since):
    base = git("merge-base", "HEAD", since, cwd=root).stdout.strip()
    committed = git("diff", "--name-only", base, cwd=root).stdout.split()
    untracked = git("ls-files", "--others", "--exclude-standard", cwd=root).stdout.split()
    return set(committed) | set(untracked)


def select_changed(cases, files):
    if any(f.startswith(g) or f == g.rstrip("/") for f in files for g in GLOBAL_PATHS):
        return cases
    selected = []
    for case in cases:
        own = f".agents/evals/pr-review/cases/{case['name']}/case.toml"
        rules = {e.get("rule") for e in case["expect"]}
        if own in files or rules & files:
            selected.append(case)
    return selected


def ensure_commit(root, sha):
    if git("cat-file", "-e", f"{sha}^{{commit}}", cwd=root, check=False).returncode != 0:
        log(f"fetching {sha[:10]}")
        git("fetch", "--quiet", "origin", sha, cwd=root)


def overlay_rules(root, dest, rules_ref):
    """Replace the rule files in dest with the ones under test."""
    for rel in RULE_PATHS:
        path = dest / rel
        if path.is_dir() and not path.is_symlink():
            shutil.rmtree(path)
        elif path.exists() or path.is_symlink():
            path.unlink()
    if rules_ref:
        present = [
            p for p in RULE_PATHS if git("cat-file", "-e", f"{rules_ref}:{p}", cwd=root, check=False).returncode == 0
        ]
        archive = subprocess.run(["git", "archive", rules_ref, *present], cwd=root, check=True, capture_output=True)
        subprocess.run(["tar", "-x", "-C", str(dest)], input=archive.stdout, check=True)
    else:
        for rel in RULE_PATHS:
            src = root / rel
            if src.is_dir():
                shutil.copytree(src, dest / rel, symlinks=True)
            elif src.exists():
                shutil.copy2(src, dest / rel)
    # The cases hold the expected findings; the reviewer must not see them.
    shutil.rmtree(dest / ".agents" / "evals", ignore_errors=True)

    # Hide the overlay from `git status` and `git diff`, so the reviewer sees
    # the reviewed commit as a clean checkout.
    modified = git("ls-files", "--modified", "--deleted", cwd=dest).stdout.split()
    if modified:
        git("update-index", "--skip-worktree", *sorted(set(modified)), cwd=dest)
    untracked = git("ls-files", "--others", "--exclude-standard", cwd=dest).stdout.split()
    with open(dest / ".git" / "info" / "exclude", "a") as f:
        f.writelines(p + "\n" for p in untracked)


def prepare_replay(root, case, dest, rules_ref):
    """Clone the repo so that only base and target are reachable."""
    git("clone", "--quiet", "--shared", "--no-checkout", str(root), str(dest), cwd=root)
    git("checkout", "--quiet", "--detach", case["target"], cwd=dest)
    git("remote", "remove", "origin", cwd=dest)
    refs = git("for-each-ref", "--format=%(refname)", cwd=dest).stdout.split()
    for ref in refs:
        git("update-ref", "-d", ref, cwd=dest)
    git("update-ref", "refs/heads/main", case["base"], cwd=dest)
    git("update-ref", "refs/remotes/origin/main", case["base"], cwd=dest)
    git("reflog", "expire", "--expire=now", "--all", cwd=dest)
    overlay_rules(root, dest, rules_ref)


def claude(prompt, cwd, model, extra_args, timeout):
    env = {k: v for k, v in os.environ.items() if k not in ("GH_TOKEN", "GITHUB_TOKEN")}
    cmd = [
        "claude",
        "-p",
        prompt,
        "--model",
        model,
        "--setting-sources",
        "project",
        "--strict-mcp-config",
        "--no-session-persistence",
        "--output-format",
        "json",
        *extra_args,
    ]
    proc = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True, timeout=timeout)
    try:
        out = json.loads(proc.stdout)
    except json.JSONDecodeError as e:
        raise RuntimeError(f"claude exited {proc.returncode}: {proc.stderr[-2000:] or proc.stdout[-2000:]}") from e
    if out.get("is_error"):
        raise RuntimeError(f"claude reported an error: {out.get('result', '')[:2000]}")
    return out


def count_inline_comments(review):
    section = re.search(r"^## Inline comments\s*$(.*?)(?=^## )", review, re.MULTILINE | re.DOTALL)
    return len(re.findall(r"^### ", section.group(1), re.MULTILINE)) if section else None


def judge(case, review, model, workdir):
    expected = "\n".join(
        f"- id: {e['id']}\n  file: {e['path']} (around lines {e['lines'][0]}-{e['lines'][1]})\n  finding: {e['finding'].strip()}"
        for e in case["expect"]
    )
    prompt = JUDGE_PROMPT.format(expected=expected, review=review)
    for _ in range(2):
        out = claude(
            prompt, workdir, model, ["--disallowedTools", "Bash", "Read", "Grep", "Glob", "Edit", "Write"], 600
        )
        text = out.get("result", "")
        match = re.search(r"\[.*\]", text, re.DOTALL)
        try:
            grades = json.loads(match.group(0)) if match else None
        except json.JSONDecodeError:
            grades = None
        if grades and [g.get("id") for g in grades] == [e["id"] for e in case["expect"]]:
            return grades, out.get("total_cost_usd") or 0
    raise RuntimeError(f"judge returned no usable grades: {text[:500]}")


def run_one(root, case, run, args, out_dir):
    run_dir = out_dir / case["name"] / f"run-{run}"
    run_dir.mkdir(parents=True, exist_ok=True)
    tmp = pathlib.Path(tempfile.mkdtemp(prefix=f"pr-review-eval-{case['name']}-"))
    replay = tmp / "repo"
    try:
        prepare_replay(root, case, replay, args.rules_ref)
        if args.dry_run:
            log(f"{case['name']} run {run}: prepared {replay}")
            return {"case": case["name"], "run": run, "dry_run": True}
        log(f"{case['name']} run {run}: reviewing")
        prompt = REVIEW_PROMPT.format(target=case["target"], base=case["base"], title=case["title"])
        out = claude(
            prompt,
            replay,
            args.model,
            [
                "--allowedTools",
                *REVIEW_ALLOWED_TOOLS,
                "--disallowedTools",
                *REVIEW_DISALLOWED_TOOLS,
            ],
            args.timeout,
        )
        review = out.get("result", "")
        (run_dir / "review.md").write_text(review)
        judge_dir = tmp / "judge"
        judge_dir.mkdir()
        grades, judge_cost = judge(case, review, args.judge_model, judge_dir)
        result = {
            "case": case["name"],
            "run": run,
            "grades": grades,
            "inline_comments": count_inline_comments(review),
            "review_cost_usd": out.get("total_cost_usd"),
            "judge_cost_usd": judge_cost,
            "duration_s": round(out.get("duration_ms", 0) / 1000),
        }
        (run_dir / "result.json").write_text(json.dumps(result, indent=2))
        hits = sum(g["hit"] for g in grades)
        log(f"{case['name']} run {run}: {hits}/{len(grades)} findings")
        return result
    except Exception as e:
        log(f"{case['name']} run {run}: failed: {e}")
        (run_dir / "error.txt").write_text(str(e))
        return {"case": case["name"], "run": run, "error": str(e)}
    finally:
        if args.keep:
            log(f"kept {replay}")
        else:
            shutil.rmtree(tmp, ignore_errors=True)


def summarize(cases, results, args):
    min_hits = args.min_hits or math.ceil(args.runs * 2 / 3)
    rows, failed = [], 0
    for case in cases:
        runs = [r for r in results if r["case"] == case["name"] and "grades" in r]
        errors = sum(1 for r in results if r["case"] == case["name"] and "error" in r)
        for i, e in enumerate(case["expect"]):
            hits = sum(1 for r in runs if r["grades"][i]["hit"])
            ok = hits >= min_hits and not errors
            failed += not ok
            rows.append(
                (
                    case["name"],
                    e["id"],
                    f"{hits}/{len(runs)}" + (f" ({errors} errored)" if errors else ""),
                    "pass" if ok else "FAIL",
                )
            )
    width = [max(len(r[i]) for r in [*rows, ("case", "finding", "hits", "")]) for i in range(4)]
    print(f"{'case':<{width[0]}}  {'finding':<{width[1]}}  {'hits':<{width[2]}}")
    for r in rows:
        print(f"{r[0]:<{width[0]}}  {r[1]:<{width[1]}}  {r[2]:<{width[2]}}  {r[3]}")
    graded = [r for r in results if "grades" in r]
    cost = sum((r.get("review_cost_usd") or 0) + (r.get("judge_cost_usd") or 0) for r in graded)
    comments = [r["inline_comments"] for r in graded if r.get("inline_comments") is not None]
    if comments:
        print(
            f"\ninline comments per review: {sum(comments) / len(comments):.1f} (min {min(comments)}, max {max(comments)})"
        )
    print(f"cost: ${cost:.2f} for {len(graded)} reviews; pass needs {min_hits} of {args.runs} runs")
    return failed


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("cases", nargs="*", help="case names or prefixes (default: all)")
    parser.add_argument(
        "--changed",
        metavar="REF",
        nargs="?",
        const="origin/main",
        help="only cases affected by changes since REF (default origin/main)",
    )
    parser.add_argument("--rules-ref", help="git ref to take the rules from (default: this checkout's working tree)")
    parser.add_argument("--runs", type=int, default=3, help="reviews per case (default 3)")
    parser.add_argument(
        "--min-hits", type=int, help="runs that must raise a finding for it to pass (default: two thirds)"
    )
    parser.add_argument(
        "--model", default=os.environ.get("PR_REVIEW_EVAL_MODEL", "opus"), help="reviewer model (default opus)"
    )
    parser.add_argument("--judge-model", default="sonnet", help="grader model (default sonnet)")
    parser.add_argument("--parallel", type=int, default=4, help="reviews to run at once (default 4)")
    parser.add_argument("--timeout", type=int, default=1800, help="seconds per review (default 1800)")
    parser.add_argument("--out", type=pathlib.Path, help="directory for reviews and grades (default: a new temp dir)")
    parser.add_argument("--keep", action="store_true", help="keep the replay clones for inspection")
    parser.add_argument("--dry-run", action="store_true", help="prepare the replays without calling a model")
    args = parser.parse_args()

    root = pathlib.Path(git("rev-parse", "--show-toplevel", cwd=EVALS_DIR).stdout.strip())
    cases = load_cases(args.cases)
    if args.changed:
        cases = select_changed(cases, changed_files(root, args.changed))
    if not cases:
        print("no cases selected")
        return 0
    for case in cases:
        ensure_commit(root, case["base"])
        ensure_commit(root, case["target"])

    out_dir = args.out or pathlib.Path(tempfile.gettempdir()) / "pr-review-evals" / datetime.datetime.now().strftime(
        "%Y%m%d-%H%M%S"
    )
    out_dir.mkdir(parents=True, exist_ok=True)
    log(f"{len(cases)} cases x {args.runs} runs, rules from {args.rules_ref or 'working tree'}, output in {out_dir}")

    jobs = [(case, run) for case in cases for run in range(1, args.runs + 1)]
    with concurrent.futures.ThreadPoolExecutor(max_workers=args.parallel) as pool:
        results = list(pool.map(lambda job: run_one(root, job[0], job[1], args, out_dir), jobs))
    (out_dir / "results.json").write_text(json.dumps(results, indent=2))
    if args.dry_run:
        return 0
    return 1 if summarize(cases, results, args) else 0


if __name__ == "__main__":
    sys.exit(main())
