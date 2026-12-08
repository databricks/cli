#!/usr/bin/env python3

import json
import sys
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

status = int(sys.argv[1])
plan = json.loads(Path(f"LOG.plan-{status}.json").read_text())
entry = plan["plan"]["resources.dashboards.dashboard1"]
original_etag = entry["remote_state"]["etag"]
assert isinstance(original_etag, str) and original_etag
dashboard_id = entry["remote_state"]["dashboard_id"]
target = f"PATCH /api/2.0/lakeview/dashboards/{dashboard_id}"
attempts = []

for record in Path(f"LOG.sdk-{status}.json").read_text().splitlines():
    message = json.loads(record).get("msg", "")
    if message.split("\n", 1)[0].split("?", 1)[0] != target:
        continue
    lines = message.splitlines()
    query = parse_qs(urlsplit(lines[0].removeprefix("PATCH ")).query)
    assert query == {"dataset_catalog": ["main"], "dataset_schema": ["default"]}, query
    request = json.loads("\n".join(line.removeprefix("> ") for line in lines if line.startswith("> ")))
    assert request["etag"] == original_etag, "PATCH must retain the planned etag"
    assert request["display_name"] == entry["changes"]["display_name"]["new"]
    assert request["serialized_dashboard"] == Path("dashboard.lvdash.json").read_text(), "truncated or changed request"
    response_status = next(int(line.split()[2]) for line in lines if line.startswith("< HTTP/"))
    response = json.loads(
        "\n".join(line.removeprefix("< ") for line in lines if line.startswith("< ") and not line.startswith("< HTTP/"))
    )
    attempts.append((request, response_status, response["error_code"]))

expected = [(504, "DEADLINE_EXCEEDED")] if status == 504 else [(503, "UNAVAILABLE"), (409, "ABORTED")]
assert [(attempt[1], attempt[2]) for attempt in attempts] == expected, attempts
assert all(attempt[0] == attempts[0][0] for attempt in attempts), "SDK retry changed the writable payload"
print(f"{status}: {len(attempts)} SDK PATCH attempt(s), all using the original CAS and identical complete payload.")
