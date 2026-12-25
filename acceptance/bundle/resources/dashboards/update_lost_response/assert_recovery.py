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
desired = entry["new_state"]["value"]
expected_request = {
    field: desired[field] for field in ("display_name", "parent_path", "warehouse_id", "serialized_dashboard")
}
expected_request["etag"] = original_etag
assert expected_request["serialized_dashboard"] == Path("dashboard.lvdash.json").read_text()
attempts = []

for record in Path(f"LOG.sdk-{status}.json").read_text().splitlines():
    message = json.loads(record).get("msg", "")
    if message.split("\n", 1)[0].split("?", 1)[0] != target:
        continue
    lines = message.splitlines()
    query = parse_qs(urlsplit(lines[0].removeprefix("PATCH ")).query)
    assert query == {"dataset_catalog": ["main"], "dataset_schema": ["default"]}, query
    request = json.loads("\n".join(line.removeprefix("> ") for line in lines if line.startswith("> ")))
    assert request == expected_request, "PATCH must retain the planned etag and complete intended payload"
    response_status = next(int(line.split()[2]) for line in lines if line.startswith("< HTTP/"))
    response = json.loads(
        "\n".join(line.removeprefix("< ") for line in lines if line.startswith("< ") and not line.startswith("< HTTP/"))
    )
    attempts.append((request, response_status, response["error_code"]))

expected = [(504, "DEADLINE_EXCEEDED")] if status == 504 else [(503, "UNAVAILABLE"), (409, "ABORTED")]
assert [(attempt[1], attempt[2]) for attempt in attempts] == expected, attempts
assert all(attempt[0] == attempts[0][0] for attempt in attempts), "SDK retry changed the writable payload"
print(f"{status}: {len(attempts)} SDK PATCH attempt(s), all using the original CAS and identical complete payload.")

remote = json.loads(Path(f"LOG.remote-{status}.json").read_text())
applied_etag = remote["etag"]
assert isinstance(applied_etag, str) and applied_etag and applied_etag != original_etag
for field in ("display_name", "warehouse_id"):
    assert remote[field] == expected_request[field], f"remote {field} differs from the intended update"
assert remote["parent_path"].removeprefix("/Workspace") == expected_request["parent_path"].removeprefix("/Workspace")

expected_content = json.loads(expected_request["serialized_dashboard"])
for page in expected_content["pages"]:
    page.setdefault("pageType", "PAGE_TYPE_CANVAS")
for dataset in expected_content["datasets"]:
    dataset["catalog"] = "main"
    dataset["schema"] = "default"
assert json.loads(remote["serialized_dashboard"]) == expected_content, "normalized dashboard content differs"

published = json.loads(Path(f"LOG.published-{status}.json").read_text())
for field in ("display_name", "warehouse_id"):
    assert published[field] == expected_request[field], f"published {field} differs from the intended update"
assert published["embed_credentials"] is True

state = json.loads(Path(f"LOG.state-{status}.json").read_text())["state"]["resources.dashboards.dashboard1"]["state"]
assert state["etag"] == applied_etag, "the recovered etag was not persisted"
assert state["display_name"] == expected_request["display_name"]
assert state["published"] is True

publications = [json.loads(line) for line in Path(f"LOG.requests-{status}.json").read_text().splitlines()]
assert len(publications) == 1, "recovery must publish exactly once"
assert publications[0]["path"] == f"/api/2.0/lakeview/dashboards/{dashboard_id}/published"
assert publications[0]["body"] == {"embed_credentials": True, "warehouse_id": expected_request["warehouse_id"]}
print("Verified normalized draft, metadata, persisted fresh etag, and exactly one matching publication.")
