# Contributing to the Databricks CLI

Thank you for your interest in the Databricks CLI.

**We do not accept pull requests from outside Databricks.** Please open an issue instead. Every issue must contain enough detail for the maintainers to implement the change themselves, and must end with a prompt a coding agent can act on.

Pull requests from outside Databricks will be closed without review, even if the change is correct. Please don't take it personally. Every change has to fit the CLI's design, test infrastructure and release process, and we have found it faster to build from a precise description than to adapt an outside patch.

If you work at Databricks, request access to the [`cli-contrib` team](https://github.com/orgs/databricks/teams/cli-contrib) and open your pull request from a branch in this repository, not from a fork.

## Reporting a bug

Pick the matching [issue template](https://github.com/databricks/cli/issues/new/choose). A bug report needs:

1. **Reproduction steps.** The exact commands, and for bundles the smallest `databricks.yml` that triggers the problem. A reader should be able to reproduce the bug without asking you anything. Remove anything unrelated.
2. **Actual behavior.** What happened, including the full error message or output.
3. **Expected behavior.** What you thought should have happened, and why.
4. **Environment.** Output of `databricks --version`, your operating system, and the output of `databricks auth describe`, which shows the authentication type or why authentication failed. Redact the host, user and account ID in it. Say whether it is a regression and, if so, the last version that worked.
5. **Debug logs.** Re-run the failing command with `--log-level=debug` and attach the output. Redact tokens, hostnames and other secrets first.

6. **Prompt.** A prompt that lets a coding agent reproduce the bug and find the cause. See [Include a prompt](#include-a-prompt).

## Requesting a feature

Open an issue with a detailed specification. A one-line wish like "support X" is hard to act on. A good spec covers:

1. **Problem.** What you are trying to do, and why the CLI can't do it today.
2. **Proposed behavior.** The new commands, flags, configuration fields or output, with examples of how you would invoke them and what they print.
3. **Edge cases and errors.** What should happen on invalid input, missing permissions, conflicting flags, and existing configuration that interacts with the feature.
4. **Compatibility.** Whether it changes existing behavior, and how scripts and existing bundles keep working.
5. **Alternatives considered.** Other designs, and why you prefer the one you propose.
6. **Acceptance criteria.** How someone can check the feature works, for example, the commands to run and their expected output.
7. **Prompt.** A prompt that lets a coding agent implement the feature. See [Include a prompt](#include-a-prompt).

If a feature would call an API that the CLI doesn't expose yet, link the API documentation.

## Include a prompt

End every issue with a self-contained prompt that a coding agent could follow to implement the change or fix the bug. The prompt should have the issue's context in it. It can't rely on a conversation the maintainers never saw. It should state the goal, the expected behavior, the constraints, and how to verify the result. If you used an AI assistant to investigate, include what it found, but separate verified facts (reproduced output) from guesses.

## Before you file

- Search [existing issues](https://github.com/databricks/cli/issues) and add details to a matching one rather than opening a duplicate.
- Check that you are on the [latest release](https://github.com/databricks/cli/releases).
- File one problem per issue.

## Security issues

Do not open a public issue for a security vulnerability. Follow [SECURITY.md](SECURITY.md).

## Questions and support

For help using the CLI rather than reporting a problem, see the [Databricks documentation](https://docs.databricks.com/dev-tools/cli/) or contact Databricks support.
