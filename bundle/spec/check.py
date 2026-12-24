#!/usr/bin/env python3
"""Decide which rules of a .dspec file are executable.

A rule is executable when its expression (and its `when` guard) parses with the
grammar in LANG.md and calls only known functions. Anything else is English.

Usage: check.py FILE...        prints one line per rule: X|E  line  kind  text
       check.py -s FILE...     summary only
"""

import itertools
import re
import sys
from pathlib import Path

KINDS = ["input", "default", "fill", "rewrite", "expand", "drop", "managed", "check", "alias", "let"]
KIND_RE = re.compile(r"^(%s)\b\s*(.*)$" % "|".join(KINDS[:-1]))
INLINE_RE = re.compile(r"^(.*?\S)\s{2,}(%s)\b\s*(.*)$" % "|".join(KINDS[:-1]))
DELTA_RE = re.compile(r"\s*Δ\d+")
DEFER_RE = re.compile(r"\s*deferred:\s*(skip|keep)")
PHASE_RE = re.compile(r"\s*phase:\s*(plan|validate)\b")
BOTH_RE = re.compile(r"\s*both:\s*old\b")
NOPATH_RE = re.compile(r"\s*path:\s*none\b")
NOLOC_RE = re.compile(r"\s*location:\s*none\b")
STOP_RE = re.compile(r"\s*stop:\s*(entry|user|root|last)\b")
PYTHON_RE = re.compile(r"\s*python:\s*skip\b")
EXC_RE = re.compile(r"\s*\(§10 E\d+\)")
SEV_RE = re.compile(r"\s{2,}([EWR])(?=\s|$)(.*)$")

BUILTINS = set(
    """is_present has_ref is_pure_ref refs segments len keys values flag env under is_abs rel abs dir
    base slash read exists stat glob to_json is_map is_list is_string contains starts_with
    ends_with matches lower upper split join base64 satisfies min max sort unique cluster_get
    type_of first_present first_nonzero count sum is_kind
    at flatten replace trim ancestors file_of to_map version command schema merge
    fail failed reason list_by_name cli_version cli_is_dev from_json ref_sites refs_in strip_marks text
    valid_glob latest_wheels script_exit defs file_resources parse byte_len content_type is_os_abs os loc path_of""".split()
)
MACROS = {"all", "exists", "exists_one", "filter", "map", "flat_map", "closure"}
# value and parent are the context names of the field a rule is on: its own value, and parent.x a field
# next to it. They are keywords: no root of the config, let, parameter or macro variable has either name.
CONTEXT = {"value", "parent"}
NAMES = {"res", "key", "group", "task", "field", "each", "true", "false", "absent", "null"} | CONTEXT

TOKEN_RE = re.compile(
    r"""\s*(?:
      (?P<str>"[^"]*")
    | (?P<num>\d+(?:\.\d+)?)
    | (?P<op>\|\||&&|==|!=|<=|>=|\?\?|@userconfig|@resolved|[-+*/<>!?:.,()\[\]{}])
    | (?P<id>[A-Za-z_][A-Za-z0-9_]*)
    )""",
    re.VERBOSE,
)


class ParseError(Exception):
    pass


def tokenize(s):
    out, i = [], 0
    s = s.rstrip()
    while i < len(s):
        m = TOKEN_RE.match(s, i)
        if not m or m.end() == i:
            raise ParseError(f"bad char at {i}: {s[i : i + 12]!r}")
        kind = m.lastgroup
        tok = m.group(kind)
        # adjacency matters: "a b" (two bare words) is prose, "a.b" is a path
        glued = m.start(kind) == i
        out.append((kind, tok, glued))
        i = m.end()
    return out


