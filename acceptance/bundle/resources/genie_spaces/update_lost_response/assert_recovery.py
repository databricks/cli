#!/usr/bin/env python3
"""Checks the update attempts the CLI sent, the remote content and the saved etag."""

import json
import os
import sys
from pathlib import Path

status = int(sys.argv[1])
content = sys.argv[2]
version = int(os.environ["SPACE_VERSION"])
entry = json.loads(Path(f"LOG.plan-{status}.json").read_text())["plan"]["resources.genie_spaces.my_space"]
planned_etag = entry["remote_state"]["etag"]
saved = json.loads(Path(f"LOG.state-{status}.json").read_text())["state"]["resources.genie_spaces.my_space"]
target = f"PATCH /api/2.0/genie/spaces/{saved['__id__']}"

attempts = []
for record in Path(f"LOG.sdk-{status}.json").read_text().splitlines():
    message = json.loads(record).get("msg", "")
    if message.split("\n", 1)[0].split("?", 1)[0] != target:
        continue
    lines = message.splitlines()
    request = json.loads("\n".join(line.removeprefix("> ") for line in lines if line.startswith("> ")))
    response_status = next(int(line.split()[2]) for line in lines if line.startswith("< HTTP/"))
    # A workspace may rate-limit the retry; the SDK then resends the same request.
    if response_status == 429:
        continue
    attempts.append((response_status, request.get("etag", "")))

# At version 2 the update sends the planned etag: after a 504 a read shows the
# write landed, and the SDK's retry after a 503 conflicts with that write. At
# version 1 it sends none: the SDK retries a 503, and the engine retries a 504.
# The proxy injects the fault even when the workspace failed the write (for
# example with a 429), and then the retry with the planned etag succeeds.
if version >= 2:
    landed = [(504, planned_etag)] if status == 504 else [(503, planned_etag), (409, planned_etag)]
    expected = [landed, [(status, planned_etag), (200, planned_etag)]]
else:
    expected = [[(status, ""), (200, "")]]
assert attempts in expected, attempts

# The next plan reads the space with its serialized_space, as `genie get-space --include-serialized-space` does.
next_entry = json.loads(Path(f"LOG.next-plan-{status}.json").read_text())["plan"]["resources.genie_spaces.my_space"]
remote = next_entry["remote_state"]
assert content in remote["serialized_space"], "the remote does not have the update"
assert saved["state"]["etag"] == remote["etag"] != planned_etag, "the saved etag is not the remote one"
print(f"{status}: the update went through, and the saved etag is the remote one.")
