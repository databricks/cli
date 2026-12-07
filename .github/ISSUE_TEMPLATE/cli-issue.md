---
name: Bug report for the CLI
about: Use this to report an issue with the CLI.
title: ''
labels: ["CLI", "Bug"]
---

### Describe the issue
A clear and concise description of what the issue is

### Steps to reproduce the behavior
Please list the steps required to reproduce the issue, for example:
1. Run `databricks clusters ...`
2. See error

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

### Debug Logs
Output logs if you run the command with debug logs enabled. Example: `databricks clusters list --log-level=debug`. Redact tokens, hostnames and other secrets.

### Prompt
A self-contained prompt that a coding agent could follow to reproduce the bug and find the cause. Include the context from this issue it needs, the expected behavior, and how to verify a fix. If you used an AI assistant to investigate, separate verified facts (reproduced output) from guesses.
