#!/usr/bin/env python3
"""Lint a .dspec file: what the spec itself must satisfy before any engine reads it.

    lint.py [-q] FILE [EXPECTED_GO]

Checks, each reported as `FILE:LINE: text`:

  executable   a rule, a let or a function that does not parse (check.py), or that rests on a let or
               a function that does not: every rule of the spec is executable
  undefined    a name in an expression that is no let, no parameter, no macro variable, no context
               name and no root of the config
  unused       a let or a function that no rule, let, function or clause of the kernel refers to
  duplicate    a let or a function defined twice
  one-rule     two input, rewrite, expand or managed rules under one header; a managed rule next to
               a default, fill or rewrite under one header (spec §13)
  marker       a Δ marker of the expected-differences table (corpus/expected.go) that the spec does
               not have, or a Δ marker of the spec that the table does not have: every difference
               has a compatibility class

The exit status is 1 when there is a finding. -q prints only the findings.
"""

import re
import sys
from pathlib import Path

import check

# The roots of the config (the fields of config.Root), and the values an effect gives (spec §6).
ROOTS = set(
    """bundle include permissions presets resources run_as sync targets environments variables workspace
    artifacts experimental scripts python locations""".split()
)
EFFECTS = {"user", "git", "host", "var"}
SINGLE = ("input", "rewrite", "expand", "managed")
MARKER_RE = re.compile(r"Δ\d+[a-z]?")


def expressions(kind, text):
    """The expression texts of one rule: body, when clause, at clause and message holes."""
    body = " ".join(check.split_tail(ln) for ln in text.split("\n")).strip()
    out = []
    if kind == "check":
        ms = list(re.finditer(r"\sat\s", body))
        if ms:
            out.append(body[ms[-1].end() :].strip())
            body = body[: ms[-1].start()].strip()
    m = re.search(r"\bwhen\b", body)
    if m:
        out.append(body[m.end() :].strip())
        body = body[: m.start()].strip()
    if kind == "alias":
        body = ""
    if body:
        out.append(body)
    out.extend(h.strip() for h in check.message_holes(text))
    return out


def names(expr):
    """The names an expression reads as the root of a path or as a let, with the calls it makes."""
    try:
        toks = check.tokenize(expr)
    except check.ParseError:
        return set(), set()
    roots, calls = set(), set()
    # binders are the macro variables in scope, each with the paren depth it was bound at
    binders, depth = [], 0
    for i, (kind, tok, glued) in enumerate(toks):
        prev = toks[i - 1][1] if i else None
        nxt = toks[i + 1][1] if i + 1 < len(toks) else None
        if tok == "(":
            depth += 1
        elif tok == ")":
            depth -= 1
            binders = [b for b in binders if b[1] <= depth]
        if kind != "id":
            continue
        if prev == "." and glued:
            if nxt == "(" and tok in check.MACROS and i + 2 < len(toks) and toks[i + 2][0] == "id":
                binders.append((toks[i + 2][1], depth + 1))
            continue
        if nxt == "(":
            calls.add(tok)
            continue
        if nxt == ":" and prev in ("{", ","):
            continue  # the key of a map literal
        if tok in check.NAMES or tok == "in" or re.fullmatch(r"[A-Z][A-Z0-9_]*", tok):
            continue
        if any(b[0] == tok for b in binders):
            continue
        roots.add(tok)
    return roots, calls


def context_misuse(expr, in_rule):
    """The uses of the keywords value and parent (check.CONTEXT) that the language rejects: as the name
    of a macro variable, and, outside a rule, at all (a let or a function is on no field)."""
    try:
        toks = check.tokenize(expr)
    except check.ParseError:
        return []
    out = []
    for i, (kind, tok, glued) in enumerate(toks):
        if kind != "id" or tok not in check.CONTEXT:
            continue
        prev = toks[i - 1][1] if i else None
        nxt = toks[i + 1][1] if i + 1 < len(toks) else None
        if prev == "." and glued or nxt == ":" and prev in ("{", ","):
            continue  # a field named value (variables.*.value, a tag's value) or the key of a map literal
        if i >= 2 and toks[i - 1][1] == "(" and toks[i - 2][1] in check.MACROS:
            out.append(f"{tok} is a keyword and cannot name a macro variable")
        elif not in_rule:
            out.append(f"{tok} is the field of a rule; a let or a function is on no field")
    return out


