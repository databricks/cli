"""Checks that every loser names the holder of the lock that was in place while they raced.

argv[1] is the lock file exported during the hold; the rest are the losers' logs. Go prints
the acquisition time as "2006-01-02 15:04:05.999999999 -0700 MST", the lock file has it in RFC 3339.
"""

import json
import re
import sys

lock = json.load(open(sys.argv[1]))
date, clock = re.match(r"(\S+)T([^Z+-]+)", lock["AcquisitionTime"]).groups()
if "." in clock:
    clock = clock.rstrip("0").rstrip(".")
expected = f"{date} {clock}"

named = set()
for path in sys.argv[2:]:
    m = re.search(r"deploy lock acquired by (\S+) at (\S+ \S+) ", open(path).read())
    named.add((m.group(1), m.group(2)) if m else None)

print(f"losers name the holder of the lock: {named == {(lock['User'], expected)}}")
if named != {(lock["User"], expected)}:
    print(f"lock: {lock}, named: {named}")
