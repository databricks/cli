#!/usr/bin/env python3
"""
This script implements functionality equivalent to envsubst. We use a python
script instead because that way we do not need to install it when we run integration
tests on DBR.

Usage: envsubst.py [SHELL-FORMAT]

Substitutes environment variables in shell format strings.
Reads from stdin and writes to stdout. Like GNU envsubst, with a SHELL-FORMAT
argument only the variables it names are replaced and others are kept as written.
Unlike GNU envsubst, an argument that names no variable is an error.

Examples:
  echo 'Hello $USER' | python envsubst.py
  echo 'Hello $USER from $HOME' | python envsubst.py '$USER'
"""

import os
import re
import sys

# Match both $VAR and ${VAR} formats. A reference preceded by "$" is left
# untouched, so a config can carry a literal $${VAR} through rendering
# (bundle configs use that form to escape ${...} from variable resolution).
PATTERN = r"(?<!\$)\$\{([A-Za-z_][A-Za-z0-9_]*)\}|(?<!\$)\$([A-Za-z_][A-Za-z0-9_]*)"


def substitute_variables(text, names=None):
    """
    Substitute environment variables in text.

    Args:
        text: Input text containing variable references
        names: If set, only these variables are replaced

    Returns:
        Text with variables substituted
    """

    def replace_var(match):
        var_name = match.group(1) or match.group(2)
        if names is not None and var_name not in names:
            return match.group(0)

        # If the environment variable is not set, replace with an empty string.
        return os.environ.get(var_name, "")

    return re.sub(PATTERN, replace_var, text)


def main():
    if len(sys.argv) > 2:
        sys.exit("usage: envsubst.py [SHELL-FORMAT]")
    names = None
    if len(sys.argv) == 2:
        names = {a or b for a, b in re.findall(PATTERN, sys.argv[1])}
        # Most likely the shell expanded the argument: envsubst "$X" instead of envsubst '$X'.
        if not names:
            sys.exit(f"envsubst.py: argument {sys.argv[1]!r} names no variable; quote it in single quotes: '$NAME'")
    input_text = sys.stdin.read()
    output_text = substitute_variables(input_text, names)
    sys.stdout.write(output_text)


if __name__ == "__main__":
    main()
