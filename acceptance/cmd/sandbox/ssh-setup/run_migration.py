#!/usr/bin/env python3
import os
import shlex
import subprocess
from pathlib import Path

commands = [
    line.removeprefix("  databricks ")
    for line in Path("LOG.migration").read_text().splitlines()
    if line.startswith("  databricks ")
]
assert len(commands) == 1, commands
command = commands[0].replace("'<alias>'", "my-sandbox").replace('"<alias>"', "my-sandbox")
cli = os.environ["CLI"]
if os.name == "nt":
    subprocess.run(subprocess.list2cmdline([cli]) + " " + command, check=True)
else:
    subprocess.run([cli, *shlex.split(command)], check=True)
