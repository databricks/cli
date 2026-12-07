---
name: Bug report for Declarative Automation Bundles
about: Use this to report an issue with Declarative Automation Bundles.
labels: ["DABs", "Bug"]
title: ''
---

### Describe the issue
A clear and concise description of what the issue is

### Configuration
Please provide a minimal reproducible configuration for the issue

### Steps to reproduce the behavior
Please list the steps required to reproduce the issue, for example:
1. Run `databricks bundle deploy ...`
2. Run `databricks bundle run ...`
3. See error

### Expected Behavior
Clear and concise description of what should have happened

### Actual Behavior
Clear and concise description of what actually happened

### Environment
- CLI version (run `databricks --version`):
- Operating system:
- Output of `databricks auth describe`, with the host, user and account ID redacted (shows the authentication type, or why authentication failed):

### Is this a regression?
Did this work in a previous version of the CLI? If so, which versions did you try?

### Detailed plan
If relevant, please provide redacted output of `databricks bundle plan -o json -t <your target>`. The plan includes reasons for a given action per resource.

### Debug Logs
Output logs if you run the command with debug logs enabled. Example: `databricks bundle deploy --log-level=debug`. Redact tokens, hostnames and other secrets.

### Prompt
A self-contained prompt that a coding agent could follow to reproduce the bug and find the cause. Include the context from this issue it needs, the expected behavior, and how to verify a fix. If you used an AI assistant to investigate, separate verified facts (reproduced output) from guesses.
