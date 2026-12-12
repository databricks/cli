#!/usr/bin/env python3
"""Run a command with stdout on a pipe whose reader is already closed.

Usage: closed_stdout.py COMMAND [ARGS...]

The first write to stdout hits a closed pipe, as with `| head` once head has
exited, but without the race of a real reader. Exits with the command's exit
code, or 128 + the signal number if a signal ended it, as a shell reports it.
"""

import os
import subprocess
import sys

read_end, write_end = os.pipe()
os.close(read_end)
# subprocess restores the default SIGPIPE action in the child (restore_signals),
# so the command sees SIGPIPE as it would under a shell.
code = subprocess.call(sys.argv[1:], stdout=write_end)
sys.exit(128 - code if code < 0 else code)
