#!/usr/bin/env python3
"""
Print the lines a terminal shows after it received the bytes in FILE.

Usage: term_screen.py FILE

It follows what line-oriented output uses: carriage return, newline, erasing
to the end of the line (ESC [ K), the whole line (ESC [ 2 K) and from the
cursor to the end of the screen (ESC [ J), which Bubble Tea uses to clear a
line it redraws, and moving the cursor up (ESC [ n A), which Bubble Tea uses
to redraw a frame of several lines over the previous one. Every other escape
sequence, such as a color, cursor visibility or a keyboard protocol switch, is
dropped. A line that a spinner overwrote and then erased is therefore not
shown, nor is a frame the program erased before it exited. Trailing blanks are
stripped, so an erased line reads as empty.
"""

import re
import sys

# CSI sequences (ESC [ params final) and OSC sequences (ESC ] ... BEL or ST).
# The parameter bytes 0x30-0x3F include the private markers <, =, > and ?, as
# in the kitty keyboard (ESC [ > 1 u) and modifyOtherKeys (ESC [ > 4 ; 2 m)
# sequences.
ESCAPE = re.compile(r"\x1b\[([0-?]*)([ -/]*[@-~])|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-_]")


def screen(text):
    lines = [[]]
    row = 0
    col = 0
    pos = 0
    while pos < len(text):
        m = ESCAPE.match(text, pos)
        if m:
            if m.group(2) == "K":
                line = lines[row]
                if m.group(1) == "2":
                    line[:] = [" "] * len(line)
                else:
                    del line[col:]
            elif m.group(2) == "J" and m.group(1) in ("", "0"):
                # Erase from the cursor to the end of the screen: the rest of
                # this line and every line below it.
                del lines[row][col:]
                del lines[row + 1 :]
            elif m.group(2) == "A":
                row = max(row - int(m.group(1) or "1"), 0)
            pos = m.end()
            continue
        ch = text[pos]
        pos += 1
        if ch == "\r":
            col = 0
        elif ch == "\n":
            row += 1
            if row == len(lines):
                lines.append([])
            col = 0
        else:
            line = lines[row]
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
