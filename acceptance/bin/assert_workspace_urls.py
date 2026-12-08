#!/usr/bin/env python3
import json
import sys
from pathlib import Path
from urllib.parse import quote, urlsplit

contract_file, open_file, selected_key = sys.argv[1:]
contract = json.loads(Path(contract_file).read_text())
uid_keys = {"api_project_uid", "api_branch_uid"}
for uid_key in sorted(uid_keys):
    uid = contract.get(uid_key)
    if not isinstance(uid, str) or not uid:
        sys.exit(f"{contract_file}: {uid_key}: expected a nonempty API UID, got {uid!r}")

project_path = "/lakebase/projects/" + quote(contract["api_project_uid"], safe="")
branch_path = project_path + "/branches/" + quote(contract["api_branch_uid"], safe="")
expected_paths = {
    "project_url": project_path,
    "branch_url": branch_path,
    "role_url": branch_path + "/roles-and-databases",
    "database_url": branch_path + "/roles-and-databases",
    "endpoint_url": branch_path + "/computes",
    "schedule_url": branch_path + "/restore",
}
if selected_key not in expected_paths or selected_key not in contract:
    sys.exit(f"{contract_file}: missing or unsupported selected URL field {selected_key!r}")

for url_key in sorted(contract.keys() - uid_keys):
    if url_key not in expected_paths:
        sys.exit(f"{contract_file}: unsupported URL field {url_key!r}")
    actual_url = contract[url_key]
    if not isinstance(actual_url, str) or not actual_url:
        sys.exit(f"{contract_file}: {url_key}: expected a nonempty workspace URL, got {actual_url!r}")
    parsed = urlsplit(actual_url)
    if parsed.scheme not in ("http", "https") or not parsed.netloc:
        sys.exit(f"{contract_file}: {url_key}: expected an absolute workspace URL, got {actual_url!r}")
    expected_path = expected_paths[url_key]
    if parsed.path != expected_path:
        sys.exit(f"{contract_file}: {url_key}: expected path {expected_path!r}, got {parsed.path!r} in {actual_url!r}")
    print(f"{url_key}: {actual_url}")

opened = Path(open_file).read_text()
selected_url = contract[selected_key]
if selected_url not in opened.splitlines():
    sys.exit(f"{open_file}: expected opened URL {selected_url!r}, got {opened!r}")
print(f"opened URL matches {selected_key}")