def definitions(src):
    """(name, line, params, body) for every let and function, in file order."""
    out = []
    in_f = False
    cur = None
    for n, raw in enumerate(src.splitlines(), 1):
        line = raw.rstrip()
        s = line.strip()
        if line.startswith("## "):
            in_f = "FUNCTIONS" in line
            cur = None
            continue
        if not s or s.startswith("#"):
            cur = None
            continue
        if line[0] != " ":
            cur = None
            if s.startswith("let "):
                name, _, expr = s[4:].partition("=")
                cur = [name.strip(), n, [], expr.strip(), "let"]
                out.append(cur)
            elif in_f:
                m = check.FUNC_DEF_RE.match(s)
                if m and m.group(3):
                    params = [p.strip() for p in (m.group(2) or "()")[1:-1].split(",") if p.strip()]
                    cur = [m.group(1), n, params, m.group(4), "function"]
                    out.append(cur)
        elif cur and s.startswith(cur[0] + "("):
            cur = None  # an example line
        elif cur:
            cur[3] += " " + s
    return out


def headers(src):
    """(line, header, kind) for every rule, the header as written."""
    out = []
    head = None
    open_braces = 0
    for n, raw in enumerate(src.splitlines(), 1):
        line = raw.rstrip()
        s = line.strip()
        if not s or s.startswith("#"):
            continue
        if line[0] != " ":
            if s.startswith("let ") or re.match(r"^([A-Z]{1,2}\d+|net|fs|proc|in)\s", s) or line.startswith("## "):
                head = None
                continue
            m = check.INLINE_RE.match(s)
            head = (m.group(1) if m else s).split(" : ")[0].strip()
            open_braces = head.count("{") - head.count("}")
            if m:
                out.append((n, head, m.group(2)))
            continue
        if open_braces > 0:
            head += s.split(" : ")[0].strip()
            open_braces = head.count("{") - head.count("}")
            continue
        m = check.KIND_RE.match(s)
        if m and head:
            out.append((n, head, m.group(1)))
    return out


