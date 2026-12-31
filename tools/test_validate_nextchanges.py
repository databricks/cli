#!/usr/bin/env python3
import os
import pathlib
import subprocess
import tempfile
import unittest
from unittest import mock

import validate_nextchanges as v

SECTIONS = ("cli", "bundles")


def entry(text, *prs):
    links = ", ".join(f"[#{pr}](https://github.com/databricks/cli/pull/{pr})" for pr in prs)
    return f"* {text}. ({links})\n"


class TestPrAttribution(unittest.TestCase):
    """PR attribution in a scratch repo, validated as CI checks out a PR and then main."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = pathlib.Path(tmp.name)
        # Keep the developer's git config (signing, hooks) and the caller's repository
        # (a git hook's GIT_DIR, GIT_INDEX_FILE, ...) away from the scratch repo, for
        # these commits and for the validator's own git calls.
        env = mock.patch.dict(os.environ, {"GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull})
        env.start()
        self.addCleanup(env.stop)
        for name in (
            "GIT_DIR",
            "GIT_WORK_TREE",
            "GIT_INDEX_FILE",
            "GIT_OBJECT_DIRECTORY",
            "GIT_ALTERNATE_OBJECT_DIRECTORIES",
            "GIT_COMMON_DIR",
        ):
            os.environ.pop(name, None)
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.name", "test")
        self.git("config", "user.email", "test@example.com")
        self.write("version", "1.0.0\n")
        self.write("cli/entry.md", entry("Add a thing", 5))
        self.commit("Add a thing (#5)")
        self.git("checkout", "-q", "-b", "pr")

    def git(self, *args):
        subprocess.run(["git", *args], cwd=self.root, check=True, capture_output=True)

    def write(self, rel, text):
        path = self.root / v.CHANGELOG_DIR / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")

    def commit(self, message):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", message)

    def move(self, new):
        (self.root / v.CHANGELOG_DIR / new).parent.mkdir(parents=True, exist_ok=True)
        self.git("mv", f"{v.CHANGELOG_DIR}/cli/entry.md", f"{v.CHANGELOG_DIR}/{new}")

    def problems(self, fallback_pr, base_ref):
        found = v.find_problems(self.root / v.CHANGELOG_DIR, SECTIONS, True, fallback_pr, base_ref, self.root)
        return [message for _, message in found]

    def problems_on_pr(self, branch="pr", base="main"):
        """CI on PR #9: HEAD is the merge of the PR's branch into its base, which exists
        only as origin/<base>, as in CI's checkout."""
        self.git("checkout", "-q", "--detach", base)
        self.git("merge", "-q", "--no-ff", "--no-edit", branch)
        self.git("update-ref", f"refs/remotes/origin/{base}", base)
        self.git("branch", "-q", "-D", base)
        problems = self.problems("9", base)
        self.git("branch", "-q", base, f"origin/{base}")
        self.git("update-ref", "-d", f"refs/remotes/origin/{base}")
        return problems

    def problems_after_squash(self):
        """CI on main once PR #9 squash-merged."""
        self.git("checkout", "-q", "main")
        self.git("merge", "-q", "--squash", "pr")
        self.git("commit", "-q", "-m", "Change (#9)")
        return self.problems(None, None)

    def assert_move_keeps_the_pr_that_added_the_entry(self, new):
        self.move(new)
        self.commit("Move the entry")
        self.assertEqual(self.problems_on_pr(), [])
        self.assertEqual(self.problems_after_squash(), [])
        self.assertEqual(v.infer_expected_pr(self.root / v.CHANGELOG_DIR / new, None, None, self.root), "5")

    def test_move_to_another_section(self):
        self.assert_move_keeps_the_pr_that_added_the_entry("bundles/entry.md")

    def test_rename_in_its_section(self):
        self.assert_move_keeps_the_pr_that_added_the_entry("cli/renamed.md")

    def test_rename_to_a_name_git_quotes(self):
        self.assert_move_keeps_the_pr_that_added_the_entry("cli/café.md")

    def test_move_of_an_entry_added_without_a_pr(self):
        self.git("checkout", "-q", "main")
        self.write("cli/direct.md", entry("Add a direct thing", 4))
        self.commit("Add a direct thing")
        self.git("checkout", "-q", "-B", "pr")
        self.git("mv", f"{v.CHANGELOG_DIR}/cli/direct.md", f"{v.CHANGELOG_DIR}/cli/renamed.md")
        self.commit("Rename the direct entry")
        self.assertEqual(self.problems_on_pr(), [])
        self.assertEqual(self.problems_after_squash(), [])

    def test_unstaged_move_keeps_the_pr_that_added_the_entry(self):
        (self.root / v.CHANGELOG_DIR / "bundles").mkdir()
        (self.root / v.CHANGELOG_DIR / "cli/entry.md").rename(self.root / v.CHANGELOG_DIR / "bundles/entry.md")
        self.assertEqual(self.problems("9", "main"), [])

    def test_copy_keeps_the_pr_that_added_the_entry(self):
        self.write("bundles/entry.md", entry("Add a thing", 5))
        self.commit("Copy the entry")
        self.assertEqual(self.problems_on_pr(), [])
        self.assertEqual(self.problems_after_squash(), [])

    def test_move_and_edit_needs_the_moving_pr(self):
        self.move("bundles/entry.md")
        self.write("bundles/entry.md", entry("Add a better thing", 5))
        self.commit("Move and reword the entry")
        expected = ["trailing PR link #5 must include the PR that added this fragment (#9)"]
        self.assertEqual(self.problems_on_pr(), expected)
        self.assertEqual(self.problems_after_squash(), expected)

    def test_stacked_pr_keeps_the_lower_prs_entry(self):
        self.write("cli/lower.md", entry("Lower change", 7))
        self.commit("Lower change")
        self.git("checkout", "-q", "-b", "upper")
        self.write("cli/upper.md", entry("Upper change", 9))
        self.commit("Upper change")
        self.assertEqual(self.problems_on_pr("upper", "pr"), [])

    def test_stacked_pr_rewording_the_lower_prs_entry_at_a_name_git_quotes(self):
        self.write("cli/café.md", entry("Lower change", 7))
        self.commit("Lower change")
        self.git("checkout", "-q", "-b", "upper")
        self.write("cli/café.md", entry("Better lower change", 7))
        self.commit("Reword the lower change")
        self.assertEqual(self.problems_on_pr("upper", "pr"), [])

    def test_stacked_pr_keeps_the_lower_prs_entry_once_it_squash_merged(self):
        self.write("cli/lower.md", entry("Lower change", 7))
        self.commit("Lower change")
        self.git("checkout", "-q", "-b", "upper")
        self.write("cli/upper.md", entry("Upper change", 9))
        self.commit("Upper change")
        self.git("checkout", "-q", "main")
        self.git("merge", "-q", "--squash", "pr")
        self.commit("Lower change (#7)")
        self.git("checkout", "-q", "upper")
        self.assertEqual(self.problems("9", "main"), [])
        self.assertEqual(self.problems_on_pr("upper", "main"), [])

    def test_stacked_pr_keeps_an_entry_the_lower_pr_moved_and_reworded(self):
        self.move("bundles/entry.md")
        self.commit("Move the entry")
        self.write("bundles/entry.md", entry("Add a better thing", 7))
        self.commit("Reword the entry")
        self.git("checkout", "-q", "-b", "upper")
        self.write("cli/upper.md", entry("Upper change", 9))
        self.commit("Upper change")
        self.assertEqual(self.problems_on_pr("upper", "pr"), [])

    def test_stale_origin_base_keeps_entries_merged_since(self):
        self.git("update-ref", "refs/remotes/origin/main", "main")
        self.git("checkout", "-q", "main")
        self.write("cli/later.md", entry("Add a later thing", 6))
        self.commit("Add a later thing (#6)")
        self.git("checkout", "-q", "-B", "pr")
        self.assertEqual(self.problems("9", "main"), [])
        self.git("mv", f"{v.CHANGELOG_DIR}/cli/later.md", f"{v.CHANGELOG_DIR}/cli/renamed.md")
        self.commit("Rename the later entry")
        self.assertEqual(self.problems("9", "main"), [])

    def test_stacked_pr_over_a_lower_branch_amended_since_its_push(self):
        self.write("cli/lower.md", entry("Lower change", 7))
        self.commit("Lower change")
        self.git("update-ref", "refs/remotes/origin/pr", "pr")
        self.write("cli/extra.md", entry("Extra lower change", 7))
        self.git("add", "-A")
        self.git("commit", "-q", "--amend", "--no-edit")
        self.git("checkout", "-q", "-b", "upper")
        self.write("cli/upper.md", entry("Upper change", 9))
        self.commit("Upper change")
        self.assertEqual(self.problems("9", "pr"), [])

    def test_stale_origin_base_does_not_vouch_for_an_entry_dropped_since(self):
        self.git("update-ref", "refs/remotes/origin/main", "main")
        self.git("checkout", "-q", "main")
        self.git("rm", "-q", f"{v.CHANGELOG_DIR}/cli/entry.md")
        self.commit("Drop the released entry (#6)")
        self.git("checkout", "-q", "-B", "pr")
        self.write("bundles/entry.md", entry("Add a thing", 5))
        self.commit("Add the entry again")
        self.assertEqual(
            self.problems("9", "main"), ["trailing PR link #5 must include the PR that added this fragment (#9)"]
        )


if __name__ == "__main__":
    unittest.main()
