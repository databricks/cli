#!/usr/bin/env python3

import copy
import json
import sys
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

status = int(sys.argv[1])
entry = json.loads(Path(f"LOG.plan-{status}.json").read_text())["plan"]["resources.genie_agents.agent1"]
original_etag = entry["remote_state"]["etag"]
assert isinstance(original_etag, str) and original_etag
agent_id = entry["remote_state"]["genie_agent_id"]
target = f"PATCH /api/2.0/genie/agents/{agent_id}"
writable_fields = ("display_name", "description", "warehouse_id", "parent_path", "definition")
desired = entry["new_state"]["value"]
expected_request = {field: desired[field] for field in writable_fields}
expected_logged_request = copy.deepcopy(expected_request)
expected_logged_request["definition"]["instructions"]["text_instruction"]["content"] = "**REDACTED**"
attempts = []

for record in Path(f"LOG.sdk-{status}.json").read_text().splitlines():
    message = json.loads(record).get("msg", "")
    if message.split("\n", 1)[0].split("?", 1)[0] != target:
        continue
    lines = message.splitlines()
    query = parse_qs(urlsplit(lines[0].removeprefix("PATCH ")).query)
    assert query == {"etag": [original_etag], "update_mask": ["*"]}, (
        "PATCH must retain the planned CAS and wildcard mask"
    )
    request = json.loads("\n".join(line.removeprefix("> ") for line in lines if line.startswith("> ")))
    assert request == expected_logged_request, (
        "SDK log must match the intended payload with instruction content redacted"
    )
    response_status = next(int(line.split()[2]) for line in lines if line.startswith("< HTTP/"))
    response = json.loads(
        "\n".join(line.removeprefix("< ") for line in lines if line.startswith("< ") and not line.startswith("< HTTP/"))
    )
    attempts.append((request, response_status, response["error_code"]))

expected = [(504, "DEADLINE_EXCEEDED")] if status == 504 else [(503, "UNAVAILABLE"), (409, "ABORTED")]
assert [(attempt[1], attempt[2]) for attempt in attempts] == expected, attempts
assert all(attempt[0] == attempts[0][0] for attempt in attempts), "SDK retry changed the writable payload"
print(f"{status}: {len(attempts)} SDK PATCH attempt(s), all using the original CAS and identical SDK-redacted payload.")

recorded = [json.loads(line) for line in Path(f"LOG.requests-{status}.json").read_text().splitlines()]
assert len(recorded) == 1, "the proxy recorder collapses identical retried requests"
for request in recorded:
    assert request["path"] == f"/api/2.0/genie/agents/{agent_id}"
    assert request["q"] == {"etag": original_etag, "update_mask": "*"}
    assert request["body"] == expected_request

remote = json.loads(Path(f"LOG.remote-{status}.json").read_text())
applied_etag = remote["etag"]
assert isinstance(applied_etag, str) and applied_etag and applied_etag != original_etag
for field in writable_fields:
    actual = remote[field]
    expected_value = expected_request[field]
    if field == "parent_path":
        actual = actual.removeprefix("/Workspace")
        expected_value = expected_value.removeprefix("/Workspace")
    assert actual == expected_value, f"remote {field} differs from the intended update"

state = json.loads(Path(f"LOG.state-{status}.json").read_text())["state"]["resources.genie_agents.agent1"]["state"]
assert state["etag"] == applied_etag, "the recovered etag was not persisted"
assert {field: state[field] for field in writable_fields} == expected_request
print("Verified complete metadata and definition, original-CAS recorded requests, and the persisted fresh etag.")
