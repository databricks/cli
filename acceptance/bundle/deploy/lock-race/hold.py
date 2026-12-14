#!/usr/bin/env python3
"""Deploy hooks that make the racers contend: argv[1] is "start" (predeploy) or "hold" (postdeploy).

start: waits until every racer reached predeploy, so their lock creates go out together.
hold: runs while the deploy still holds the lock and keeps it until the script says so.
"""

import os
import pathlib
import sys
import time

racer = os.environ["RACER"]
racers = int(os.environ["RACERS"])
phase = sys.argv[1]
pathlib.Path(f"LOG.{phase}.{racer}").touch()


def wait_for(done, what):
    deadline = time.monotonic() + 120
    while not done():
        if time.monotonic() > deadline:
            raise SystemExit(f"racer {racer}: timed out waiting for {what}")
        time.sleep(0.05)


if phase == "start":
    wait_for(lambda: len(list(pathlib.Path().glob("LOG.start.*"))) >= racers, "all racers")
else:
    wait_for(lambda: pathlib.Path("LOG.release").exists(), "LOG.release")
