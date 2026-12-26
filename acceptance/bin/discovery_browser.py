#!/usr/bin/env python3
"""
Simulates the login.databricks.com discovery flow for acceptance tests.

When the CLI opens this "browser" with the login.databricks.com URL,
the script extracts the OAuth parameters from the destination_url,
opens the nested authorization URL on the testserver, and follows its callback.

Usage: discovery_browser.py <url>
"""

import os
import sys
import urllib.parse
import urllib.request

if len(sys.argv) < 2:
    sys.stderr.write("Usage: discovery_browser.py <url>\n")
    sys.exit(1)

url = sys.argv[1]
parsed = urllib.parse.urlparse(url)
top_params = urllib.parse.parse_qs(parsed.query)

destination_url = top_params.get("destination_url", [None])[0]
if not destination_url:
    sys.stderr.write(f"No destination_url found in: {url}\n")
    sys.exit(1)

dest_parsed = urllib.parse.urlparse(destination_url)
dest_params = urllib.parse.parse_qs(dest_parsed.query)

expected_client_id = os.environ.get("DATABRICKS_TEST_CLIENT_ID")
if expected_client_id and dest_params.get("client_id") != [expected_client_id]:
    sys.stderr.write(f"Expected client_id {expected_client_id!r}, got {dest_params.get('client_id')!r}\n")
    sys.exit(1)

if dest_params.get("accept_account_token") != ["true"]:
    sys.stderr.write(f"Expected accept_account_token=true in destination_url: {destination_url}\n")
    sys.exit(1)

redirect_uri = dest_params.get("redirect_uri", [None])[0]
state = dest_params.get("state", [None])[0]

if not redirect_uri or not state:
    sys.stderr.write(f"Missing redirect_uri or state in destination_url: {destination_url}\n")
    sys.exit(1)

# The testserver's host acts as the workspace issuer.
testserver_host = os.environ.get("DATABRICKS_HOST", "")
if not testserver_host:
    sys.stderr.write("DATABRICKS_HOST not set\n")
    sys.exit(1)

# The provider records the nested parameters and issues the corresponding
# principal's token, just as it does for direct browser login.
callback_url = testserver_host.rstrip("/") + destination_url

try:
    # This plays the user's browser, not the CLI under test: keep it out of fault injection
    # (testserver.NoFaultHeader), as browser.py does.
    request = urllib.request.Request(callback_url, headers={"X-Databricks-Test-No-Fault": "1"})
    response = urllib.request.urlopen(request)
    if response.status != 200:
        sys.stderr.write(f"Callback failed: {callback_url} (status {response.status})\n")
        sys.exit(1)
except Exception as e:
    sys.stderr.write(f"Callback failed: {callback_url} ({e})\n")
    sys.exit(1)

sys.exit(0)
