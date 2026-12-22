#!/usr/bin/env python3
"""Render a .dspec file (bundle/spec/initialize.dspec) as a phone-readable HTML page.

Every rule of the spec is executable (lint.py fails otherwise), so the page does not tell rules
apart by that: a row is a rule, a definition (a let or a function) or a clause of the kernel
contract, and the tiles count and filter those, and the rows that carry a Δ marker.
"""

import html
import json
import re
import sys
from pathlib import Path

import check

KINDS = ["input", "default", "fill", "rewrite", "expand", "drop", "managed", "check", "alias"]
KIND_RE = re.compile(r"^(%s)\b\s*(.*)$" % "|".join(KINDS))
INLINE_RE = re.compile(r"^(.*?\S)\s{2,}(%s)\b\s*(.*)$" % "|".join(KINDS))
ID_RE = re.compile(r"^([A-Z]{1,2}\d+)\s+(.*)$")
DELTA_RE = re.compile(r"\s*Δ(\d+[a-z]?)")
DEFER_RE = re.compile(r"\s*deferred:\s*(skip|keep)")
PHASE_RE = re.compile(r"\s*phase:\s*(plan|validate)\b")
BOTH_RE = re.compile(r"\s*both:\s*old\b")
NOPATH_RE = re.compile(r"\s*path:\s*none\b")
NOLOC_RE = re.compile(r"\s*location:\s*none\b")
STOP_RE = re.compile(r"\s*stop:\s*(entry|user|root|last)\b")
DETAIL_RE = re.compile(r"\s{2,}detail:(?=\s|$)")
PYTHON_RE = re.compile(r"\s*python:\s*skip\b")
AT_RE = re.compile(r"\sat\s")
EXC_RE = re.compile(r"\s*\(§10 (E\d+)\)")
SEV_RE = re.compile(r"\s{2,}([EWR])(?=\s|$)(.*)$")


def split_tail(text):
    """Pull severity, note, delta, deferred clause and exception refs off a rule."""
    meta = {"deltas": [], "defer": None, "phase": None, "both": False, "exc": [], "sev": None, "note": ""}
    meta["deltas"] = DELTA_RE.findall(text)
    text = DELTA_RE.sub("", text)
    m = DEFER_RE.search(text)
    if m:
        meta["defer"] = m.group(1)
        text = DEFER_RE.sub("", text)
    m = PHASE_RE.search(text)
    if m:
        meta["phase"] = m.group(1)
        text = PHASE_RE.sub("", text)
    if BOTH_RE.search(text):
        meta["both"] = True
        text = BOTH_RE.sub("", text)
    if NOPATH_RE.search(text):
        meta["nopath"] = True
        text = NOPATH_RE.sub("", text)
    if NOLOC_RE.search(text):
        meta["noloc"] = True
        text = NOLOC_RE.sub("", text)
    m = STOP_RE.search(text)
    if m:
        meta["stop"] = m.group(1)
        text = STOP_RE.sub("", text)
    if PYTHON_RE.search(text):
        meta["python"] = True
        text = PYTHON_RE.sub("", text)
    meta["exc"] = EXC_RE.findall(text)
    text = EXC_RE.sub("", text)
    m = SEV_RE.search(text)
    if m:
        meta["sev"] = m.group(1)
        meta["note"] = m.group(2).strip()
        d = DETAIL_RE.search(meta["note"])
        if d:
            meta["note"], meta["detail"] = meta["note"][: d.start()].strip(), meta["note"][d.end() :].strip()
        text = text[: m.start()]
    return re.sub(r"\s+", " ", text).strip(), meta


