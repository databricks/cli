#!/usr/bin/env python3
"""
Rebuild a deploy by the released v0.293.0 CLI from a fixture written by capture_cli293.py, so
continue_293 can test the current CLI on top of v0.293.0 state without running the binary.

Fails if the bundle's files differ from the ones the fixture was captured from. Otherwise it replays
the captured requests in order. Every id the backend mints differently this time is learned by
comparing each response with the captured one, and rewritten into later requests and the local
state. A request that gets a different status than at capture time fails the replay. File sync
uploads send the local files, which match the captured inputs. Then it writes the local state files
the deploy left: the sync snapshot gets the name and file times this run's v0.293.0 deploy would have
written, so the next deploy uploads nothing that is unchanged.

Usage: replay_cli293.py FIXTURE
"""

import base64
import fnmatch
import hashlib
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

from replay_tfstate import is_backend_value

HOST = os.environ.get("DATABRICKS_HOST", "").rstrip("/")
UNIQUE_NAME = os.environ.get("UNIQUE_NAME", "")
TOKEN = os.environ.get("DATABRICKS_TOKEN", "")
INPUT_CONFIG = os.environ.get("INPUT_CONFIG", "")

FILE_UPLOAD_PREFIX = "/api/2.0/workspace-files/import-file"
SNAPSHOT_GLOB = ".databricks/bundle/*/sync-snapshots/*.json"

RECAPTURE = (
    "Re-capture it with:\n"
    f"  CAPTURE_293=1 go test ./acceptance -run 'TestAccept/bundle/invariant/continue_293/DMS=/INPUT_CONFIG={INPUT_CONFIG}$'"
)

_opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def is_file_upload(path, remote_files):
    path = urllib.parse.unquote(urllib.parse.urlsplit(path).path)
    return path.startswith(FILE_UPLOAD_PREFIX + remote_files + "/")


def walk_local_state():
    out = {}
    for root, _, files in os.walk(".databricks"):
        for name in files:
            path = os.path.join(root, name)
            with open(path) as f:
                out[path.replace(os.sep, "/")] = f.read()
    return dict(sorted(out.items()))


def find_snapshot(local):
    paths = [p for p in local if fnmatch.fnmatch(p, SNAPSHOT_GLOB)]
    if len(paths) != 1:
        sys.exit(f"replay_cli293.py: expected one sync snapshot, found {paths}")
    return paths[0]


def is_input(name):
    # Logs of this test run are synced too, but their content is not an input of the deploy.
    return not os.path.basename(name).startswith("LOG.")


def synced_files(local):
    return [name for name in json.loads(local[find_snapshot(local)])["last_modified_times"] if is_input(name)]


def bundle_files():
    """The files a deploy of the current directory syncs: everything but dot entries and logs."""
    out = []
    for root, dirs, files in os.walk("."):
        dirs[:] = [d for d in dirs if not d.startswith(".")]
        for name in files:
            path = os.path.relpath(os.path.join(root, name)).replace(os.sep, "/")
            if not name.startswith(".") and is_input(path):
                out.append(path)
    return out


def digest(data):
    try:
        # A Windows checkout or render may end text lines with CRLF; that is not a different input.
        data = data.decode().replace("\r\n", "\n").encode()
    except UnicodeDecodeError:
        pass
    return hashlib.sha256(data.replace(UNIQUE_NAME.encode(), b"[UNIQUE_NAME]")).hexdigest()


# Python resources (PyDABs) read environment variables when the deploy runs them.
ENV_READ = re.compile(r"""os\.environ(?:\.get\(|\[)\s*["']([A-Za-z_][A-Za-z0-9_]*)""")


def deploy_inputs(names):
    """Everything the deploy's result depends on: the synced files, the environment variables Python
    code among them reads, and the databricks-bundles code a .venv runs it with."""
    out = {}
    env = set()
    for name in sorted(names):
        with open(name, "rb") as f:
            data = f.read()
        out[name] = digest(data)
        if name.endswith(".py"):
            env.update(ENV_READ.findall(data.decode()))
    for var in sorted(env):
        out["env:" + var] = digest(os.environ.get(var, "").encode())
    library = []
    for root, _, files in os.walk(".venv"):
        rel = os.path.relpath(root, ".venv").replace(os.sep, "/")
        if "site-packages/databricks/bundles" in rel:
            library += [
                (rel.split("site-packages/")[1] + "/" + f, os.path.join(root, f)) for f in files if f.endswith(".py")
            ]
    if library:
        sources = b"".join(name.encode() + b"\0" + open(path, "rb").read() for name, path in sorted(library))
        out["venv:databricks.bundles"] = digest(sources)
    return out


