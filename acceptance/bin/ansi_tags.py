#!/usr/bin/env python3
"""
Print FILE with terminal colors and styles written as tags.

Usage: ansi_tags.py FILE

Text between a color or style sequence and the reset that follows it is put
in a tag named after them: <red>text</>, <bold-green>text</>. This shows in a
golden file where the colors of an output fall. Carriage returns are dropped.
Other escape sequences are left as they are.
"""

import re
import sys

NAMES = {
    "1": "bold",
    "2": "faint",
    "3": "italic",
    "4": "underline",
    "31": "red",
    "32": "green",
    "33": "yellow",
    "34": "blue",
    "35": "magenta",
    "36": "cyan",
    "90": "gray",
    "94": "bright-blue",
}

# One or more sequences that set a color or a style, the text, and the resets.
STYLED = re.compile(r"((?:\x1b\[[1-9][0-9;]*m)+)([^\x1b]*)(?:\x1b\[0m)+")


def tag(match):
    codes = re.findall(r"[0-9]+", match.group(1))
    return "<" + "-".join(NAMES.get(c, c) for c in codes) + ">" + match.group(2) + "</>"


def main():
    with open(sys.argv[1], "rb") as f:
        text = f.read().decode("utf-8", errors="replace")
    sys.stdout.write(STYLED.sub(tag, text.replace("\r", "")))


if __name__ == "__main__":
    main()