def parse(src):
    sections = []
    sec = None
    block = None  # current field block
    last = None  # last item that continuation lines attach to

    def new_section(title):
        nonlocal sec, block, last
        # the name is the leading run of ALL-CAPS words; anything after it is a subtitle
        m = re.match(r"(\d+)\s+([A-Z]+(?: [A-Z]+)*)\b\s*(.*)", title)
        sec = {"num": m.group(1), "name": m.group(2), "sub": m.group(3).strip(" ()"), "items": []}
        sections.append(sec)
        block = last = None

    # A comment stands above what it documents: the rule below it, or the header below it. Its lines are
    # kept apart until the next line says which: an indented rule of the open field, or anything else, which
    # ends the field (a comment above a header belongs to that header, not to the field before it).
    pending = None

    def place(into):
        nonlocal pending
        if pending is not None:
            into.append(pending)
            pending = None

    for raw in src.splitlines():
        line = raw.rstrip()
        if line.startswith("## "):
            if sec is not None:
                place(sec["items"])
            new_section(line[3:])
            continue
        if sec is None or not line.strip():
            last = None if not line.strip() else last
            continue
        if line.startswith("### "):
            place(sec["items"])
            sec["items"].append({"t": "sub", "text": line[4:]})
            block = last = None
            continue
        if line.lstrip().startswith("#"):
            text = line.lstrip()[1:]
            if last is not None and last.get("t") == "note":
                last["lines"].append(text)
            elif block is not None:
                pending = last = {"t": "note", "lines": [text]}
            else:
                last = {"t": "note", "lines": [text]}
                sec["items"].append(last)
            continue
        stripped = line.strip()
        indented = line[0] == " "
        carry = None
        if pending is not None:
            if indented and block is not None:
                place(block["rules"])
            else:
                block = None
                carry, pending = pending, None
                field_head = not indented and not ID_RE.match(stripped) and not stripped.startswith("let ")
                field_head = (
                    field_head and sec["name"] != "FUNCTIONS" and not re.match(r"^(net|fs|proc|in)\s", stripped)
                )
                if not field_head:
                    sec["items"].append(carry)
                    carry = None
        if not indented:
            block = None
            m = ID_RE.match(stripped)
            if m:
                # Several clauses of one series can share a line ("K1 a   K2 b").
                prefix = re.match(r"[A-Z]+", m.group(1)).group(0)
                for part in re.split(r"\s{2,}(?=%s\d+\s)" % prefix, stripped):
                    pm = ID_RE.match(part)
                    last = {"t": "clause", "id": pm.group(1), "text": pm.group(2)}
                    sec["items"].append(last)
                continue
            if stripped.startswith("let "):
                name, _, expr = stripped[4:].partition("=")
                last = {"t": "let", "name": name.strip(), "text": expr.strip()}
                sec["items"].append(last)
                continue
            if sec["name"] == "FUNCTIONS":
                m = check.FUNC_DEF_RE.match(stripped)
                last = {"t": "fn", "name": m.group(1), "sig": m.group(1) + (m.group(2) or ""), "text": m.group(4)}
                sec["items"].append(last)
                continue
            if re.match(r"^(net|fs|proc|in)\s", stripped):
                kind, rest = stripped.split(None, 1)
                last = {"t": "effect", "kind": kind, "text": rest}
                sec["items"].append(last)
                continue
            m = INLINE_RE.match(stripped)
            head = m.group(1) if m else stripped
            # the comment above the header is the first row of its field
            block = {"t": "field", "head": head, "desc": [], "rules": [carry] if carry else []}
            sec["items"].append(block)
            last = block
            if m:
                last = {"t": "rule", "kind": m.group(2), "text": m.group(3), "sub": None}
                block["rules"].append(last)
            continue
        # indented line
        if block is not None and last is block and block["head"].count("{") > block["head"].count("}"):
            # a header goes on over the next lines while a { group is open
            block["head"] += " " + stripped
            continue
        m = KIND_RE.match(stripped)
        if m and block is not None:
            last = {"t": "rule", "kind": m.group(1), "text": m.group(2), "sub": block.pop("cursub", None)}
            block["rules"].append(last)
            continue
        m = INLINE_RE.match(stripped)
        if m and block is not None and stripped.startswith("."):
            last = {"t": "rule", "kind": m.group(2), "text": m.group(3), "sub": m.group(1)}
            block["rules"].append(last)
            continue
        if block is not None and stripped.startswith("."):
            block["cursub"] = stripped
            last = None
            continue
        if last is None:
            last = {"t": "note", "lines": [line]}
            sec["items"].append(last)
        elif last["t"] == "field":
            last["desc"].append(stripped)
        elif last["t"] == "note":
            last["lines"].append(line)
        else:
            last["text"] += "\n" + stripped
    if sec is not None:
        place(sec["items"])
    return sections


def esc(s):
    return html.escape(s, quote=False)


def link_names(text, names_re):
    """Escape text and wrap every let/function name in a clickable span."""
    if names_re is None:
        return esc(text)
    out, pos = [], 0
    for m in names_re.finditer(text):
        out.append(esc(text[pos : m.start()]))
        out.append(f'<span class="ref" data-q="{esc(m.group(0))}">{esc(m.group(0))}</span>')
        pos = m.end()
    out.append(esc(text[pos:]))
    return "".join(out)


SEVERITY = {"E": "error", "W": "warning", "R": "recommendation"}
HOLE_RE = re.compile(r"\\[{}]|\$\{[^{}]*\}|\{([^{}]*)\}|\\n")


def tags(label, cls):
    """The tags in front of a diagnostic text: "message" and its severity as a word, or "detail"."""
    if not cls:
        return f'<span class="tag">{label}</span>'
    return f'<span class="tag">message</span><span class="tag {cls}">{label}</span>'


def message_html(label, cls, text, names_re):
    """The text of a diagnostic as the user sees it: a tag that says what it is, the text with its
    line breaks, and each {expr} hole marked as a value filled in when the rule fires."""
    out, pos = [], 0
    for m in HOLE_RE.finditer(text):
        out.append(esc(text[pos : m.start()]))
        if m.group(0) == "\\n":
            out.append("\n")
        elif m.group(0).startswith("$"):
            out.append(esc(m.group(0)))
        elif m.group(1) is None:
            out.append(esc(m.group(0)[1]))
        else:
            out.append(
                '<code class="hole" title="filled in from the configuration when the rule fires">'
                f"{{{link_names(m.group(1), names_re)}}}</code>"
            )
        pos = m.end()
    out.append(esc(text[pos:]))
    return f'<span class="msg">{tags(label, cls)}<span class="mtext">{"".join(out)}</span></span>'


