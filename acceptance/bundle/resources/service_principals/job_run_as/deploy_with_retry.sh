#!/bin/sh
set -eu

# Keep job create requests across retries, but inspect the final folder ACL separately.
if [ -f "$OUT_REQUESTS" ]; then
    jq -c 'select(.method == "POST" and (.path | endswith("/jobs/create")))' "$OUT_REQUESTS" >> "${OUT_REQUESTS}.jobs"
fi
rm -f "$OUT_REQUESTS"
exec "$CLI" bundle deploy -qq
