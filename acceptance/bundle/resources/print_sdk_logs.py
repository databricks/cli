#!/usr/bin/env python3

import json
import sys

http_prefixes = ("GET /", "PATCH /", "POST /", "PUT /", "DELETE /")

for line in sys.stdin:
    if json.loads(line).get("msg", "").startswith(http_prefixes):
        sys.stdout.write(line)
