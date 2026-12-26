# AI Runtime CLI quickstart

This is the runnable example corresponding to the [AI Runtime CLI quickstart](https://docs.databricks.com/aws/en/machine-learning/ai-runtime/quickstart). It uploads `main.py`, runs it on one A10 GPU, and prints a greeting and the GPU name.

`workload.yaml` uses the Databricks AI environment version 6, which includes PyTorch. See [supported environment versions](https://docs.databricks.com/aws/en/machine-learning/ai-runtime/develop-workloads/environment) and [accelerator types](https://docs.databricks.com/aws/en/machine-learning/ai-runtime/connecting/cli/yaml-config#accelerator-types) for current options.

## Run

[Select and verify your workspace profile](https://github.com/databricks-solutions/ai-runtime-cookbook#select-a-workspace-profile) before submitting. Keep that profile selected when [checking status or logs](https://github.com/databricks-solutions/ai-runtime-cookbook#submit-and-monitor).

```bash
databricks air run -f workload.yaml --watch
```

To bring your own stack, replace the `environment` block with Standard environment version 6 and explicit dependencies:

```yaml
environment:
  version: 6
  dependencies:
    - torch==2.11.0
```

CLI runs install these dependencies on every run, so this option adds PyTorch and CUDA wheel download time.
