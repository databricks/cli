"""Holds the deploy lock (postdeploy runs before the deploy releases it) until the script says so."""

import os
import pathlib
import time

racer = os.environ["RACER"]
pathlib.Path(f"LOG.held.{racer}").touch()
deadline = time.monotonic() + 300
while not pathlib.Path("LOG.release").exists():
    if time.monotonic() > deadline:
        raise SystemExit(f"racer {racer}: LOG.release did not appear")
    time.sleep(0.2)
