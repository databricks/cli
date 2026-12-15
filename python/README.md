# databricks-bundles

Use Python with [Declarative Automation Bundles](https://docs.databricks.com/aws/en/dev-tools/bundles/) to:
- Define jobs and pipelines as Python code. These jobs can coexist with jobs defined in YAML.
- Dynamically create jobs and pipelines using metadata.
- Modify jobs and pipelines defined in YAML or Python during bundle deployment.

Start with [Bundle configuration in Python](https://docs.databricks.com/aws/en/dev-tools/bundles/python).

See the [Python API reference and guides](https://databricks.github.io/cli/python-preview/),
which are updated on every release. The previous reference at
https://databricks.github.io/cli/python/ no longer receives release updates.

## Getting started

To use `databricks-bundles`, you must first:

1. Install the [Databricks CLI](https://github.com/databricks/cli), version 1.31.0 or above
2. Authenticate to your Databricks workspace if you have not done so already:

   ```bash
   databricks configure
   ```
3. To create a new project, initialize a bundle using the `pydabs` template:

  ```bash
  databricks bundle init pydabs
  ```

## Privacy Notice
Databricks CLI use is subject to the [Databricks License](https://github.com/databricks/cli/blob/main/LICENSE) and [Databricks Privacy Notice](https://www.databricks.com/legal/privacynotice), including any Usage Data provisions.
