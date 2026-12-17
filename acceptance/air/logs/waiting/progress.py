#!/usr/bin/env python3
import json
import os
import sys
import time
import urllib.request
from pathlib import Path

WAITING = "Waiting for GPU compute capacity to become available."
DISPLAY = "Waiting for accelerator compute capacity to become available..."
RICH = "Queue position: 3. Estimated total wait: 3h 14m."
NEXT = "Queue position: 2. Estimated total wait: 3h 14m."
HOST = os.environ["DATABRICKS_HOST"]
TOKEN = os.environ["DATABRICKS_TOKEN"]


def response(path, body):
    request = urllib.request.Request(
        HOST + "/__testserver/fault",
        data=json.dumps(
            {"pattern": "GET " + path, "status_code": 200, "body": json.dumps(body), "times": 10000}
        ).encode(),
        headers={"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(request):
        pass


def run(state):
    response(
        "/api/2.2/jobs/runs/get",
        {
            "run_id": 123,
            "start_time": 1700000000000,
            "state": {
                "life_cycle_state": state,
                **({"result_state": "SUCCESS"} if state == "TERMINATED" else {}),
            },
            "tasks": [{"run_id": 456, "attempt_number": 0, "state": {"life_cycle_state": state}}],
        },
    )


def message(text):
    response("/api/2.2/jobs/runs/get-output", {"ai_runtime_task_output": {"status_message": text}})


def wait_for(path, text):
    deadline = time.monotonic() + 50
    while time.monotonic() < deadline:
        if path.exists() and text in path.read_text(errors="replace"):
            return
        time.sleep(0.02)
    raise AssertionError(f"did not find {text!r} in {path}")


logs_path = "/api/2.0/ai-training/workflows/by-run-id/123/logs"
if sys.argv[1] == "setup":
    run("PENDING")
    message("STATUS:" + WAITING)
    response(logs_path, {"log_records": []})
else:
    path = Path(sys.argv[2])
    separator = "\n" if sys.argv[1] == "advance-pty" else " "
    wait_for(path, DISPLAY)
    message("STATUS:" + WAITING + "\n" + RICH)
    wait_for(path, DISPLAY + separator + RICH)
    message("STATUS:" + WAITING + "\n" + NEXT)
    wait_for(path, DISPLAY + separator + NEXT)
    message("")
    run("RUNNING")
    wait_for(path, "Waiting for run to start (node 0)...")
    response(
        logs_path, {"log_records": [{"record_id": "training", "time_unix_nano": time.time_ns(), "body": "training"}]}
    )
    run("TERMINATED")