def badges(meta):
    out = []
    if meta["defer"]:
        out.append(f'<span class="b">deferred: {meta["defer"]}</span>')
    if meta["phase"]:
        out.append(
            f'<span class="b" title="a rule of a later phase of the CLI: no engine of this spec runs it">phase: {meta["phase"]}</span>'
        )
    if meta["both"]:
        out.append('<span class="b" title="the old name wins when both names are written">both: old</span>')
    if meta.get("nopath"):
        out.append(
            '<span class="b" title="the diagnostic is reported without a path, as Go reports it">path: none</span>'
        )
    if meta.get("noloc"):
        out.append(
            '<span class="b" title="the diagnostic names no place in a file, as Go reports it">location: none</span>'
        )
    if meta.get("stop"):
        out.append(
            f'<span class="b" title="a stop point of Initialize: what the output is after an error (G5)">stop: {meta["stop"]}</span>'
        )
    if meta.get("python"):
        out.append(
            '<span class="b" title="not applied to a value a Python mutator wrote (section 9)">python: skip</span>'
        )
    for d in meta["deltas"]:
        out.append(delta_badge(d))
    for e in meta["exc"]:
        out.append(f'<span class="b">exception {e}</span>')
    return "".join(out)


# The compatibility classes of each Δ marker (corpus/expected.go, README "What a Δ is"), read by main.
DELTA_CLASSES = {}
EXPECTED_RE = re.compile(r'marker: "Δ(\d+[a-z]?)".*?compat: "(C\d)"')


def delta_badge(d):
    """The badge of a Δ marker, with its compatibility classes when the expected-differences table has it."""
    classes = DELTA_CLASSES.get(d)
    if not classes:
        return f'<span class="b delta" title="deliberate change from current behavior; a note, no test can see it">Δ{d}</span>'
    return (
        '<span class="b delta" title="deliberate change from current behavior; compatibility class '
        f'{", ".join(classes)} (README)">Δ{d} {" ".join(classes)}</span>'
    )


# The Go types of the paths of each field header (engine/gen_fields.json, written by the generator), by
# the header without its type and its blanks; read by main.
FIELD_FACTS = {}


def field_type(head):
    """The Go type of the field a header names, as the page shows it beside the header: the type of its
    paths with the values of an enum, several types joined; "" for a pattern or a name that is no field."""
    f = FIELD_FACTS.get(re.sub(r"\s+", "", head.split(" : ")[0]))
    if not f or not f.get("paths"):
        return ""
    types = []
    for p in f["paths"]:
        t = p["type"] + (" (" + ", ".join(p["enum"]) + ")" if p.get("enum") else "")
        if t not in types:
            types.append(t)
    return " | ".join(types) if len(types) <= 4 else f"{len(types)} types"


def type_html(head):
    t = field_type(head)
    return f'<span class="ftype" title="the Go type of the field">{esc(t)}</span>' if t else ""


def note_html(lines):
    """A comment of the spec; one that names a Δ marker is kept by the Δ filter."""
    text = "\n".join(lines)
    cls = "scroll hasdelta" if DELTA_RE.search(text) else "scroll"
    return f'<div class="{cls}"><pre class="note">{esc(text)}</pre></div>'


