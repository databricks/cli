"""Run `python -m databricks.bundles.build` in-process for TestInvariant's PyDABs configs.

Reads one JSON request per line (the build's argv, working directory and environment) and writes one
JSON response per line with its stdout, stderr and exit code. A pool of these processes serves every
variant, so the bundles library is imported once per process.
"""

import io
import json
import logging
import os
import sys
import traceback

import databricks.bundles.build as build

_BASE_MODULES = set(sys.modules.keys())
_REAL_STDOUT = sys.stdout
_REAL_STDERR = sys.stderr

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    out_buf = io.StringIO()
    err_buf = io.StringIO()
    rc = 0
    err_msg = ""
    old_cwd = os.getcwd()
    old_env = os.environ.copy()
    old_path = list(sys.path)
    try:
        os.chdir(req["dir"])
        sys.path.insert(0, req["dir"])
        os.environ.clear()
        os.environ.update(req["env"])
        sys.stdout = out_buf
        sys.stderr = err_buf
        logging.root.handlers.clear()
        rc = build.main(req["argv"])
    except SystemExit as e:
        rc = e.code if isinstance(e.code, int) else 1
    except Exception:
        rc = 1
        err_msg = traceback.format_exc()
    finally:
        sys.stdout = _REAL_STDOUT
        sys.stderr = _REAL_STDERR
        sys.path[:] = old_path
        os.environ.clear()
        os.environ.update(old_env)
        os.chdir(old_cwd)
        for mod in list(sys.modules.keys()):
            if mod not in _BASE_MODULES:
                del sys.modules[mod]

    resp = {
        "rc": rc,
        "stdout": out_buf.getvalue(),
        "stderr": err_buf.getvalue(),
        "error": err_msg,
    }
    _REAL_STDOUT.write(json.dumps(resp) + "\n")
    _REAL_STDOUT.flush()
