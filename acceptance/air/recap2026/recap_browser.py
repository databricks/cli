#!/usr/bin/env python3
"""Check that a recap is completely uploaded before its workspace folder opens."""

import json
import os
import subprocess
import sys
from urllib.parse import urlparse


def cli_json(*args):
    return json.loads(subprocess.check_output([os.environ["CLI"], *args, "-o", "json"]))


url = sys.argv[1]
folder_id = int(urlparse(url).path.rsplit("/", 1)[1])
user = cli_json("current-user", "me")["userName"]
folders = cli_json("workspace", "list", f"/Workspace/Users/{user}/air-recap-2026")
folder = next(f for f in folders if f["object_id"] == folder_id)
files = cli_json("workspace", "list", folder["path"])
names = {f["path"].rsplit("/", 1)[1] for f in files}
assert names == {
    "00-overview.png",
    "01-title.png",
    "02-runs.png",
    "03-gpu-hours.png",
    "04-favorite-gpu.png",
    "05-longest-run.png",
    "06-peak-gpus.png",
    "07-persona.png",
}, names
print(f"Browser opened workspace folder with 7 recap cards and an overview: {url}")
if os.environ.get("RECAP_BROWSER_FAIL"):
    sys.exit(1)
