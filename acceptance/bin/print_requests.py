#!/usr/bin/env python3
"""
Analyzes out.requests.json in test root dir and pretty prints HTTP requests.

By default ignores requests with method==GET (unless --get option is passed).
Free standing arguments are substrings matching path.
If argument starts with ! then it's a negation filter.

Examples:
  print_requests.py //jobs                              # Show non-GET requests with /jobs in path
  print_requests.py --get //jobs                        # Show all requests with /jobs in path
  print_requests.py --sort '^//import-file/'            # Show non-GET requests, exclude /import-file/, sort output
  print_requests.py --keep //jobs                       # Show requests and do not delete out.requests.json afterwards
  print_requests.py //api/2.0/repos/snapshots --method DELETE  # Show only DELETE to that path

This replaces custom jq wrappers like:
  jq --sort-keys 'select(.method != "GET" and (.path | contains("/jobs")))' < out.requests.txt

>>> test_requests = [
...     {"method": "GET", "path": "/api/2.0/clusters/list"},
...     {"method": "POST", "path": "/api/2.1/jobs/create", "body": {"name": "test"}},
...     {"method": "GET", "path": "/api/2.0/jobs/123"},
...     {"method": "PUT", "path": "/api/2.0/jobs/123", "body": {"name": "updated"}},
...     {"method": "POST", "path": "/api/2.0/workspace/import-file/test.py"},
...     {"method": "DELETE", "path": "/api/2.0/jobs/123"}
... ]

>>> def short_name(x):
...   ind = test_requests.index(x)
...   return f'R{ind} {x["method"]}'
>>> def test(*args):
...   r = filter_requests(*args)
...   for x in r:
...      print(short_name(x))

>>> test(test_requests, ["//jobs"], False, False)
R1 POST
R3 PUT
R5 DELETE

>>> test(test_requests, ["//jobs"], True, False)
R1 POST
R2 GET
R3 PUT
R5 DELETE

>>> test(test_requests, ["^//import-file/"], False, False)
R1 POST
R3 PUT
R5 DELETE

>>> # Test multiple positive filters (OR logic)
>>> test(test_requests, ["//clusters", "//import-file"], True, False)
R0 GET
R4 POST

>>> # Test positive + negative filters (AND logic)
>>> test(test_requests, ["//api", "^/jobs"], False, False)
R4 POST

>>> # --unique collapses consecutive duplicate requests (like uniq), e.g. repeated GET polls
>>> dup_requests = [
...     {"method": "POST", "path": "/api/2.0/idx", "body": {"n": 1}},
...     {"method": "GET", "path": "/api/2.0/idx"},
...     {"method": "GET", "path": "/api/2.0/idx"},
... ]
>>> [x["method"] for x in filter_requests(dup_requests, ["//idx"], True, False, unique=True)]
['POST', 'GET']

>>> # Only consecutive duplicates collapse; a repeat after another request is kept
>>> seq = [
...     {"method": "GET", "path": "/api/2.0/idx"},
...     {"method": "DELETE", "path": "/api/2.0/idx"},
...     {"method": "GET", "path": "/api/2.0/idx"},
...     {"method": "GET", "path": "/api/2.0/idx"},
... ]
>>> [x["method"] for x in filter_requests(seq, ["//idx"], True, False, unique=True)]
['GET', 'DELETE', 'GET']
"""

import argparse
import json
import os
import sys
from pathlib import Path

# I've originally tried ADD_PREFIX to be empty, so you can just do "print_requests.py /jobs"
# However, that causes test to fail on Windows CI because "/jobs" becomes "C:/Program Files/Git/jobs"
# This behavior can be disabled with MSYS_NO_PATHCONV=1 but that causes other failures, so we require extra slash here.
ADD_PREFIX = "/"
NEGATE_PREFIX = "^/"

# What --nostamp deletes. A job create sends the deployment block at the top level, an
# update nests it under new_settings.
STAMP_FIELDS = [
    "deployment.deployment_id",
    "deployment.version_id",
    "new_settings.deployment.deployment_id",
    "new_settings.deployment.version_id",
]


def read_json_many(s):
    result = []

    try:
        dec = json.JSONDecoder()
        pos = 0
        n = len(s)
        while True:
            # skip whitespace between objects
            while pos < n and s[pos].isspace():
                pos += 1
            if pos >= n:
                break
            obj, idx = dec.raw_decode(s, pos)
            result.append(obj)
            pos = idx

    except Exception as ex:
        sys.exit(str(ex))

    if not result and s:
        sys.stderr.write(f"WARNING: could not parse {len(s)} chars: {s!r}\n")

    return result


# quick self-test
test = '{"method": "GET"}\n{"method":\n"POST"\n}\n'
result = read_json_many(test)
assert result == [{"method": "GET"}, {"method": "POST"}], result


