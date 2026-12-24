#!/usr/bin/env python3
"""Tests of the Python tools of the spec: render.py and lint.py. Run by ./task spec-lint.

python bundle/spec/tools_test.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import check
import lint
import render

SPEC = """## 8  FIELDS
# the comment of a
a.b
  default   1
# the comment of the second rule of a
  rewrite   2
# the comment of c, above its header
c.d
  default   3
let x = 1
"""


def notes(rows):
    return ["".join(r["lines"]).strip() for r in rows if r["t"] == "note"]


class RenderTest(unittest.TestCase):
    def test_comment_belongs_to_what_is_below_it(self):
        sec = render.parse(SPEC)[0]
        fields = [it for it in sec["items"] if it["t"] == "field"]
        self.assertEqual(["a.b", "c.d"], [f["head"] for f in fields])
        self.assertEqual(["the comment of the second rule of a"], notes(fields[0]["rules"]))
        self.assertEqual(["the comment of c, above its header"], notes(fields[1]["rules"]))
        # the comment above the first header is before any field: a row of the section
        self.assertEqual(["the comment of a"], notes(sec["items"]))
        # the comment of a rule stands before the rule
        kinds = [r.get("kind", "note") for r in fields[0]["rules"]]
        self.assertEqual(["default", "note", "rewrite"], kinds)

    def test_field_type_reads_the_generated_facts(self):
        render.FIELD_FACTS.clear()
        render.FIELD_FACTS["a.*.b"] = {
            "paths": [{"path": "a.*.b", "type": "jobs.PauseStatus", "kind": "string", "enum": ["PAUSED", "UNPAUSED"]}]
        }
        self.assertEqual("jobs.PauseStatus (PAUSED, UNPAUSED)", render.field_type("a.*.b : enum?"))
        self.assertEqual("", render.field_type("let_name"))


class LintTest(unittest.TestCase):
    def facts(self, *paths):
        return {p: {"header": p, "paths": [{"path": p, "type": "string", "kind": "string"}]} for p in paths}

    def test_cycle_is_reported_with_its_chain(self):
        src = '## 8  FIELDS\nbundle.a\n  default   bundle.b\nbundle.b\n  default   bundle.a + "x"\nbundle.c\n  default   bundle.a\n'
        found = lint.cycle_findings(src, self.facts("bundle.a", "bundle.b", "bundle.c"), lint.definitions(src))
        self.assertEqual(1, len(found), found)
        self.assertEqual("cycle: bundle.a -> bundle.b -> bundle.a", found[0][1])

    def test_no_cycle_through_a_written_value_or_a_path_passed_to_a_function(self):
        src = (
            "## 8  FIELDS\nbundle.a\n  default   bundle.b@userconfig\nbundle.b\n  default   f(bundle)\n"
            "## 12  FUNCTIONS\nf(x) = x.c\n"
        )
        self.assertEqual(
            [], lint.cycle_findings(src, self.facts("bundle.a", "bundle.b", "bundle.c"), lint.definitions(src))
        )

    def test_value_and_parent_are_keywords(self):
        self.assertTrue(check.parses("value.x == parent.y", check.BUILTINS)[0])
        self.assertFalse(check.parses(". == 1", check.BUILTINS)[0])
        self.assertFalse(check.parses("parent", check.BUILTINS)[0])
        self.assertEqual(
            ["value is a keyword and cannot name a macro variable"], lint.context_misuse("xs.map(value, 1)", True)
        )
        self.assertEqual([], lint.context_misuse("{key: k, value: v}.value", False))


if __name__ == "__main__":
    unittest.main()
