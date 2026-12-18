"""Run a command and say whether it finished within LIMIT seconds.

Usage: timed.py LIMIT COMMAND [ARGS...]. The command's output and exit code pass through.
"""

import subprocess
import sys
import time

limit = float(sys.argv[1])
start = time.monotonic()
code = subprocess.run(sys.argv[2:]).returncode
print(f"finished within {limit}s: {time.monotonic() - start <= limit}")
sys.exit(code)