# DMS_PATH is the deployment metadata service's prefix; see filter_requests.
DMS_PATH = "/api/2.0/bundle"


def filter_requests(
    requests, path_filters, include_get, should_sort, unique=False, method_filter=None, include_dms=False
):
    """Filter requests based on method and path filters."""
    positive_filters = []
    negative_filters = []

    for f in path_filters:
        if f.startswith(ADD_PREFIX):
            positive_filters.append(f.removeprefix(ADD_PREFIX))
        elif f.startswith(NEGATE_PREFIX):
            negative_filters.append(f.removeprefix(NEGATE_PREFIX))
        else:
            sys.exit(f"Unrecognized filter: {f!r}")

    # Deployment-history requests carry the resource key in the path
    # (.../operations/jobs.foo), so a filter like //jobs matches them too and every test
    # that records one resource type would pick these up in the recording run. Excluded
    # unless --dms asks for them.
    if not include_dms:
        negative_filters.append(DMS_PATH)

    filtered_requests = []
    for req in requests:
        if method_filter:
            # --method overrides the default GET exclusion
            if req.get("method") != method_filter:
                continue
        elif req.get("method") == "GET" and not include_get:
            # Skip GET requests unless include_get is True
            continue

        # Apply path filters
        path = req.get("path", "")
        should_include = True

        # Check positive filters - if any exist, at least one must match (OR logic)
        if positive_filters:
            has_match = any(f in path for f in positive_filters)
            if not has_match:
                should_include = False

        # Check negative filters - if any match, exclude the request (AND logic with positive)
        if should_include and negative_filters:
            has_negative_match = any(f in path for f in negative_filters)
            if has_negative_match:
                should_include = False

        if should_include:
            filtered_requests.append(req)

    if should_sort:
        filtered_requests.sort(key=str)

    if unique:
        deduped = []
        for req in filtered_requests:
            if not deduped or deduped[-1] != req:
                deduped.append(req)
        filtered_requests = deduped

    return filtered_requests


def range_of(req):
    """Return the (start, end) of a request's "Range: bytes=START-END" header, or None.

    >>> range_of({"headers": {"Range": ["bytes=10-19"]}})
    (10, 19)
    >>> range_of({"headers": {"Range": ["bytes=10-"]}}) is None
    True
    >>> range_of({"method": "GET"}) is None
    True
    """
    values = (req.get("headers") or {}).get("Range") or []
    if len(values) != 1 or not values[0].startswith("bytes="):
        return None
    start, _, end = values[0].removeprefix("bytes=").partition("-")
    if not start.isdigit() or not end.isdigit():
        return None
    return int(start), int(end)


def drop_resumed_ranges(requests):
    """Drop a ranged request that resumes another: same method and path, same range end, a later start.

    A download whose connection breaks mid-body asks for the rest of the range from the byte it
    reached. Where it breaks depends on the OS and the load (macOS can fail a loopback write with
    ENOBUFS), so a golden of these requests would change from run to run.

    >>> req = lambda r: {"method": "GET", "path": "/f", "headers": {"Range": [r]}}
    >>> [x["headers"]["Range"][0] for x in drop_resumed_ranges([req("bytes=0-9"), req("bytes=4-9"), req("bytes=10-19")])]
    ['bytes=0-9', 'bytes=10-19']
    >>> len(drop_resumed_ranges([req("bytes=0-9"), req("bytes=0-9")]))
    2
    """
    starts = {}
    for req in requests:
        r = range_of(req)
        if r is not None:
            key = (req.get("method"), req.get("path"), r[1])
            starts[key] = min(starts.get(key, r[0]), r[0])
    result = []
    for req in requests:
        r = range_of(req)
        if r is not None and r[0] > starts[(req.get("method"), req.get("path"), r[1])]:
            continue
        result.append(req)
    return result


def del_query(requests, keys):
    """Delete the query parameters named in keys from each request, before any sorting.

    A volatile parameter such as expire_time is masked in the output, but --sort compares raw
    records, so two files' requests would sort by the second their URL was minted in.

    acceptance/selftest/print_requests_del_query checks that main() deletes them before sorting.

    >>> del_query([{"method": "POST", "q": {"expire_time": "T", "path": "/a"}}, {"method": "GET"}], ["expire_time"])
    [{'method': 'POST', 'q': {'path': '/a'}}, {'method': 'GET'}]
    """
    for req in requests:
        query = req.get("q")
        if isinstance(query, dict):
            for key in keys:
                query.pop(key, None)
    return requests


