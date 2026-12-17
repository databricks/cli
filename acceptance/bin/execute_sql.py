#!/usr/bin/env python3
"""
Runs a SQL statement on the test warehouse (TEST_DEFAULT_WAREHOUSE_ID) and prints
the rows of its result as JSON, if it has any. Fails if the statement fails.

Example:
  execute_sql.py 'SELECT * FROM `main`.`s`.`orders`'
"""

import json
import sys

from util import run_statements

(response,) = run_statements([sys.argv[1]])
rows = (response.get("result") or {}).get("data_array")
if rows is not None:
    print(json.dumps(rows))
