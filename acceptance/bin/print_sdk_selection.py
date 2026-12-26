#!/usr/bin/env python3
"""Print the SDK selection from a CLI debug log without timestamps or process IDs."""

import re
import sys

matches = re.findall(r"Using the \w+ Go SDK for [\w -]+ commands", sys.stdin.read())
if len(matches) != 1:
    sys.exit(f"Expected one SDK selection, found {len(matches)}")
print(matches[0])