def summary_line(req):
    """Format a request as "METHOD path key=value ...", query keys sorted.

    >>> summary_line({"method": "GET", "path": "/api/2.0/workspace/get-status", "q": {"path": "/a", "return_export_info": "true"}})
    'GET /api/2.0/workspace/get-status path=/a return_export_info=true'
    >>> summary_line({"method": "POST", "path": "/api/2.1/jobs/create", "body": {"name": "x"}})
    'POST /api/2.1/jobs/create'
    """
    parts = [req.get("method", ""), req.get("path", "")]
    parts += [f"{k}={v}" for k, v in sorted(req.get("q", {}).items())]
    return " ".join(parts)


def del_path(body, field):
    """Delete field from body. A dotted field descends into nested objects, e.g.
    deployment.version_id removes only that key from the deployment block."""
    *parents, leaf = field.split(".")
    for name in parents:
        body = body.get(name)
        if not isinstance(body, dict):
            return
    body.pop(leaf, None)


def is_batch_operation_update(req):
    return req.get("method") == "POST" and req.get("path", "").endswith("/operations:batchUpdate")


def split_batch_operation_updates(requests):
    """Print a deployment-history batch update as one request per operation it updates.

    Which operations share a batch depends on how many were waiting when the CLI sent it, so a
    golden of whole batches would change from run to run.

    >>> batch = {"method": "POST", "path": "/v/1/operations:batchUpdate", "body": {"requests": [{"operation": {"name": "a"}}, {"operation": {"name": "b"}}]}}
    >>> [req["body"] for req in split_batch_operation_updates([batch])]
    [{'operation': {'name': 'a'}}, {'operation': {'name': 'b'}}]
    """
    result = []
    for req in requests:
        if is_batch_operation_update(req):
            result.extend(dict(req, body=entry) for entry in (req.get("body") or {}).get("requests", []))
        else:
            result.append(req)
    return result


