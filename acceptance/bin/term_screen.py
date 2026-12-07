#!/usr/bin/env python3
"""
Print the lines a terminal shows after it received the bytes in FILE.

Usage: term_screen.py FILE

It follows what line-oriented output uses: carriage return, newline, erasing
to the end of the line (ESC [ K) and the whole line (ESC [ 2 K). Every other
escape sequence, such as a color or cursor visibility, is dropped. A line that
a spinner overwrote and then erased is therefore not shown. Trailing blanks
are stripped, so an erased line reads as empty.
"""

import re
import sys

# CSI sequences (ESC [ params final) and OSC sequences (ESC ] ... BEL or ST).
ESCAPE = re.compile(r"\x1b\[([0-9;?]*)([ -/]*[@-~])|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-_]")


def screen(text):
    lines = [[]]
    col = 0
    pos = 0
    while pos < len(text):
        m = ESCAPE.match(text, pos)
        if m:
            if m.group(2) == "K":
                line = lines[-1]
                if m.group(1) == "2":
                    line[:] = [" "] * len(line)
                else:
                    del line[col:]
            pos = m.end()
            continue
        ch = text[pos]
        pos += 1
        if ch == "\r":
            col = 0
        elif ch == "\n":
            lines.append([])
            col = 0
        else:
            line = lines[-1]
            line.extend(" " * (col - len(line)))
            if col < len(line):
                line[col] = ch
            else:
                line.append(ch)
            col += 1
    return ["".join(line).rstrip() for line in lines]


def main():
    with open(sys.argv[1], "rb") as f:
        text = f.read().decode("utf-8", errors="replace")
    lines = screen(text)
    while lines and lines[-1] == "":
        lines.pop()
    for line in lines:
        print(line)


if __name__ == "__main__":
    main()
