---
description: Rules for writing Cobra commands
paths:
  - "cmd/**/*.go"
---

# Cobra commands

**RULE: Do not call `cobra.Command.Execute()` recursively from inside another command.** Extract the shared behavior into a Go function and call it directly. The context of a running command already carries initialized I/O, logging, user-agent, and telemetry helpers, and re-entering `Execute()` on it has untested side effects. Existing callers are legacy, not precedent.
