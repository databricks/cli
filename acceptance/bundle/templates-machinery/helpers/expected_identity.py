"""Print the user_name, short_name and is_service_principal values that the bundle init
helpers should render for the `current-user me` JSON on stdin, following libs/iamutil."""

import json
import re
import sys
import uuid

user = json.load(sys.stdin)
name = user.get("userName", "")
try:
    uuid.UUID(name)
    is_sp = True
except ValueError:
    is_sp = False

short = user.get("displayName") if is_sp and user.get("displayName") else name
short = short.split("@", 1)[0].lower()
short = "".join(c if c.isalpha() or c.isdigit() else "_" for c in short)
short = re.sub("_+", "_", short).strip("_")

print(f"user_name: {name}")
print(f"short_name: {short}")
print(f"is_service_principal: {str(is_sp).lower()}")
