#!/usr/bin/env python3
"""Assert raw Postgres API UIDs match workspace URLs before normalization.

Build a contract with --build-contract [--add-replacements] PROJECT BRANCH
[--summary SUMMARY] [--url-field NAME=TYPE.KEY ...], or validate
CONTRACT OPEN_OUTPUT SELECTED_KEY.
"""

import argparse
import json
import sys
from pathlib import Path
from urllib.parse import quote, urlsplit

build_contract = "--build-contract" in sys.argv[1:]
parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
if build_contract:
    parser.add_argument("--build-contract", action="store_true", help="Build a contract from retained API responses")
    parser.add_argument(
        "--add-replacements", action="store_true", help="Register the API UIDs for golden normalization"
    )
    parser.add_argument("project_file")
    parser.add_argument("branch_file")
    parser.add_argument("--summary", dest="summary_file", help="Read resource URLs from this bundle summary JSON file")
    parser.add_argument(
        "--url-field",
        dest="url_fields",
        action="append",
        default=[],
        metavar="NAME=TYPE.KEY",
        help="Include this resource URL in the contract (repeatable)",
    )
else:
    parser.add_argument("contract_file")
    parser.add_argument("open_file")
    parser.add_argument("selected_key")
args = parser.parse_args()

if build_contract:
    if args.url_fields and not args.summary_file:
        parser.error("--url-field requires --summary")
    contract = {}
    for resource_type, response_file in (("project", args.project_file), ("branch", args.branch_file)):
        uid = json.loads(Path(response_file).read_text()).get("uid")
        if not isinstance(uid, str) or not uid:
            sys.exit(f"{response_file}: uid: expected a nonempty API UID, got {uid!r}")
        contract[f"api_{resource_type}_uid"] = uid
    if args.summary_file:
        summary = json.loads(Path(args.summary_file).read_text())["resources"]
        for url_field in args.url_fields:
            field_name, resource_name = url_field.split("=", 1)
            resource_type, resource_key = resource_name.split(".", 1)
            contract[field_name] = summary[resource_type][resource_key]["url"]
    if args.add_replacements:
        sys.path.insert(0, str(Path(__file__).parent))
        from add_repl import add_repl

        add_repl(contract["api_project_uid"], "PROJECT_UID")
        add_repl(contract["api_branch_uid"], "BRANCH_UID")
    print(json.dumps(contract, indent=2))
    sys.exit(0)

contract_file, open_file, selected_key = args.contract_file, args.open_file, args.selected_key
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