def render(sections, ok):
    counts = {"x": 0, "d": 0, "c": 0, "delta": 0}
    seen = {}
    body = []
    nav = []

    sub_name = [None]
    names = sorted(ok, key=len, reverse=True)
    names_re = re.compile(r"(?<![\w.@])(?:" + "|".join(re.escape(n) for n in names) + r")(?![\w])") if names else None

    def rule_html(kind, text, sub=None):
        first, _, rest = text.partition("\n")
        expr, meta = split_tail(first)
        at = ""
        if kind == "check":
            ms = list(AT_RE.finditer(expr))
            if ms:
                expr, at = expr[: ms[-1].start()].strip(), expr[ms[-1].end() :].strip()
        full = expr + ("\n" + rest if rest else "") + ("\nat " + at if at else "")
        cls = "d" if kind in ("let", "fn") else "x"
        counts[cls] += 1
        if meta["deltas"]:
            counts["delta"] += 1
            cls += " hasdelta"
        note = ""
        if meta["sev"]:
            sev = SEVERITY[meta["sev"]]
            if meta["note"]:
                note = message_html(sev, "sev-" + meta["sev"], meta["note"], names_re)
            else:
                note = f'<span class="msg">{tags(sev, "sev-" + meta["sev"])}</span>'
        if meta.get("detail"):
            note += message_html("detail", "", meta["detail"], names_re)
        subh = f'<span class="subf">{esc(sub)}</span>' if sub else ""
        return (
            f'<div class="rule {cls}">{subh}<span class="kind">{kind}</span>'
            f'<div class="expr"><code>{link_names(full, names_re)}</code>{note}</div><div class="bs">{badges(meta)}</div></div>'
        )

    for sec in sections:
        sid = "s" + sec["num"]
        nav.append(f'<a href="#{sid}">{sec["num"]} {esc(sec["name"].title())}</a>')
        sec_start = len(body)
        group_start = None
        group_title = None
        split_by_type = False

        def tally(chunk):
            joined = "".join(chunk)
            parts = []
            for cls in ("x", "d", "c"):
                n = joined.count(f'class="rule {cls}"') + joined.count(f'class="rule {cls} hasdelta"')
                if n:
                    parts.append(f'<span class="cnt {cls}">{n}</span>')
            return "".join(parts)

        def close_group(group_title):
            nonlocal group_start
            if group_start is None:
                return
            chunk = body[group_start:]
            del body[group_start:]
            body.append(
                f'<details class="grp"><summary><span class="gt">{esc(group_title)}</span>'
                f'<span class="cnts">{tally(chunk)}</span></summary><div class="inner">{"".join(chunk)}</div></details>'
            )
            group_start = None

        if sec["sub"]:
            body.append(f'<p class="secsub">{esc(sec["sub"])}</p>')
        for it in sec["items"]:
            t = it["t"]
            if t == "sub":
                close_group(group_title)
                split_by_type = "other types" in it["text"]
                if not split_by_type:
                    group_start = len(body)
                    group_title = it["text"]
                continue
            if t == "field" and split_by_type:
                # One fold per resource type instead of one long "other types" fold.
                rtype = "resources." + re.split(r"[.\s]", it["head"], maxsplit=1)[0]
                if rtype != group_title:
                    close_group(group_title)
                    group_start = len(body)
                    group_title = rtype
            if t == "note":
                body.append(note_html(it["lines"]))
            elif t == "clause":
                counts["c"] += 1
                text = DELTA_RE.sub("", it["text"])
                cls = "c"
                if DELTA_RE.search(it["text"]):
                    counts["delta"] += 1
                    cls += " hasdelta"
                body.append(
                    f'<div class="rule {cls}"><span class="kind">{it["id"]}</span>'
                    f'<div class="expr"><span class="prose">{esc(text)}</span></div>'
                    f'<div class="bs">{"".join(delta_badge(d) for d in DELTA_RE.findall(it["text"]))}</div></div>'
                )
            elif t == "let":
                body.append(
                    f'<div class="field"><div class="fhead"><code class="ref" data-q="{esc(it["name"])}">{esc(it["name"])}</code></div>'
                )
                sub_name[0] = it["name"]
                body.append(rule_html("let", it["text"]))
                body.append("</div>")
            elif t == "fn":
                body.append(
                    f'<div class="field"><div class="fhead"><code class="ref" data-q="{esc(it["name"])}">{esc(it["sig"])}</code></div>'
                )
                sub_name[0] = it["name"]
                body.append(rule_html("fn", it["text"]))
                body.append("</div>")
            elif t == "effect":
                counts["c"] += 1
                body.append(
                    f'<div class="rule c"><span class="kind">{it["kind"]}</span>'
                    f'<div class="expr"><span class="prose">{esc(it["text"])}</span></div><div class="bs"></div></div>'
                )
            elif t == "field":
                slug = re.sub(r"[^a-z0-9]+", "-", it["head"].split(" : ")[0].lower()).strip("-")
                n = seen.get(slug, 0)
                seen[slug] = n + 1
                fid = "f-" + slug + (f"-{n + 1}" if n else "")
                q = it["head"].split(" : ")[0].strip()
                body.append(
                    f'<div class="field" id="{fid}"><div class="fhead"><code class="ref" data-q="{esc(q)}">{esc(it["head"])}</code>{type_html(it["head"])}</div>'
                )
                if it["desc"]:
                    body.append(f'<div class="fdesc">{esc(chr(10).join(it["desc"]))}</div>')
                for r in it["rules"]:
                    if r["t"] == "note":
                        body.append(note_html(r["lines"]))
                    else:
                        body.append(rule_html(r["kind"], r["text"], r["sub"]))
                body.append("</div>")
        close_group(group_title)
        chunk = body[sec_start:]
        del body[sec_start:]
        body.append(
            f'<details class="sec" id="{sid}"><summary><span class="num">{sec["num"]}</span>'
            f'<span class="gt">{esc(sec["name"].title())}</span><span class="cnts">{tally(chunk)}</span></summary>'
            f'<div class="inner">{"".join(chunk)}</div></details>'
        )
    return "\n".join(body), "\n".join(nav), counts


