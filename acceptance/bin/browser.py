#!/usr/bin/env python3
"""
This script fetches a URL.
It follows redirects if applicable.

Usage: browser.py <url>
"""

import sys
import urllib.error
import urllib.parse
import urllib.request

if len(sys.argv) < 2:
    sys.stderr.write("Usage: browser.py <url>\n")
    sys.exit(1)

url = sys.argv[1]
try:
    # This plays the user's browser, not the CLI under test: keep it out of fault injection
    # (testserver.NoFaultHeader). Redirects keep the header.
    request = urllib.request.Request(url, headers={"X-Databricks-Test-No-Fault": "1"})
    response = urllib.request.urlopen(request)
    if response.status != 200:
        sys.stderr.write(f"Failed to fetch URL: {url} (status {response.status})\n")
        sys.exit(1)
except Exception as e:
    if isinstance(e, urllib.error.HTTPError):
        callback = urllib.parse.urlparse(e.url)
        params = urllib.parse.parse_qs(callback.query)
        # An OAuth callback denial is a rendered page, not a browser launch failure.
        if e.code == 400 and callback.hostname == "localhost" and params.get("error") and params.get("state"):
            sys.exit(0)
    sys.stderr.write(f"Failed to fetch URL: {url} ({e})\n")
    sys.exit(1)

sys.exit(0)