def remap(text, id_map):
    """Replace every captured id with the one minted this run, in one pass and only as a whole token."""
    if not id_map:
        return text
    alternatives = "|".join(re.escape(old) for old in sorted(id_map, key=len, reverse=True))
    return re.sub(rf"(?<![0-9A-Za-z])(?:{alternatives})(?![0-9A-Za-z])", lambda m: id_map[m.group(0)], text)


def learn(old, new, id_map, key=""):
    """Map every backend-minted value that differs between the captured and the replayed response."""
    if isinstance(old, dict) and isinstance(new, dict):
        for k in old.keys() & new.keys():
            learn(old[k], new[k], id_map, k)
    # Lists are not compared: an element could come back in another position, which would pair the
    # wrong ids. Every id the replay needs is in an object field of some response.
    # An id is recognized by its key (some, like a dashboard's 32-char hex id, look like nothing in
    # particular) or by its shape. Short values are left alone: they would also match unrelated text.
    elif old != new and len(str(old)) >= 8 and (key == "id" or key.endswith("_id") or is_backend_value(old)):
        id_map.setdefault(str(old), str(new))


def send(method, path, data, content_type):
    req = urllib.request.Request(HOST + path, data=data, method=method)
    req.add_header("Authorization", "Bearer " + TOKEN)
    req.add_header("User-Agent", "replay_cli293.py")
    if content_type:
        req.add_header("Content-Type", content_type)
    try:
        with _opener.open(req) as resp:
            status, text = resp.status, resp.read().decode()
    except urllib.error.HTTPError as e:
        status, text = e.code, e.read().decode()
    try:
        return status, json.loads(text)
    except json.JSONDecodeError:
        return status, text


def rfc3339(ns):
    seconds, frac = divmod(ns, 10**9)
    return time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime(seconds)) + f".{frac:09d}Z"


def rewrite_snapshot(text):
    # The snapshot's name hashes the host and its file times are the local files' mtimes, both of
    # which belong to this run; v0.293.0 deploying now would have recorded these.
    snapshot = json.loads(text)
    times = snapshot["last_modified_times"]
    for name in times:
        if os.path.exists(name):
            times[name] = rfc3339(os.stat(name).st_mtime_ns)
    name = hashlib.md5((snapshot["host"] + snapshot["remote_path"]).encode()).hexdigest()[:16] + ".json"
    return name, json.dumps(snapshot, indent=2)


def main():
    fixture_path = sys.argv[1]
    if not os.path.exists(fixture_path):
        sys.exit(f"replay_cli293.py: no fixture {fixture_path}.\n{RECAPTURE}")
    with open(fixture_path) as f:
        fixture = json.loads(f.read().replace("[UNIQUE_NAME]", UNIQUE_NAME).replace("[DATABRICKS_URL]", HOST))

    current = deploy_inputs(bundle_files())
    if current != fixture["inputs"]:
        changed = sorted(
            n for n in current.keys() | fixture["inputs"].keys() if current.get(n) != fixture["inputs"].get(n)
        )
        sys.exit(
            f"replay_cli293.py: {fixture_path} was captured from other bundle files (changed: {changed}).\n{RECAPTURE}"
        )

    local = fixture["local"]
    snapshot_path = find_snapshot(local)
    remote_files = json.loads(local[snapshot_path])["remote_path"]

    id_map = {}
    for rec in fixture["requests"]:
        path = remap(rec["path"], id_map)
        if is_file_upload(path, remote_files):
            local_name = urllib.parse.unquote(urllib.parse.urlsplit(path).path)[
                len(FILE_UPLOAD_PREFIX + remote_files) + 1 :
            ]
            with open(local_name, "rb") as f:
                data = f.read()
        elif "body" in rec:
            data = remap(json.dumps(rec["body"]), id_map).encode()
        elif "raw_body" in rec:
            data = remap(rec["raw_body"], id_map).encode()
        elif "body_base64" in rec:
            data = base64.b64decode(rec["body_base64"])
        else:
            data = None
        status, resp = send(rec["method"], path, data, rec.get("content_type"))
        if status != rec["status"]:
            sys.exit(
                f"replay_cli293.py: {rec['method']} {path} returned HTTP {status}, captured {rec['status']}:\n{resp}\n{RECAPTURE}"
            )
        learn(rec.get("response"), resp, id_map)

    for path, text in local.items():
        text = remap(text, id_map)
        if path == snapshot_path:
            name, text = rewrite_snapshot(text)
            path = os.path.join(os.path.dirname(path), name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        # As the CLI writes them: "\n" line ends on every OS.
        with open(path, "w", newline="") as f:
            f.write(text)


if __name__ == "__main__":
    main()
