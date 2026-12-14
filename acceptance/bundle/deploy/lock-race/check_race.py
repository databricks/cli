#!/usr/bin/env python3
"""Checks the race from the racers' logs: check_race.py LOCK_FILE DEBUG_LOGS... -- LOSER_LOGS...

LOCK_FILE is the lock exported while the winner held it. Exactly one exclusive create of the
lock may succeed, and the lock in place must be the one it wrote: if the backend's create were
not exclusive, several creates would succeed even when the read-back leaves only one winner.
"""

import json
import re
import sys

args = sys.argv[1:]
lock = json.load(open(args[0]))
debug_logs = args[1 : args.index("--")]
loser_logs = args[args.index("--") + 1 :]

created = []
for path in debug_logs:
    lines = open(path).read().splitlines()
    for n, line in enumerate(lines):
        if not re.search(r"POST \S+/import-file/\S+/deploy\.lock\?overwrite=false$", line):
            continue
        body = []
        for following in lines[n + 1 :]:
            if following.startswith("> "):
                body.append(following[2:])
                continue
            status = re.match(r"< HTTP/\S+ (\d+)", following)
            if status and status.group(1) == "200":
                created.append(json.loads("\n".join(body))["ID"])
            break

print(f"successful lock creates: {len(created)}")
print(f"the lock in place is the one the successful create wrote: {created == [lock['ID']]}")

# Go prints the acquisition time as "2006-01-02 15:04:05.999999999 -0700 MST", the lock file in RFC 3339
# (RFC3339Nano); both drop trailing zeros of the fraction, so only the separators differ.
date, clock = re.match(r"(\S+)T([^Z+-]+)", lock["AcquisitionTime"]).groups()
named = set()
for path in loser_logs:
    m = re.search(r"deploy lock acquired by (\S+) at (\S+ \S+) ", open(path).read())
    named.add((m.group(1), m.group(2)) if m else None)
print(f"every loser names the lock in place: {named == {(lock['User'], f'{date} {clock}')}}")