class Parser:
    def __init__(self, toks, funcs):
        self.t, self.i, self.funcs = toks, 0, funcs

    def peek(self, k=0):
        return self.t[self.i + k][1] if self.i + k < len(self.t) else None

    def kind(self):
        return self.t[self.i][0] if self.i < len(self.t) else None

    def eat(self, tok=None):
        if self.i >= len(self.t):
            raise ParseError("unexpected end")
        cur = self.t[self.i][1]
        if tok is not None and cur != tok:
            raise ParseError(f"expected {tok!r}, got {cur!r}")
        self.i += 1
        return cur

    def parse(self):
        self.ternary()
        if self.i != len(self.t):
            raise ParseError(f"unexpected {self.peek()!r}")

    def ternary(self):
        self.binary(0)
        if self.peek() == "?":
            self.eat()
            self.ternary()
            self.eat(":")
            self.ternary()

    LEVELS = (("??",), ("||",), ("&&",), ("==", "!=", "<", "<=", ">", ">=", "in"), ("+", "-"), ("*", "/"))

    def binary(self, lvl):
        if lvl == len(self.LEVELS):
            return self.unary()
        self.binary(lvl + 1)
        while self.peek() in self.LEVELS[lvl]:
            self.eat()
            self.binary(lvl + 1)

    def unary(self):
        if self.peek() in ("!", "-"):
            self.eat()
            return self.unary()
        self.postfix()

    def postfix(self):
        self.primary()
        while True:
            p = self.peek()
            if p == ".":
                self.eat()
                nxt = self.peek()
                if nxt == "*":
                    self.eat()
                elif self.kind() == "id":
                    name = self.eat()
                    if self.peek() == "(":
                        if name in MACROS:
                            self.eat("(")
                            if self.kind() != "id":
                                raise ParseError("macro needs a variable")
                            self.eat()
                            self.eat(",")
                            self.ternary()
                            self.eat(")")
                        else:
                            raise ParseError(f"unknown method {name}")
                else:
                    raise ParseError("bad path")
            elif p == "[":
                self.eat()
                if self.peek() == "*":
                    self.eat()
                else:
                    self.ternary()
                self.eat("]")
            elif p in ("@userconfig", "@resolved"):
                self.eat()
            else:
                return

    def args(self):
        self.eat("(")
        if self.peek() != ")":
            self.ternary()
            while self.peek() == ",":
                self.eat()
                self.ternary()
        self.eat(")")

    def primary(self):
        k, p = self.kind(), self.peek()
        if p is None:
            raise ParseError("unexpected end")
        if k in ("str", "num"):
            self.eat()
        elif p == "(":
            self.eat()
            self.ternary()
            self.eat(")")
        elif p == "[":
            self.eat()
            if self.peek() != "]":
                self.ternary()
                while self.peek() == ",":
                    self.eat()
                    self.ternary()
            self.eat("]")
        elif p == "{":
            self.eat()
            if self.peek() != "}":
                while True:
                    if self.kind() not in ("id", "str"):
                        raise ParseError("map key")
                    self.eat()
                    self.eat(":")
                    self.ternary()
                    if self.peek() != ",":
                        break
                    self.eat()
            self.eat("}")
        elif p == "value":
            self.eat()
        elif p == "parent":
            self.eat()
            if (
                self.peek() != "."
                or self.i + 1 >= len(self.t)
                or self.t[self.i + 1][0] != "id"
                or not self.t[self.i + 1][2]
            ):
                raise ParseError("parent needs a field: parent.name")
            self.eat()
            self.eat()
        elif k == "id":
            name = self.eat()
            if self.peek() == "(":
                if name not in self.funcs:
                    raise ParseError(f"unknown function {name}")
                self.args()
        else:
            raise ParseError(f"unexpected {p!r}")


def parses(expr, funcs):
    try:
        toks = tokenize(expr)
        if not toks:
            return False, "empty"
        # two identifiers separated only by whitespace = prose
        for (k1, t1, _g1), (k2, t2, _g2) in itertools.pairwise(toks):
            if k1 in ("id", "str", "num") and k2 in ("id", "str", "num") and t2 != "in" and t1 != "in":
                return False, "bare words"
        Parser(toks, funcs).parse()
        return True, ""
    except ParseError as e:
        return False, str(e)


