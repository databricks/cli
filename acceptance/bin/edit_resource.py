#!/usr/bin/env python3
"""
Implements get / update / set for a given resource.

Fetches a given resource by id from the backend, executes Python code read from stdin and updates the resource.
"""

import argparse
import json
import os
import pprint
import sys

sys.path.insert(0, os.path.dirname(__file__))
import util
from util import run, run_json

CLI = os.environ["CLI"]


# Each class should be named after CLI command group and implement get(id) and set(id, value) methods:


class jobs:
    def get(self, job_id):
        return run_json([CLI, "jobs", "get", job_id])["settings"]

    def set(self, job_id, value):
        payload = {"job_id": job_id, "new_settings": value}
        return run([CLI, "jobs", "reset", job_id, "--json", json.dumps(payload)])


class pipelines:
    def get(self, pipeline_id):
        return run_json([CLI, "pipelines", "get", pipeline_id])["spec"]

    def set(self, pipeline_id, value):
        return run([CLI, "pipelines", "update", pipeline_id, "--json", json.dumps(value)])


class materialization_sets:
    def get(self, set_id):
        return run_json([CLI, "api", "get", f"/api/2.0/feature-engineering/materialization-sets/{set_id}"])

    def set(self, set_id, value):
        value["materialization_set_id"] = set_id
        return run(
            [
                CLI,
                "api",
                "patch",
                f"/api/2.0/feature-engineering/materialization-sets/{set_id}?update_mask=*",
                "--json",
                json.dumps(value),
            ]
        )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("type")
    parser.add_argument("id")
    parser.add_argument("-v", "--verbose", action="store_true")
    args = parser.parse_args()

    util.VERBOSE = args.verbose

    script = sys.stdin.read()

    klass = globals()[args.type]
    instance = klass()

    data = instance.get(args.id)
    my_locals = {"r": data}

    try:
        exec(script, my_locals)
    except Exception:
        pprint.pprint(my_locals)
        raise

    instance.set(args.id, my_locals["r"])


if __name__ == "__main__":
    main()
