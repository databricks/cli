import os

print("DATABRICKS_ACCOUNT_ID=" + os.environ.get("DATABRICKS_ACCOUNT_ID", ""))
print("DATABRICKS_AUTH_TYPE=" + os.environ.get("DATABRICKS_AUTH_TYPE", ""))