def split_tail(text):
    text = DELTA_RE.sub("", text)
    text = DEFER_RE.sub("", text)
    text = PHASE_RE.sub("", text)
    text = BOTH_RE.sub("", text)
    text = NOPATH_RE.sub("", text)
    text = NOLOC_RE.sub("", text)
    text = STOP_RE.sub("", text)
    text = PYTHON_RE.sub("", text)
    text = EXC_RE.sub("", text)
    m = SEV_RE.search(text)
    if m:
        text = text[: m.start()]
    return text.strip()


# "${...}" is text, as in Go's messages; "\{" and "\}" are the braces themselves
HOLE_RE = re.compile(r"\\[{}]|\$\{[^{}]*\}|\{([^{}]*)\}")


def message_holes(text):
    """The {expr} holes of a rule's message and of its detail clause: the text after its severity letter, on any line."""
    holes = []
    for ln in text.split("\n"):
        for annotation in (DELTA_RE, PHASE_RE, BOTH_RE, NOPATH_RE, NOLOC_RE, STOP_RE, PYTHON_RE):
            ln = annotation.sub("", ln)
        m = SEV_RE.search(ln)
        if m:
            holes += [h for h in HOLE_RE.findall(m.group(2)) if h]
    return holes


def is_executable(kind, text, funcs):
    """text is the rule body after the kind keyword, continuation lines joined by newline."""
    body = split_tail(text.split("\n")[0])
    rest = [split_tail(ln) for ln in text.split("\n")[1:]]
    body = " ".join([body, *rest]).strip()
    at = None
    if kind == "check":
        # the at clause: the paths the check reports at. The builtin at(path) has no space after its name.
        ms = list(re.finditer(r"\sat\s", body))
        if ms:
            body, at = body[: ms[-1].start()].strip(), body[ms[-1].end() :].strip()
    if at is not None:
        ok, why = parses(at, funcs)
        if not ok:
            return False, "at clause: " + why
    guard = None
    m = re.search(r"\bwhen\b", body)
    if m:
        body, guard = body[: m.start()].strip(), body[m.end() :].strip()
    if kind == "drop" and not body:
        body = "true"
    if kind == "managed" and not body:
        return False, "no expression"
    ok, why = parses(body, funcs)
    if ok and guard is not None:
        ok, why = parses(guard, funcs)
    for hole in message_holes(text):
        if ok and not parses(hole.strip(), funcs)[0]:
            return False, "message hole {%s} does not parse" % hole.strip()
    return ok, why


def known_functions(src):
    """Builtins plus every name defined in the FUNCTIONS section (name(args) or name at line start)."""
    funcs = set(BUILTINS)
    in_f = False
    for line in src.splitlines():
        if line.startswith("## "):
            in_f = "FUNCTIONS" in line
            continue
        if in_f:
            m = re.match(r"^([a-z_][a-z0-9_]*)\s*(\(|,|\s{2,})", line)
            if m:
                funcs.add(m.group(1))
            for extra in re.findall(r"^[a-z_][a-z0-9_]*,\s*([a-z_][a-z0-9_]*)", line):
                funcs.add(extra)
    return funcs


def rules(src):
    """Yield (lineno, kind, text) for every rule and let, with continuation lines joined."""
    cur = None
    in_field = False
    # open_braces counts the { groups of a field header that are not closed yet: the header goes on
    # over the next indented lines until they are.
    open_braces = 0
    for n, raw in enumerate(src.splitlines(), 1):
        line = raw.rstrip()
        s = line.strip()
        if not s or s.startswith("#"):
            if cur:
                yield cur
                cur = None
            continue
        indented = line[0] == " "
        if indented and open_braces > 0:
            open_braces += s.count("{") - s.count("}")
            continue
        open_braces = 0
        m = None
        if not indented:
            if cur:
                yield cur
                cur = None
            if s.startswith("let "):
                _, _, expr = s[4:].partition("=")
                cur = [n, "let", expr.strip()]
                in_field = False
                continue
            in_field = not re.match(r"^([A-Z]{1,2}\d+|net|fs|proc)\s", s)
            m = INLINE_RE.match(s) if in_field else None
            if m:
                cur = [n, m.group(2), m.group(3)]
            elif in_field:
                open_braces = s.count("{") - s.count("}")
            continue
        m = KIND_RE.match(s) if in_field else None
        if not m and in_field and s.startswith("."):
            mi = INLINE_RE.match(s)
            if mi:
                m = mi
                if cur:
                    yield cur
                cur = [n, mi.group(2), mi.group(3)]
                continue
        if m:
            if cur:
                yield cur
            cur = [n, m.group(1), m.group(2)]
        elif cur:
            cur[2] += "\n" + s
    if cur:
        yield cur


