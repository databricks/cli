# pr-review evals

These evals check that the `pr-review` skill, together with `AGENTS.md` and the rules in `.agents/rules/`, still raises findings that maintainers raised on real PRs. Run them when you change a rule or the skill, so an edit doesn't quietly lose a finding that another rule depended on.

Each case is a PR at the commit a maintainer reviewed. `run.py` replays the case without the maintainer's comments, runs the `pr-review` skill in a headless Claude Code session, and asks a second session to grade the review against each expected finding.

## Running

```sh
# Every case, 3 reviews each, with the rules in this checkout.
uv run -p ">=3.12" --no-project python .agents/evals/pr-review/run.py

# Only cases whose rules changed since origin/main.
uv run -p ">=3.12" --no-project python .agents/evals/pr-review/run.py --changed

# One case, with the rules as they are on main, to get a baseline.
uv run -p ">=3.12" --no-project python .agents/evals/pr-review/run.py pr8598 --rules-ref origin/main
```

A finding passes when at least two thirds of the runs raise it. The script prints hits per finding, the average number of inline comments per review (a noise signal), and the cost. Reviews and grades go to a temp directory, or to `--out`.

Each review costs about as much as a real PR review, so a full run adds up quickly. Use `--changed` or name cases while you iterate.

`--changed` runs every case when `AGENTS.md`, the skill or `.claude/` changes. Otherwise it runs the cases whose expectations name a changed rule file.

## How a replay works

- Each run gets a throwaway `git clone --shared` checked out at `target`. Its only refs are `main` and `origin/main`, both pointing at `base`. The merged PR, which contains the fixes, isn't reachable by ref, so the reviewer can't see how the comments were addressed.
- `AGENTS.md`, `.agents/` and `.claude/` come from this checkout, or from `--rules-ref`. That way the reviewer reads the rules under test, not the ones from the reviewed commit. `.agents/evals/` is left out, because it holds the expected findings. The copied files are hidden from `git status` and `git diff`, so the checkout looks clean.
- The reviewer runs with project settings only, no MCP servers, and read-only tools. Network, `gh`, `go` and `./task` are denied.

## Adding a case

Start from a review comment that asks for a change that would apply to other PRs too, not just this one. A good case has these properties:

- The PR introduced the problem. It isn't pre-existing code next to the change.
- The author fixed it, or the thread shows the comment was right.
- A reviewer can find it from the diff and the repository, without context from Slack or a design doc.
- It tests a rule. If no rule covers it yet, the case is the reason to write one: run it on `main` first and confirm it fails.

Create `cases/pr<number>-<first 10 characters of target>/case.toml`:

```toml
pr = 8598
title = "Add databricks air init"
base = "<merge base of target with main>"  # git merge-base <target> origin/main
target = "<the commit the maintainer reviewed>"

[[expect]]
id = "no-recursive-execute"
rule = ".agents/rules/cobra-commands.md"  # the rule that covers it, or "" for none yet
path = "cmd/air/init.go"
lines = [119, 139]
finding = """
What a correct review must say, about which code, and which fix it must ask for.
Say what doesn't count, such as only asking for a comment.
"""
source = "<link to the review comment>"
```

Use full commit SHAs. GitHub serves PR commits by SHA even after a force push, so `run.py` fetches missing commits from `origin`.

One case can hold several expectations for the same commit. They share the cost of a review.

Write `finding` for the grader. Name the code and the fix, and say what a near miss looks like.

When you add a rule written from one case, add a second case for the same rule from a different PR when one exists. It shows whether the rule generalizes or only fits the PR it was written from.
