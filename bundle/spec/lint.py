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
  keyword      value or parent as the name of a let, a function, a parameter or a macro variable, or
               used in a let or a function, which is on no field
  types        a header type that only says the Go type, a kept scalar type that is not the Go kind
               of every path of its header, a list of enum values where the Go type has its own
  verbs        a field with more than one of default, fill, rewrite, drop and managed
  tags         a managed field whose Go field is not tagged readonly or internal
  cycle        a cycle between rules through the paths they read, with the chain of fields

The types, the paths and the tags are Go's (gen_fields.json, written by interp.FieldsJSON). lint_allow.txt lists
the fields the verbs and tags checks allow, each with its reason. The tagged fields no managed rule is
on are printed as a warning, not a finding.

The exit status is 1 when there is a finding. -q prints only the findings.
"""

import json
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
        if (prev == "." and glued) or (nxt == ":" and prev in ("{", ",")):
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


# --- the schema facts of the config types (gen_fields.json) -------------------------------------------

FIELDS_JSON = Path(__file__).resolve().parent / "gen_fields.json"
ALLOW_FILE = Path(__file__).resolve().parent / "lint_allow.txt"
VALUE_KINDS = ("default", "fill", "rewrite", "drop", "managed")


def header_key(head):
    """A header as gen_fields.json names it: the path part, without blanks."""
    return re.sub(r"\s+", "", head.split(" : ")[0])


def header_types(src):
    """(line, key, type) for every field header that writes a type after ` : `."""
    out = []
    in_f = False
    head, start, open_braces = None, 0, 0
    for n, raw in enumerate(src.splitlines(), 1):
        line = raw.rstrip()
        s = line.strip()
        if line.startswith("## "):
            in_f = "FUNCTIONS" in line
            continue
        if in_f or not s or s.startswith("#"):
            continue
        if line[0] != " ":
            if s.startswith("let ") or re.match(r"^([A-Z]{1,2}\d+|net|fs|proc|in)\s", s):
                continue
            m = check.INLINE_RE.match(s)
            head, start = (m.group(1) if m else s), n
        elif open_braces > 0:
            head += " " + s
        else:
            continue
        open_braces = head.count("{") - head.count("}")
        if open_braces > 0:
            continue
        if " : " in head:
            out.append((start, header_key(head), head.split(" : ", 1)[1].strip()))
    return out


# The scalar kinds a header type stands for (LANG "Rule forms", spec section 1).
TYPE_KINDS = {
    "Str": "string",
    "Tmpl": "string",
    "Raw": "string",
    "int": "int",
    "int?": "int",
    "bool": "bool",
    "bool?": "bool",
    "float": "float",
    "enum": "string",
    "enum?": "string",
}


def type_findings(src, facts):
    """A header type is written only where it says what the Go type does not: Tmpl, Raw, a string the
    spec reads where Go has any, a list of enum values Go does not have, any for a pattern or for a
    value the spec reads in several shapes. A kept scalar type must be the kind of every path."""
    out = []
    for line, key, ty in header_types(src):
        f = facts.get(key)
        if f is None:
            out.append((line, f"types: no facts for header {key}: run ./task generate-spec"))
            continue
        kinds = sorted({p["kind"] for p in f.get("paths", [])})
        if not f.get("paths"):
            continue  # a pattern or a name that is no field of the config (a let, a reference root)
        enums = [p for p in f["paths"] if p.get("enum")]
        want = "string" if ty.startswith("enum(") else TYPE_KINDS.get(ty)
        if want:
            bad = [p["path"] for p in f["paths"] if p["kind"] not in (want, "any")]
            if bad:
                out.append((line, f"types: {key} : {ty} is not the Go kind of {', '.join(bad)} ({', '.join(kinds)})"))
                continue
        if ty.startswith("enum("):
            if enums:
                out.append(
                    (line, f"types: {key} : {ty}: the Go type {enums[0]['type']} lists its values; drop the type")
                )
            continue
        if ty in ("Tmpl", "Raw") or (ty == "Str" and kinds == ["any"]):
            continue
        if ty == "any" and kinds != ["any"]:
            continue
        out.append(
            (
                line,
                f"types: {key} : {ty} only says the Go type ({', '.join(sorted({p['type'] for p in f['paths']}))}); drop it",
            )
        )
    return out


def read_allow(path):
    """(check, field) -> reason, from the allowlist of the linter."""
    allow = {}
    if not path.exists():
        return allow
    for n, ln in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        ln = ln.strip()
        if not ln or ln.startswith("#"):
            continue
        parts = re.split(r"\s{2,}", ln, maxsplit=2)
        if len(parts) < 3 or not parts[2]:
            raise SystemExit(f"{path}:{n}: want `check  field  reason`, got {ln!r}")
        allow[(parts[0], parts[1])] = parts[2]
    return allow


def rule_paths(src, facts, kinds):
    """field path -> [(kind, line)] of the rules of the given kinds on headers that name config fields."""
    by = {}
    for line, head, kind in headers(src):
        if kind not in kinds:
            continue
        f = facts.get(header_key(head))
        if not f or f.get("pattern"):
            continue
        for p in f.get("paths", []):
            by.setdefault(p["path"], []).append((kind, line))
    return by


def verb_findings(src, facts, allow):
    """A field has one value verb (default, fill, rewrite, drop, managed): several are a finding
    unless the allowlist names the field. A rule on a pattern header (**) is not counted."""
    out, listed = [], set()
    for path, rs in sorted(rule_paths(src, facts, VALUE_KINDS).items()):
        if len(rs) < 2:
            continue
        if ("verbs", path) in allow:
            listed.add(path)
            continue
        out.append(
            (
                rs[1][1],
                f"verbs: {path} has {' and '.join(f'{k} (line {ln})' for k, ln in rs)}: one value verb per field, or an entry in {ALLOW_FILE.name}",
            )
        )
    for chk, path in sorted(allow):
        if chk == "verbs" and path not in listed:
            out.append((0, f"verbs: {ALLOW_FILE.name}: {path} has one value verb or none: drop the entry"))
    return out


def pattern_match(a, b):
    """Two paths of steps name the same field: a * stands for any key and any index."""
    if len(a) != len(b):
        return False
    return all(x == y or x in ("*", "[*]") or y in ("*", "[*]") for x, y in zip(a, b, strict=True))


def steps_of(path):
    return re.findall(r"\[\*\]|[^.\[\]]+", path)


def tag_findings(src, facts, tagged, allow):
    """A managed field is the CLI's: its Go field is tagged readonly or internal. Returns the
    findings, and the tagged fields no managed rule is on (a warning: the list, not a failure). The
    managed rule of a pattern header covers the internal fields its guard names (schema(value).internal)."""
    out, listed = [], set()
    managed = rule_paths(src, facts, ("managed",))
    tagged_steps = [(t, steps_of(t["path"])) for t in tagged]
    for path, rs in sorted(managed.items()):
        ps = steps_of(path)
        if any(pattern_match(ps, ts) and (t.get("readonly") or t.get("internal")) for t, ts in tagged_steps):
            continue
        if ("untagged", path) in allow:
            listed.add(path)
            continue
        out.append(
            (
                rs[0][1],
                f"tags: {path} has a managed rule and its Go field is not tagged readonly or internal (or an entry in {ALLOW_FILE.name})",
            )
        )
    for chk, path in sorted(allow):
        if chk == "untagged" and path not in listed:
            out.append((0, f"tags: {ALLOW_FILE.name}: {path} has no managed rule or is tagged: drop the entry"))
    generic_internal = (
        re.search(r"(?m)^resources\.\*\.\*\.\*\*\s*\n\s+managed\s.*schema\(value\)\.internal", src) is not None
    )
    warnings = []
    for t, ts in tagged_steps:
        if any(pattern_match(ts, steps_of(p)) for p in managed):
            continue
        if generic_internal and t.get("internal") and ts[0] == "resources" and len(ts) > 3:
            continue
        warnings.append(t["path"] + (" (internal)" if t.get("internal") else " (readonly)"))
    return out, warnings


def compact(paths):
    """The tagged fields without a managed rule, with the fields that many resource types share named once."""
    by_field = {}
    for p in paths:
        m = re.match(r"^resources\.([^.]+)\.\*\.(.*)$", p)
        if m:
            by_field.setdefault(m.group(2), []).append(m.group(1))
    out, done = [], set()
    for p in paths:
        m = re.match(r"^resources\.([^.]+)\.\*\.(.*)$", p)
        if m and len(by_field[m.group(2)]) > 3:
            if m.group(2) not in done:
                done.add(m.group(2))
                out.append(f"resources.*.*.{m.group(2)} ({len(by_field[m.group(2)])} types)")
            continue
        out.append(p)
    return out


# --- cycles between rules ---------------------------------------------------------------------------
#
# A rule reads the final value of every path it names, and the value of a field is final after its rules
# (spec section 0): the rules make a graph from each field to the fields it reads. The generator orders the
# rules it compiles by this graph and fails on a cycle; this is the same test on every rule, with the
# paths of the headers as the nodes. A field has two nodes: its value before the rewrite (input, default,
# fill, managed; what @resolved reads) and its final value (rewrite, drop, expand). A read of a map or
# a list reads every field below it, and a read below a field reads that field. A value written by a file
# (@userconfig) and a path computed at run time (at) are no edges.

PRE_KINDS = ("input", "default", "fill", "managed")
FINAL_KINDS = ("rewrite", "drop", "expand")
SKIP_ROOTS = check.NAMES | {"in"}


def scan(expr):
    """The paths an expression names, as (root, steps, accessor), and its calls, as (name, [arg tokens])."""
    try:
        toks = check.tokenize(expr)
    except check.ParseError:
        return [], []
    reads, calls, binders = [], [], set()
    for i, (kind, tok, _) in enumerate(toks):
        if kind == "id" and i >= 2 and toks[i - 1][1] == "(" and toks[i - 2][1] in check.MACROS:
            binders.add(tok)
    for i, (kind, tok, glued) in enumerate(toks):
        if kind != "id" or (i and toks[i - 1][1] == "." and glued):
            continue
        nxt = toks[i + 1][1] if i + 1 < len(toks) else None
        if nxt == "(":
            depth, j, args, cur = 0, i + 1, [], []
            while j < len(toks):
                t = toks[j][1]
                if t in ("(", "[", "{"):
                    depth += 1
                    if depth == 1:
                        j += 1
                        continue
                elif t in (")", "]", "}"):
                    depth -= 1
                    if depth == 0:
                        args.append(cur)
                        break
                elif t == "," and depth == 1:
                    args.append(cur)
                    cur = []
                    j += 1
                    continue
                cur.append(toks[j])
                j += 1
            calls.append((tok, args))
            continue
        if nxt == ":" and i and toks[i - 1][1] in ("{", ","):
            continue
        if tok in binders or re.fullmatch(r"[A-Z][A-Z0-9_]*", tok):
            continue
        steps, acc, j = [], None, i + 1
        while j < len(toks):
            t = toks[j][1]
            if t == "." and j + 1 < len(toks) and toks[j + 1][0] == "id" and toks[j + 1][2]:
                if j + 2 < len(toks) and toks[j + 2][1] == "(":
                    break  # a macro: the path before it is read whole
                steps.append(toks[j + 1][1])
                j += 2
            elif t == "." and j + 1 < len(toks) and toks[j + 1][1] == "*":
                steps.append("*")
                j += 2
            elif t == "[":
                depth, k = 0, j
                while k < len(toks):
                    depth += {"[": 1, "]": -1}.get(toks[k][1], 0)
                    if depth == 0:
                        break
                    k += 1
                steps.append("[*]" if [x[1] for x in toks[j + 1 : k]] == ["*"] else "*")
                j = k + 1
            elif t in ("@userconfig", "@resolved"):
                acc = t
                break
            else:
                break
        reads.append((tok, steps, acc))
    return reads, calls


def pure_path(arg):
    """The path an argument is, when it is one path and nothing else: (root, steps, accessor), else None."""
    if not arg or arg[0][0] != "id":
        return None
    text = " ".join(t[1] for t in arg)
    reads, calls = scan("".join(t[1] for t in arg))
    # the names in an index are not part of the path (key, a macro variable)
    reads = [r for r in reads if r[0] not in SKIP_ROOTS] if reads and reads[0][0] not in SKIP_ROOTS else reads
    if calls or len(reads) != 1 or reads[0][0] != arg[0][1]:
        return None
    return reads[0] if text else None


class Reads:
    """The config paths the expressions of a field read, with the lets and the functions inlined."""

    def __init__(self, defs, let_names):
        self.lets = {d[0]: d[3] for d in defs if d[4] == "let"}
        self.funcs = {d[0]: (d[2], d[3]) for d in defs if d[4] == "function"}
        self.let_names = let_names

    def of(self, expr, field, bound=None, depth=0):
        """(steps, accessor) of every config path expr reads, for the rule of the field (a list of steps)."""
        out = []
        if depth > 12:
            return out
        bound = bound or {}
        reads, calls = scan(expr)
        # a path passed to a function of the spec is passed as the path: the body reads its fields, not
        # its final value (LANG "Reads")
        for name, args in calls:
            if name in self.funcs:
                for arg in args:
                    pp = pure_path(arg)
                    if pp in reads:
                        reads.remove(pp)
        for root, steps, acc in reads:
            if root in bound:
                b = bound[root]
                if b is not None:
                    out.append((b[0] + steps, acc or b[1]))
                continue
            if root == "parent" and field:
                out.append((field[:-1] + steps, acc))
            elif root == "res" and field and len(field) >= 3:
                out.append((field[:3] + steps, acc))
            elif root == "task" and field and "tasks" in field:
                t = len(field) - 1 - field[::-1].index("tasks")
                out.append((field[: t + 2] + steps, acc))
            elif root in SKIP_ROOTS or root in EFFECTS:
                continue
            elif root in self.lets or (steps and root + "." + steps[0] in self.lets):
                name = root if root in self.lets else root + "." + steps[0]
                if acc != "@userconfig":
                    out.extend(self.of(self.lets[name], field, None, depth + 1))
            elif root in ROOTS:
                if root in GROUP_ROOTS:
                    out.append((["resources", root, *steps], acc))
                else:
                    out.append(([root, *steps], acc))
        for name, args in calls:
            if name not in self.funcs:
                continue
            params, body = self.funcs[name]
            binding = {}
            for k, prm in enumerate(params):
                arg = args[k] if k < len(args) else []
                pp = pure_path(arg)
                if pp is None:
                    binding[prm] = None
                    continue
                sub = self.of("".join(t[1] for t in arg), field, bound, depth + 1)
                binding[prm] = sub[0] if len(sub) == 1 else None
            out.extend(self.of(body, None, binding, depth + 1))
        return out


GROUP_ROOTS = set()


def cycle_findings(src, facts, defs):
    """A cycle between rules, with the chain of fields, as the generator reports one at generate time."""
    GROUP_ROOTS.update(
        re.findall(r'"([a-z_]+)"', (re.search(r"(?m)^let resource_groups = (.*)$", src) or [None, ""])[1])
    )
    let_names = {d[0] for d in defs if d[4] == "let"}
    reads = Reads(defs, let_names)
    texts = {line: text for line, kind, text in check.rules(src) if kind != "let"}
    nodes, edges, where = set(), {}, {}
    for line, head, kind in headers(src):
        if kind not in PRE_KINDS and kind not in FINAL_KINDS:
            continue
        f = facts.get(header_key(head))
        if not f or f.get("pattern") or line not in texts:
            continue
        exprs = expressions(kind, texts[line])
        stage = "pre" if kind in PRE_KINDS else "final"
        for p in f.get("paths", []):
            node = (p["path"], stage)
            nodes.add(node)
            where.setdefault(node, line)
            field = steps_of(p["path"])
            for e in exprs:
                for steps, acc in reads.of(e, field):
                    if acc == "@userconfig":
                        continue
                    edges.setdefault(node, set()).add((tuple(steps), "pre" if acc == "@resolved" else "final"))
    paths = {}
    for n in nodes:
        paths.setdefault(n[0], set()).add(n[1])
    for path, stages in paths.items():
        if "final" in stages and "pre" in stages:
            edges.setdefault((path, "final"), set()).add((tuple(steps_of(path)), "pre"))
    steps_by_path = {p: steps_of(p) for p in paths}
    graph = {}
    for node, targets in edges.items():
        out = set()
        for steps, stage in targets:
            # the fields at the path or below it (a read of a map or a list reads the final value of every
            # field below it); else the nearest field above it, whose value holds the path
            hits = [
                (p, ps)
                for p, ps in steps_by_path.items()
                if len(ps) >= len(steps) and pattern_match(list(steps), ps[: len(steps)])
            ]
            if not hits:
                above = [
                    (p, ps)
                    for p, ps in steps_by_path.items()
                    if len(ps) < len(steps) and pattern_match(list(steps[: len(ps)]), ps)
                ]
                deepest = max((len(ps) for _, ps in above), default=0)
                hits = [(p, ps) for p, ps in above if len(ps) == deepest]
            for path, ps in hits:
                want = "final" if len(steps) < len(ps) else stage
                target = (path, want) if (path, want) in nodes else (path, "pre" if want == "final" else "final")
                if target in nodes:
                    out.add(target)
        graph[node] = out
    out, seen = [], set()
    for chain in find_cycles(graph):
        key = frozenset(chain)
        if key in seen:
            continue
        seen.add(key)
        text = " -> ".join(
            f"{p}{'@resolved' if st == 'pre' and (p, 'final') in nodes else ''}" for p, st in [*chain, chain[0]]
        )
        out.append((where.get(chain[0], 0), f"cycle: {text}"))
    return out


def find_cycles(graph):
    """One cycle per strongly connected component of the graph that has one, as a list of nodes."""
    index, low, stack, on, comps, counter = {}, {}, [], set(), [], [0]

    def strong(v):
        index[v] = low[v] = counter[0]
        counter[0] += 1
        stack.append(v)
        on.add(v)
        for w in sorted(graph.get(v, ())):
            if w not in index:
                strong(w)
                low[v] = min(low[v], low[w])
            elif w in on:
                low[v] = min(low[v], index[w])
        if low[v] == index[v]:
            comp = []
            while True:
                w = stack.pop()
                on.discard(w)
                comp.append(w)
                if w == v:
                    break
            comps.append(comp)

    sys.setrecursionlimit(10000)
    for v in sorted(graph):
        if v not in index:
            strong(v)
    out = []
    for comp in comps:
        members = set(comp)
        if len(comp) == 1 and comp[0] not in graph.get(comp[0], ()):
            continue
        # a path from the first node back to it inside the component
        start = min(comp)
        prev, queue = {start: None}, [start]
        found = None
        while queue and found is None:
            v = queue.pop(0)
            for w in sorted(graph.get(v, ())):
                if w == start:
                    found = v
                    break
                if w in members and w not in prev:
                    prev[w] = v
                    queue.append(w)
        chain = []
        while found is not None:
            chain.append(found)
            found = prev[found]
        out.append(chain[::-1])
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
    warnings = []
    if not FIELDS_JSON.exists():
        report(0, f"types: {FIELDS_JSON} is missing: run ./task generate-spec")
    else:
        data = json.loads(FIELDS_JSON.read_text(encoding="utf-8"))
        facts = {h["header"]: h for h in data["headers"]}
        allow = read_allow(ALLOW_FILE)
        findings.extend(type_findings(src, facts))
        findings.extend(verb_findings(src, facts, allow))
        tags, warnings = tag_findings(src, facts, data["tagged"], allow)
        findings.extend(tags)
        findings.extend(cycle_findings(src, facts, defs))
    return n_rules, len(defs), sorted(findings), warnings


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
    n_rules, n_defs, findings, warnings = lint(path, expected)
    for line, text in findings:
        print(f"{path}:{line}: {text}" if line else text)
    if warnings:
        print(
            f"warning: {len(warnings)} fields tagged readonly or internal in Go have no managed rule: "
            + ", ".join(compact(warnings))
        )
    if not quiet or findings:
        print(f"{path}: {n_rules} rules, {n_defs} lets and functions, {len(findings)} findings")
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main())