PAGE = """<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>DABs Initialize Spec</title>
<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=IBM+Plex+Mono:wght@400;500;600&family=IBM+Plex+Sans:wght@400;500;600&display=swap">
<style>
/* layout: one reading column; each field is a block of rule rows; row tint says who implements it */
:root {
  --bg: #f6f7f5; --panel: #ffffff; --fg: #1b211f; --dim: #5d6965; --line: #dfe4e0;
  --x-bg: #e3f3ee; --x-fg: #0b5f4f; --x-line: #9fd3c5;
  --e-bg: #fbf0d9; --e-fg: #7a4d05; --e-line: #e9cf96;
  --c-bg: #eceef4; --c-fg: #3c4670; --c-line: #c6cce0;
  --d-bg: #f1f2ef; --d-fg: #3f4a46; --d-line: #d3d9d4; --d-sw: #7d8a85;
  --err: #b3261e; --warn: #8a5a00; --adv: #3c4670;
  --x-sw: #12a37f; --e-sw: #e39a00; --c-sw: #5468e0;
  --sans: "IBM Plex Sans", system-ui, -apple-system, "Segoe UI", sans-serif;
  --mono: "IBM Plex Mono", ui-monospace, "SF Mono", Menlo, Consolas, monospace;
}
@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) {
  --bg: #121615; --panel: #1a201e; --fg: #e4e9e6; --dim: #98a39f; --line: #2c3532;
  --x-bg: #11302a; --x-fg: #8fdcc9; --x-line: #1f5a4d;
  --e-bg: #33290f; --e-fg: #f0cf85; --e-line: #5c4a1c;
  --c-bg: #1f2333; --c-fg: #b4bde6; --c-line: #363d5c;
  --d-bg: #222927; --d-fg: #c3ccc8; --d-line: #3a4541;
  --err: #ff8a80; --warn: #f0cf85; --adv: #b4bde6; color-scheme: dark } }
:root[data-theme="dark"] {
  --bg: #121615; --panel: #1a201e; --fg: #e4e9e6; --dim: #98a39f; --line: #2c3532;
  --x-bg: #11302a; --x-fg: #8fdcc9; --x-line: #1f5a4d;
  --e-bg: #33290f; --e-fg: #f0cf85; --e-line: #5c4a1c;
  --c-bg: #1f2333; --c-fg: #b4bde6; --c-line: #363d5c;
  --d-bg: #222927; --d-fg: #c3ccc8; --d-line: #3a4541;
  --err: #ff8a80; --warn: #f0cf85; --adv: #b4bde6; color-scheme: dark }
* { box-sizing: border-box }
html { padding-top: env(safe-area-inset-top, 0px); padding-bottom: env(safe-area-inset-bottom, 0px) }
body { margin: 0; background: var(--bg); color: var(--fg); font: 15px/1.5 var(--sans);
  padding-block: 20px 48px;
  padding-left: max(16px, env(safe-area-inset-left, 0px)); padding-right: max(16px, env(safe-area-inset-right, 0px)) }
main { max-width: 760px; margin: 0 auto; display: flex; flex-direction: column; gap: 14px }
.spec { display: flex; flex-direction: column }
h1 { font: 600 26px/1.2 var(--sans); margin: 0; text-wrap: balance }
.lede { color: var(--dim); margin: 6px 0 0; max-width: 62ch }
h2 { font: 600 19px/1.25 var(--sans); margin: 0 0 4px; display: flex; gap: 10px; align-items: baseline }
h2 .num { font: 500 13px var(--mono); color: var(--dim) }
h3 { font: 600 12px var(--sans); letter-spacing: .08em; text-transform: uppercase; color: var(--dim); margin: 14px 0 0 }
.secsub { color: var(--dim); margin: 0; font-size: 13px }
details { scroll-margin-top: 12px; min-width: 0 }
details.sec { border-top: 1px solid var(--line) }
details.sec:last-of-type { border-bottom: 1px solid var(--line) }
summary { cursor: pointer; display: flex; align-items: baseline; gap: 10px; padding: 12px 2px; list-style: none }
summary::-webkit-details-marker { display: none }
summary::before { content: "+"; font: 600 15px var(--mono); color: var(--dim); width: 12px; flex: none }
details[open] > summary::before { content: "−" }
summary:focus-visible { outline: 2px solid var(--x-sw); outline-offset: 2px }
details.sec > summary .gt { font: 600 18px/1.25 var(--sans) }
details.sec > summary .num { font: 500 13px var(--mono); color: var(--dim); min-width: 18px }
details.grp { border: 1px solid var(--line); border-radius: 8px; background: var(--panel) }
details.grp > summary { padding: 9px 10px }
details.grp > summary .gt { font: 600 14px var(--mono); overflow-wrap: anywhere; min-width: 0 }
details.grp .field { border-width: 1px 0 0; border-radius: 0; background: none; padding: 10px 0 0 }
details.grp > .inner { padding: 0 10px 10px }
.inner { display: flex; flex-direction: column; gap: 10px; padding-bottom: 14px }
.cnts { margin-left: auto; display: flex; gap: 4px; flex: none }
.cnt { font: 600 11px var(--mono); font-variant-numeric: tabular-nums; border-radius: 4px; padding: 0 5px; border: 1px solid }
.cnt.x { background: var(--x-bg); color: var(--x-fg); border-color: var(--x-line) }
.cnt.d { background: var(--d-bg); color: var(--d-fg); border-color: var(--d-line) }
.cnt.c { background: var(--c-bg); color: var(--c-fg); border-color: var(--c-line) }
.search { position: sticky; top: env(safe-area-inset-top, 0px); z-index: 5; display: flex; gap: 8px; align-items: center;
  background: var(--bg); padding-block: 8px; border-bottom: 1px solid var(--line) }
.search input { flex: 1; min-width: 0; font: 15px var(--mono); color: var(--fg); background: var(--panel);
  border: 1px solid var(--line); border-radius: 8px; padding: 9px 10px }
.search input:focus-visible { outline: 2px solid var(--x-sw); outline-offset: 1px }
.search button { font: 500 12px var(--mono); color: var(--fg); background: var(--panel); border: 1px solid var(--line);
  border-radius: 6px; padding: 8px 10px; cursor: pointer }
#q-count { font: 500 12px var(--mono); color: var(--dim); white-space: nowrap }
body::before { content: ""; position: fixed; inset: 0 0 auto; height: env(safe-area-inset-top, 0px); z-index: 10; background: var(--bg) }
.ref { cursor: pointer; text-decoration: underline dotted; text-underline-offset: 3px }
.ref:hover { text-decoration-style: solid }
.miss { display: none !important }
.tools { display: flex; gap: 8px }
.tools button { font: 500 12px var(--mono); color: var(--fg); background: var(--panel); border: 1px solid var(--line);
  border-radius: 6px; padding: 5px 10px; cursor: pointer }
code, pre { font-family: var(--mono) }
.legend { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 8px }
.legend button { font: inherit; color: inherit; text-align: left; cursor: pointer; border: 1px solid var(--line);
  background: var(--panel); border-radius: 8px; padding: 10px; display: flex; flex-direction: column; gap: 2px; min-width: 0 }
.legend button[aria-pressed="true"] { outline: 2px solid var(--fg); outline-offset: -2px }
.legend button:focus-visible { outline: 2px solid var(--x-fg); outline-offset: 2px }
.legend .n { font: 600 22px/1 var(--mono); font-variant-numeric: tabular-nums }
.legend .l { font-weight: 600; font-size: 13px }
.legend .d { font-size: 12px; color: var(--dim) }
.sw { display: inline-block; width: 12px; height: 12px; border-radius: 3px; margin-right: 6px; vertical-align: baseline }
.sw.x { background: var(--x-sw) } .sw.d { background: var(--d-sw) } .sw.c { background: var(--c-sw) } .sw.delta { background: var(--e-sw) }
#f-x { background: var(--x-bg); border-color: var(--x-sw) } #f-d { background: var(--d-bg); border-color: var(--d-sw) }
#f-c { background: var(--c-bg); border-color: var(--c-sw) } #f-delta { background: var(--e-bg); border-color: var(--e-sw) }
.legend button { border-top-width: 4px }
nav { display: flex; flex-wrap: wrap; gap: 6px }
nav a { font: 500 12px var(--mono); color: var(--fg); text-decoration: none; border: 1px solid var(--line);
  background: var(--panel); border-radius: 999px; padding: 4px 10px }
*:target { outline: 3px solid var(--x-sw); outline-offset: 2px }
.field { scroll-margin-top: 12px }
.field { background: var(--panel); border: 1px solid var(--line); border-radius: 8px; padding: 10px;
  display: flex; flex-direction: column; gap: 6px; min-width: 0 }
.fhead code { font-weight: 600; font-size: 13px; overflow-wrap: anywhere }
.fhead .ftype { font: 12px var(--mono); color: var(--dim); margin-left: 8px; overflow-wrap: anywhere }
.fdesc { font-size: 13px; color: var(--dim); white-space: pre-wrap; overflow-wrap: anywhere }
.rule { display: grid; grid-template-columns: 62px minmax(0, 1fr); gap: 2px 8px; align-items: baseline;
  border: 1px solid; border-radius: 6px; padding: 6px 8px }
.rule.x { background: var(--x-bg); border-color: var(--x-line) }
.rule.d { background: var(--d-bg); border-color: var(--d-line) }
.rule.c { background: var(--c-bg); border-color: var(--c-line) }
.kind { font: 600 11px var(--mono); letter-spacing: .02em }
.x .kind { color: var(--x-fg) } .d .kind { color: var(--d-fg) } .c .kind { color: var(--c-fg) }
.subf { grid-column: 1 / -1; font: 500 12px var(--mono); overflow-wrap: anywhere }
.expr { min-width: 0; overflow-wrap: anywhere }
.expr code { font-size: 13px; white-space: pre-wrap }
.expr .prose { font-size: 14px; white-space: pre-wrap }
.msg { display: flex; flex-wrap: wrap; gap: 4px 6px; align-items: baseline; margin-top: 4px; font-size: 13px }
.msg .tag { flex: none; font: 600 10px var(--mono); letter-spacing: .04em; text-transform: uppercase; border: 1px solid;
  border-radius: 4px; padding: 1px 5px; background: var(--panel) }
.msg .mtext { flex: 1 1 100%; min-width: 0; white-space: pre-wrap; overflow-wrap: anywhere; border-left: 2px solid var(--line); padding-left: 6px }
.msg .hole { font-size: 12px; background: var(--panel); border: 1px dashed var(--dim); border-radius: 3px; padding: 0 2px }
.bs { grid-column: 2; display: flex; flex-wrap: wrap; gap: 4px }
.bs:empty { display: none }
.b { font: 500 11px var(--mono); border: 1px solid var(--line); background: var(--panel); border-radius: 4px; padding: 0 5px }
.sev-E { color: var(--err) } .sev-W { color: var(--warn) } .sev-R { color: var(--adv) }
.delta { font-weight: 600; background: var(--e-bg); border-color: var(--e-line); color: var(--e-fg) }
b.hit { font-weight: 700; background: var(--e-bg); color: inherit; border-radius: 2px }
.scroll { overflow-x: auto; border: 1px dashed var(--line); border-radius: 6px }
pre.note { margin: 0; padding: 8px 10px; font-size: 12px; line-height: 1.45; color: var(--dim) }
body[data-show="x"] .rule:not(.x), body[data-show="d"] .rule:not(.d), body[data-show="c"] .rule:not(.c),
body[data-show="delta"] .rule:not(.hasdelta), body[data-show="delta"] .scroll:not(.hasdelta) { display: none }
footer { color: var(--dim); font-size: 12px }
</style>
</head>
<body>
<main>
<header>
  <h1>DABs initialize spec</h1>
  <p class="lede">Order-free draft v1: load, target selection and initialize. Sections are folded; tap one to open it. Type in the filter or tap any underlined name to see only the places that mention it. A tile shows only its kind of row.</p>
</header>
<div class="legend" role="group" aria-label="Filter rules">
  <button id="f-x" data-f="x" aria-pressed="false"><span class="n">__X__</span><span class="l"><span class="sw x"></span>Rules</span><span class="d">on a field; every one is executable</span></button>
  <button id="f-d" data-f="d" aria-pressed="false"><span class="n">__D__</span><span class="l"><span class="sw d"></span>Definitions</span><span class="d">lets and functions the rules use</span></button>
  <button id="f-c" data-f="c" aria-pressed="false"><span class="n">__C__</span><span class="l"><span class="sw c"></span>Contract</span><span class="d">clauses of the kernel, laws, Python</span></button>
  <button id="f-delta" data-f="delta" aria-pressed="false"><span class="n">__DELTA__</span><span class="l"><span class="sw delta"></span>Differences</span><span class="d">rows with a Δ: not what Go does</span></button>
</div>
<div class="search" role="search">
  <input id="q" type="search" placeholder="Filter by any text, or tap a name" autocomplete="off" autocapitalize="off" spellcheck="false" aria-label="Filter the spec">
  <button id="q-clear" type="button" hidden>Clear</button>
  <span id="q-count" aria-live="polite"></span>
</div>
<nav aria-label="Sections">
__NAV__
</nav>
<div class="tools"><button id="open-all" type="button">Open all</button><button id="close-all" type="button">Close all</button></div>
<div class="spec">
__BODY__
</div>
<footer>Every rule is executable: its expression parses with the grammar of LANG.md, and so does everything it calls (the linter fails otherwise). Generated by render.py from __SPEC__.</footer>
</main>
<script>
document.querySelectorAll('.legend button').forEach(function (b) {
  b.addEventListener('click', function () {
    var on = b.getAttribute('aria-pressed') === 'true';
    document.querySelectorAll('.legend button').forEach(function (o) { o.setAttribute('aria-pressed', 'false'); });
    if (on) { document.body.removeAttribute('data-show'); }
    else { b.setAttribute('aria-pressed', 'true'); document.body.setAttribute('data-show', b.dataset.f); }
  });
});
var q = document.getElementById('q'), qClear = document.getElementById('q-clear'), qCount = document.getElementById('q-count');
// Bold every occurrence of the filter text in the rows that are shown. Only text nodes are touched, so
// attributes, click targets and folds stay as they are; a match that runs over several nodes (a
// clickable name, then plain text) is bold in each of them. clearHits puts the nodes back.
function clearHits() {
  var parents = [];
  document.querySelectorAll('.spec b.hit').forEach(function (b) {
    var p = b.parentNode;
    p.replaceChild(document.createTextNode(b.textContent), b);
    if (parents.indexOf(p) === -1) { parents.push(p); }
  });
  parents.forEach(function (p) { p.normalize(); });
}
function markHits(el, needle) {
  var walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT), nodes = [], starts = [], text = '', n;
  while ((n = walker.nextNode())) { nodes.push(n); starts.push(text.length); text += n.nodeValue; }
  var low = text.toLowerCase();
  if (low.length !== text.length) { return; }
  var ranges = [], at = low.indexOf(needle);
  while (at !== -1) { ranges.push([at, at + needle.length]); at = low.indexOf(needle, at + needle.length); }
  if (!ranges.length) { return; }
  // last node first, and the last range of a node first: the offsets before a cut stay valid
  for (var i = nodes.length - 1; i >= 0; i--) {
    var from = starts[i], to = from + nodes[i].nodeValue.length;
    for (var r = ranges.length - 1; r >= 0; r--) {
      var a = Math.max(ranges[r][0], from), z = Math.min(ranges[r][1], to);
      if (a >= z) { continue; }
      var hit = nodes[i].splitText(a - from);
      hit.splitText(z - a);
      var b = document.createElement('b');
      b.className = 'hit';
      hit.parentNode.replaceChild(b, hit);
      b.appendChild(hit);
    }
  }
}
function applySearch() {
  var needle = q.value.trim().toLowerCase();
  var items = document.querySelectorAll('.spec .field, .spec .inner > .rule, .spec .inner > .scroll, .spec .secsub');
  var shown = 0;
  clearHits();
  items.forEach(function (el) {
    var hit = !needle || el.textContent.toLowerCase().indexOf(needle) !== -1;
    el.classList.toggle('miss', !hit);
    if (hit && needle) { markHits(el, needle); }
    if (hit && needle && !el.classList.contains('scroll') && !el.classList.contains('secsub')) { shown++; }
  });
  // innermost folds first, so a section sees which of its groups survived
  Array.prototype.slice.call(document.querySelectorAll('.spec details')).reverse().forEach(function (d) {
    if (!needle) { d.classList.remove('miss'); d.open = false; return; }
    var any = d.querySelector('.inner > :not(.miss)') !== null;
    d.classList.toggle('miss', !any);
    d.open = any;
  });
  qClear.hidden = !needle;
  qCount.textContent = needle ? shown + (shown === 1 ? ' match' : ' matches') : '';
}
function setQuery(text) { q.value = text; applySearch(); window.scrollTo(0, 0); }
q.addEventListener('input', applySearch);
qClear.addEventListener('click', function () { setQuery(''); q.focus(); });
document.addEventListener('click', function (ev) {
  var r = ev.target.closest('.ref');
  if (r) { ev.preventDefault(); setQuery(r.dataset.q); }
});
function setAll(open) { document.querySelectorAll('details').forEach(function (d) { d.open = open; }); }
document.getElementById('open-all').addEventListener('click', function () { setAll(true); });
document.getElementById('close-all').addEventListener('click', function () { setAll(false); });
document.querySelectorAll('nav a').forEach(function (a) {
  a.addEventListener('click', function () {
    var d = document.getElementById(a.getAttribute('href').slice(1));
    if (d) { d.open = true; }
  });
});
</script>
</body>
</html>
"""


