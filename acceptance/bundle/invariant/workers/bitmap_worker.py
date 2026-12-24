"""Decode bundle bitmaps for TestInvariant's validate_bitmap suite.

Reads one JSON request per line, {"encoded": "<bitmap>"}, and writes one JSON response per line:
{"text": ..., "json": ...} with both decodings, or {"error": ...}. One process serves every variant,
so databricks.bundles._bitmap is imported once.
"""

import json
import sys
from databricks.bundles._bitmap import decode, decode_json

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        req = json.loads(line)
        encoded = req["encoded"]
        text = "".join(l + "\n" for l in decode(encoded))
        js = json.dumps(decode_json(encoded), indent=2) + "\n"
        resp = {"text": text, "json": js}
    except Exception as e:
        resp = {"error": str(e)}
    sys.stdout.write(json.dumps(resp) + "\n")
    sys.stdout.flush()