def lint(path, expected_go=None):
    src = Path(path).read_text(encoding="utf-8")
    findings = []

    def report(line, text):
        findings.append((line, text))

    ok, known = check.statuses(src)
    for word in sorted(ROOTS & check.CONTEXT):
        report(0, f"keyword: {word} is a root of the config and a keyword of the language")
    defs = definitions(src)
    let_names = {d[0] for d in defs if d[4] == "let"}
    # a let may be a path (sync.root): its first name is a root that the let defines
    let_roots = {n.split(".")[0] for n in let_names}
    allowed = ROOTS | EFFECTS | let_names | let_roots

    used = set()
    n_rules = 0
    for line, kind, text in check.rules(src):
        if kind == "let":
            continue
        n_rules += 1
        st, why = check.rule_status(kind, text, ok, known)
        if st != "X":
            report(line, f"executable: {kind} rule is not executable: {why}")
            continue
        # the annotations of a diagnostic stand on a rule that reports one
        reports = any(
            check.SEV_RE.search(check.STOP_RE.sub("", check.NOLOC_RE.sub("", check.NOPATH_RE.sub("", ln))))
            for ln in text.split("\n")
        )
        for name, found in (
            ("path: none", check.NOPATH_RE.search(text)),
            ("location: none", check.NOLOC_RE.search(text)),
            ("stop:", (m := check.STOP_RE.search(text)) and m.group(1) != "last"),
            ("detail:", re.search(r"\s{2,}detail:(\s|$)", text)),
        ):
            if found and not reports:
                report(line, f"annotation: {name} on a {kind} rule that has no message")
        for expr in expressions(kind, text):
            for why in context_misuse(expr, True):
                report(line, f"keyword: {why}")
            roots, calls = names(expr)
            used |= roots | calls
            for r in sorted(roots - allowed):
                report(line, f"undefined: {r} is no let, parameter, macro variable or root of the config")
    for name, line, params, body, what in defs:
        if not ok.get(name, True):
            report(line, f"executable: {what} {name} does not parse, or rests on a let or a function that does not")
        for word in [name, *params]:
            if word in check.CONTEXT:
                report(line, f"keyword: {word} is a keyword and cannot name a {what} or a parameter")
        for why in context_misuse(body, False):
            report(line, f"keyword: {why} ({what} {name})")
        roots, calls = names(body)
        used |= {x for x in roots | calls if x != name}
        for r in sorted(roots - allowed - set(params)):
            report(line, f"undefined: {r} in {what} {name} is no let, parameter, macro variable or root of the config")
    # a let that is a path is used through its path; the kernel reads a name that a numbered clause or
    # an effect line of the spec names (merge_class_of in N2, git_ok in §6)
    body_text = "\n".join(t for _, k, t in check.rules(src)) + "\n" + "\n".join(d[3] for d in defs)
    prose = "\n".join(ln for ln in src.splitlines() if re.match(r"^([A-Z]{1,2}\d+|net|fs|proc|in)\s| {4,}\S", ln))
    seen = {}
    for name, line, _, _, what in defs:
        if name in seen:
            report(line, f"duplicate: {what} {name} is also defined at line {seen[name]}")
        seen.setdefault(name, line)
        if name not in used and not check.uses(body_text, name) and not check.uses(prose, name):
            report(line, f"unused: {what} {name}")

    by_head = {}
    for line, head, kind in headers(src):
        by_head.setdefault(head, []).append((line, kind))
    for head, rs in by_head.items():
        kinds = [k for _, k in rs]
        for k in SINGLE:
            if kinds.count(k) > 1:
                lines = [str(ln) for ln, kk in rs if kk == k]
                report(int(lines[1]), f"one-rule: {head} has {kinds.count(k)} {k} rules (lines {', '.join(lines)})")
        if "managed" in kinds and any(k in kinds for k in ("default", "fill", "rewrite")):
            line = next(ln for ln, k in rs if k == "managed")
            report(line, f"one-rule: {head} is managed and has a default, fill or rewrite")

    if expected_go and Path(expected_go).exists():
        spec_markers = set(MARKER_RE.findall(src))
        table_markers = set()
        for n, ln in enumerate(Path(expected_go).read_text(encoding="utf-8").splitlines(), 1):
            m = re.search(r'marker:\s*"(Δ\d+[a-z]?)"', ln)
            if m:
                table_markers.add(m.group(1))
            if m and m.group(1) not in spec_markers:
                findings.append((0, f"marker: {expected_go}:{n}: {m.group(1)} is not in the spec"))
        for n, ln in enumerate(src.splitlines(), 1):
            for marker in MARKER_RE.findall(ln):
                if marker not in table_markers:
                    report(n, f"marker: {marker} has no entry with a compatibility class in {expected_go}")
    return n_rules, len(defs), sorted(findings)


def main():
    args = sys.argv[1:]
    quiet = bool(args) and args[0] == "-q"
    if quiet:
        args = args[1:]
    if not args:
        print(__doc__, file=sys.stderr)
        return 2
    path = args[0]
    here = Path(__file__).resolve().parent
    expected = args[1] if len(args) > 1 else str(here / "corpus" / "expected.go")
    n_rules, n_defs, findings = lint(path, expected)
    for line, text in findings:
        print(f"{path}:{line}: {text}" if line else text)
    if not quiet or findings:
        print(f"{path}: {n_rules} rules, {n_defs} lets and functions, {len(findings)} findings")
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main())
