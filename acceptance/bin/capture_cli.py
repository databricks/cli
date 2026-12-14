#!/usr/bin/env python3
"""
Capture a deploy by a released CLI as a fixture, so a test can rebuild that deploy with replay_cli.py
instead of running the old binary.

Runs CMD with DATABRICKS_HOST pointed at a local proxy that forwards to the workspace and records every
request with its response, then writes FIXTURE with:
  - inputs:   sha256 of each file the deploy synced (logs excluded) and of the environment variables
              its Python code reads, to detect a stale fixture;
  - requests: the requests in the order they arrived, with their responses;
  - local:    the files the deploy left under .databricks.
The run's host and UNIQUE_NAME are normalized to placeholders so the fixture is frozen.

Usage: capture_cli.py VERSION FIXTURE CMD [ARGS...]

VERSION is the release CMD runs, e.g. 0.293.0; the capture fails if the state says otherwise.
"""

import base64
import http.server
import json
import os
import subprocess
import sys
import threading
import urllib.error
import urllib.request

from replay_cli import (
    HOST,
    UNIQUE_NAME,
    bundle_files,
    deploy_inputs,
    find_snapshot,
    is_file_upload,
    synced_files,
    walk_local_state,
)

# Deploy plumbing with no effect on the state the next deploy reads.
SKIP_PATHS = ("/telemetry-ext",)

# Forwarded as-is; hop-by-hop and length headers are recomputed by urllib.
FORWARD_HEADERS = ("Authorization", "Content-Type", "User-Agent", "Accept")

_opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def decode_body(data):
    if not data:
        return {}
    try:
        text = data.decode()
    except UnicodeDecodeError:
        return {"body_base64": base64.b64encode(data).decode()}
    try:
        return {"body": json.loads(text)}
    except json.JSONDecodeError:
        return {"raw_body": text}


RECORDS = []
RECORDS_LOCK = threading.Lock()


class Recorder(http.server.BaseHTTPRequestHandler):
    def read_body(self):
        if self.headers.get("Transfer-Encoding") == "chunked":
            data = b""
            while True:
                size = int(self.rfile.readline().strip(), 16)
                if size == 0:
                    self.rfile.readline()
                    return data
                data += self.rfile.read(size)
                self.rfile.readline()
        return self.rfile.read(int(self.headers.get("Content-Length") or 0))

    def handle_one(self):
        # Reserve the slot on arrival: a request that depends on another's response arrives after it,
        # so arrival order is an order the replay can issue them in one by one.
        with RECORDS_LOCK:
            record = {"method": self.command, "path": self.path}
            if self.headers.get("Content-Type"):
                record["content_type"] = self.headers["Content-Type"]
            if not self.path.startswith(SKIP_PATHS):
                RECORDS.append(record)
        data = self.read_body()
        headers = {h: self.headers[h] for h in FORWARD_HEADERS if self.headers.get(h)}
        req = urllib.request.Request(HOST + self.path, data=data or None, method=self.command, headers=headers)
        try:
            with _opener.open(req) as resp:
                status, resp_headers, resp_data = resp.status, resp.headers, resp.read()
        except urllib.error.HTTPError as e:
            status, resp_headers, resp_data = e.code, e.headers, e.read()
        except OSError as e:
            # The deploy may retry and succeed, but this record could not be replayed; fail the capture.
            record["proxy_error"] = str(e)
            status, resp_headers, resp_data = 502, {}, str(e).encode()

        record.update(decode_body(data))
        record["status"] = status
        # Only a JSON response can carry ids for the replay to learn.
        response = decode_body(resp_data).get("body")
        if response is not None:
            record["response"] = response

        self.send_response(status)
        if resp_headers.get("Content-Type"):
            self.send_header("Content-Type", resp_headers["Content-Type"])
        self.send_header("Content-Length", str(len(resp_data)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(resp_data)

    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = do_HEAD = handle_one

    def log_message(self, format, *args):
        pass


def main():
    version, fixture_path, cmd = sys.argv[1], sys.argv[2], sys.argv[3:]
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Recorder)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    proxy = f"http://127.0.0.1:{server.server_address[1]}"

    env = dict(os.environ, DATABRICKS_HOST=proxy)
    returncode = subprocess.run(cmd, env=env).returncode
    server.shutdown()
    if returncode != 0:
        sys.exit(returncode)

    failed = [f"{r['method']} {r['path']}: {r['proxy_error']}" for r in RECORDS if "proxy_error" in r]
    if failed:
        sys.exit("capture_cli.py: the proxy could not forward:\n" + "\n".join(failed))

    local = walk_local_state()
    # The fixture stands for VERSION; make sure CMD was that binary.
    # deployment.json is always written; resources.json only when the deploy has resources the release knows.
    versions = {
        json.loads(text)["cli_version"]
        for path, text in local.items()
        if path.endswith(("/deployment.json", "/resources.json"))
    }
    if versions != {version}:
        sys.exit(f"capture_cli.py: expected state written by v{version}, got {versions}")
    synced = synced_files(local)
    # replay_cli.py finds the inputs by walking the directory; that has to be the set the deploy synced.
    if sorted(synced) != sorted(bundle_files()):
        sys.exit(f"capture_cli.py: synced {sorted(synced)}, but the directory has {sorted(bundle_files())}")
    # File sync uploads are not stored: replay uploads the same local files, which the inputs pin.
    remote_files = json.loads(local[find_snapshot(local)])["remote_path"]
    for record in RECORDS:
        if is_file_upload(record["path"], remote_files):
            for key in ("body", "raw_body", "body_base64"):
                record.pop(key, None)
    fixture = {
        "inputs": deploy_inputs(synced),
        "requests": RECORDS,
        "local": local,
    }
    text = json.dumps(fixture, indent=1, sort_keys=False) + "\n"
    # The CLI saw the proxy as its host, the requests went to the workspace; both are the run's host.
    # Longer first: one may be a prefix of the other (port 4000 vs 40001).
    for host in sorted((proxy, HOST), key=len, reverse=True):
        text = text.replace(host, "[DATABRICKS_URL]")
    # UNIQUE_NAME is a long random per-run token, so a plain replace is safe.
    text = text.replace(UNIQUE_NAME, "[UNIQUE_NAME]")

    os.makedirs(os.path.dirname(fixture_path), exist_ok=True)
    with open(fixture_path, "w") as f:
        f.write(text)


if __name__ == "__main__":
    main()