def fold_pending_operation_writes(requests):
    """Drop a deployment-history write that marks an operation PENDING when a later write to
    the same operation follows, and drop sequence_id from every operation write.

    A recreate writes an operation twice: the drop marks it PENDING, the save (or failure)
    finishes it. The CLI uploads writes in the background and merges a write still waiting
    to be sent into the next one for the same resource, so depending on timing the service
    gets one write at sequence_id 0 or two at 0 and 1. Folding makes both read the same.
    A write is a PATCH of one operation, or one entry of a batch update split per operation.

    >>> pending = {"method": "PATCH", "path": "/v/1/operations/a", "body": {"sequence_id": 0, "status": "OPERATION_STATUS_PENDING"}}
    >>> done = {"method": "PATCH", "path": "/v/1/operations/a", "body": {"sequence_id": 1, "status": "OPERATION_STATUS_SUCCEEDED"}}
    >>> merged = {"method": "PATCH", "path": "/v/1/operations/a", "body": {"sequence_id": 0, "status": "OPERATION_STATUS_SUCCEEDED"}}
    >>> fold_pending_operation_writes([pending, done]) == fold_pending_operation_writes([merged])
    True
    >>> fold_pending_operation_writes([pending, done])
    [{'method': 'PATCH', 'path': '/v/1/operations/a', 'body': {'status': 'OPERATION_STATUS_SUCCEEDED'}}]
    >>> fold_pending_operation_writes([pending])
    [{'method': 'PATCH', 'path': '/v/1/operations/a', 'body': {'status': 'OPERATION_STATUS_PENDING'}}]
    >>> entry = lambda seq, status: {"method": "POST", "path": "/v/1/operations:batchUpdate", "body": {"operation": {"name": "a", "sequence_id": seq, "status": status}}}
    >>> fold_pending_operation_writes([entry(0, "OPERATION_STATUS_PENDING"), entry(1, "OPERATION_STATUS_SUCCEEDED")])
    [{'method': 'POST', 'path': '/v/1/operations:batchUpdate', 'body': {'operation': {'name': 'a', 'status': 'OPERATION_STATUS_SUCCEEDED'}}}]
    """

    def written_operation(req):
        """Return the operation a write names and the fields it sends, or None for other requests."""
        body = req.get("body") or {}
        if req.get("method") == "PATCH" and "/operations/" in req.get("path", ""):
            return req["path"], body
        if is_batch_operation_update(req):
            operation = body.get("operation") or {}
            return operation.get("name"), operation
        return None

    result = []
    for i, req in enumerate(requests):
        written = written_operation(req)
        if written is None:
            result.append(req)
            continue
        name, fields = written
        if fields.get("status") == "OPERATION_STATUS_PENDING" and any(
            (later := written_operation(r)) is not None and later[0] == name for r in requests[i + 1 :]
        ):
            continue
        fields = {k: v for k, v in fields.items() if k != "sequence_id"}
        if is_batch_operation_update(req):
            result.append(dict(req, body=dict(req["body"], operation=fields)))
        else:
            result.append(dict(req, body=fields))
    return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("path_filters", nargs="*", help="Path substring filters")
    parser.add_argument("-v", "--verbose", action="store_true", help="Enable diagnostic messages")
    parser.add_argument("--get", action="store_true", help="Include GET requests (excluded by default)")
    parser.add_argument(
        "--dms",
        action="store_true",
        help="Include deployment-history requests (excluded by default; see filter_requests)",
    )
    parser.add_argument("--keep", action="store_true", help="Keep out.requests.json file after processing")
    parser.add_argument("--sort", action="store_true", help="Sort requests before output")
    parser.add_argument(
        "--unique",
        action="store_true",
        help="Collapse consecutive duplicate requests (like uniq), e.g. repeated GET polls",
    )
    parser.add_argument(
        "--drop-resumes",
        action="store_true",
        help="Drop ranged requests that resume a broken one from the byte it reached. See drop_resumed_ranges.",
    )
    parser.add_argument("--method", metavar="METHOD", help="Only show requests with this HTTP method (e.g. DELETE)")
    parser.add_argument("--oneline", action="store_true", help="Print output with one request per line")
    parser.add_argument(
        "--summary",
        action="store_true",
        help="Print only method, path and query of each request, one per line, so a test can "
        "assert which calls a command makes without their bodies.",
    )
    parser.add_argument(
        "--del-body",
        action="append",
        default=[],
        metavar="FIELDS",
        help="Comma-separated body fields to delete from each request (repeatable). Use for "
        "body fields that diverge between deployment engines, e.g. identity fields the "
        "terraform provider serializes into the body but the direct engine sends as query params.",
    )
    parser.add_argument(
        "--del-field",
        action="append",
        default=[],
        metavar="FIELDS",
        help="Comma-separated top-level request fields to delete (repeatable). Unlike "
        "--del-body, which edits the parsed JSON body, this drops a field of the request "
        "record itself, e.g. raw_body for a binary upload payload.",
    )
    parser.add_argument(
        "--nostamp",
        action="store_true",
        help="Drop the deployment stamp (deployment_id, version_id) from job and pipeline "
        "bodies, so a test asserts the same requests whether or not deployment history "
        "recording is on. Shorthand for the --del-body fields it implies.",
    )
    parser.add_argument(
        "--fold-pending",
        action="store_true",
        help="Fold the PENDING write of a recreated resource into the write that finishes it, and "
        "drop operation sequence_ids, so a test reads the same whether or not the CLI merged them. "
        "See fold_pending_operation_writes.",
    )
    parser.add_argument(
        "--del-query",
        action="append",
        default=[],
        metavar="KEYS",
        help="Comma-separated query parameters to delete from each request (repeatable), before "
        "--sort, so a volatile parameter such as expire_time doesn't decide the order.",
    )
    parser.add_argument("--fname", default=os.environ["OUT_REQUESTS"])
    args = parser.parse_args()

    del_body_fields = [field for group in args.del_body for field in group.split(",")]
    if args.nostamp:
        del_body_fields += STAMP_FIELDS
    del_fields = [field for group in args.del_field for field in group.split(",")]

    fname = Path(args.fname)
    test_tmp_dir = os.environ.get("TEST_TMP_DIR")
    if test_tmp_dir and not fname.is_absolute():
        requests_file = Path(test_tmp_dir) / fname
    else:
        requests_file = fname

    if not requests_file.exists():
        sys.exit(f"File {requests_file.as_posix()} not found")

    with open(requests_file) as fobj:
        data = fobj.read()

    if not data:
        return

    requests = split_batch_operation_updates(read_json_many(data))
    del_query(requests, [key for group in args.del_query for key in group.split(",")])
    filtered_requests = filter_requests(
        requests, args.path_filters, args.get, args.sort, args.unique, args.method, args.dms
    )
    if args.drop_resumes:
        filtered_requests = drop_resumed_ranges(filtered_requests)
    if args.fold_pending:
        filtered_requests = fold_pending_operation_writes(filtered_requests)

    for req in filtered_requests:
        body = req.get("body")
        if isinstance(body, dict):
            for field in del_body_fields:
                del_path(body, field)
        for field in del_fields:
            req.pop(field, None)
    if args.verbose:
        print(
            f"Read {len(data)} chars, {len(requests)} requests, {len(filtered_requests)} after filtering",
            file=sys.stderr,
            flush=True,
        )

    if args.summary:
        lines = [summary_line(req) for req in filtered_requests]
        # Sorted after formatting: concurrent requests are recorded in arrival order, and the
        # summary drops the fields --sort would otherwise break ties on.
        if args.sort:
            lines.sort()
        for line in lines:
            print(line)
        filtered_requests = []

    for req in filtered_requests:
        if args.oneline:
            print(json.dumps(req))
        else:
            print(json.dumps(req, indent=2))

    if not args.keep:
        requests_file.unlink()


if __name__ == "__main__":
    main()