def main():
    """render.py [SPEC] [-o OUT]: SPEC is initialize.dspec next to this file, OUT is SPEC with .html."""
    args = sys.argv[1:]
    out = None
    if "-o" in args:
        i = args.index("-o")
        out = Path(args[i + 1])
        del args[i : i + 2]
    spec = Path(args[0]) if args else Path(__file__).resolve().parent / "initialize.dspec"
    out = out or spec.with_suffix(".html")
    src = spec.read_text(encoding="utf-8")
    expected = spec.parent / "corpus" / "expected.go"
    if expected.exists():
        for marker, compat in EXPECTED_RE.findall(expected.read_text(encoding="utf-8")):
            if compat not in DELTA_CLASSES.setdefault(marker, []):
                DELTA_CLASSES[marker].append(compat)
        for classes in DELTA_CLASSES.values():
            classes.sort()
    facts = Path(__file__).resolve().parent / "engine" / "gen_fields.json"
    if facts.exists():
        FIELD_FACTS.update({h["header"]: h for h in json.loads(facts.read_text(encoding="utf-8"))["headers"]})
    ok, _ = check.statuses(src)
    body, nav, counts = render(parse(src), ok)
    page = (
        PAGE.replace("__BODY__", body)
        .replace("__NAV__", nav)
        .replace("__SPEC__", spec.name)
        .replace("__X__", str(counts["x"]))
        .replace("__D__", str(counts["d"]))
        .replace("__C__", str(counts["c"]))
        .replace("__DELTA__", str(counts["delta"]))
    )
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(page, encoding="utf-8")
    print(
        f"{out}: rules={counts['x']} definitions={counts['d']} contract={counts['c']} with a Δ={counts['delta']}",
        file=sys.stderr,
    )


if __name__ == "__main__":
    main()
