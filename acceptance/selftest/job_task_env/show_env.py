import os

# The test server starts the task from its own environment, which may hold a CI
# runner's credentials. As on Databricks compute, the task sees none of them.
print("DATABRICKS_* variables:", sorted(k for k in os.environ if k.startswith("DATABRICKS_")))
print("DATABRICKS_RUNTIME_VERSION:", os.environ.get("DATABRICKS_RUNTIME_VERSION"))