FUNC_DEF_RE = re.compile(r"^([a-z_][a-z0-9_]*)\s*(\([^)]*\))?\s*(=(?!=))?\s*(.*)$")


def definitions(src):
    """Return (lets, funcs): name -> expression text, or None for a function defined in prose."""
    lets, funcs = {}, {}
    cur = None  # [table, name]
    in_f = False
    for raw in src.splitlines():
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
                lets[name.strip()] = expr.strip()
                cur = [lets, name.strip()]
            elif in_f:
                m = FUNC_DEF_RE.match(s)
                if m:
                    funcs[m.group(1)] = m.group(4) if m.group(3) else None
                    cur = [funcs, m.group(1)]
        elif cur and cur[0] is funcs and s.startswith(cur[1] + "("):
            cur = None  # an example line of the function, not part of its body
        elif cur and cur[0][cur[1]] is not None:
            cur[0][cur[1]] += " " + s
    return lets, funcs


def uses(expr, name):
    return re.search(r"(?<![\w.])" + re.escape(name) + r"(?![\w])", expr) is not None


def statuses(src):
    """Name -> True when a let or function is executable, including everything it rests on."""
    lets, funcs = definitions(src)
    known = set(BUILTINS) | set(funcs)
    ok = {}
    for name, expr in list(lets.items()) + list(funcs.items()):
        ok[name] = expr is not None and parses(expr, known)[0]
    changed = True
    while changed:
        changed = False
        for name, expr in list(lets.items()) + list(funcs.items()):
            if ok[name] and any(uses(expr, d) and not ok[d] for d in ok if d != name):
                ok[name] = False
                changed = True
    return ok, known


def rule_status(kind, text, ok, known):
    """X executable, R parses but rests on an English let or function, E English."""
    good, why = is_executable(kind, text, known)
    if not good:
        return "E", why
    body = " ".join(split_tail(ln) for ln in text.split("\n"))
    weak = sorted(d for d in ok if not ok[d] and uses(body, d))
    if weak:
        return "R", "rests on " + ", ".join(weak)
    return "X", ""


def main():
    args = sys.argv[1:]
    summary = args and args[0] == "-s"
    files = args[1:] if summary else args
    here = Path(__file__).resolve().parent
    for f in files:
        src = Path(f).read_text(encoding="utf-8")
        # a part file is checked against the definitions of all parts
        ctx = (
            src
            if "## 11" in src and "## 12" in src
            else "\n".join(p.read_text(encoding="utf-8") for p in sorted(here.glob("parts/*.dspec")))
        )
        ok, known = statuses(ctx)
        n = {"X": 0, "R": 0, "E": 0}
        for line, kind, text in rules(src):
            st, why = rule_status(kind, text, ok, known)
            n[st] += 1
            if not summary:
                first = text.split("\n")[0][:90]
                print(f"{st} {line:4d} {kind:8s} {first}" + (f"    <- {why}" if why else ""))
        bad = sorted(d for d in ok if not ok[d])
        print(f"{f}: executable={n['X']} rests_on_english={n['R']} english={n['E']}")
        if not summary:
            print("not executable lets/functions:", ", ".join(bad))


if __name__ == "__main__":
    main()
