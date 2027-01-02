# Generate a JSON request skeleton

Commands with a generated `--json` request-body option also accept
`--generate-skeleton[=full|required]`. It prints a fillable JSON body to standard
output and exits without authentication, API requests, or AI tools installation.
You do not need a profile, workspace, account, or positional arguments.
The hand-maintained `users`, `groups` and `service-principals` commands
(workspace and account) and `secrets put-secret` do not have this option.

```sh
databricks vector-search-endpoints create-endpoint --generate-skeleton
databricks vector-search-endpoints create-endpoint --generate-skeleton=required
databricks entity-tag-assignments create --generate-skeleton > body.json
```

The bare option is equivalent to `--generate-skeleton=full`. Use `=required`,
not a separate argument, to select the smaller body. Both modes leave out
output-only fields, which only the service sets. Full mode includes every other
field, optional ones too. Required
mode recursively includes fields whose SDK JSON tags do not allow omission
(`omitempty` or `omitzero`). This reflects JSON serialization, not which fields
the API requires. The API may require additional fields, including fields inside
an empty object. It does not discover conditional requirements or validate a
request against the service.

The skeleton describes the same JSON input for either supported Go SDK. For
commands whose JSON body is a nested request field, only that body is printed;
path and query parameters are not added to it.

Before submitting the body, remove fields that do not apply to your request,
then replace the remaining placeholders. For example, the full skeleton for
`entity-tag-assignments create` leaves out the output-only `source_type`,
`update_time`, and `updated_by`, but keeps the optional `tag_value`.

Strings, enums, timestamps, durations, field masks, and base64 data start as
`""`; numbers start as `0`, and booleans as `false`. Arrays show one example
element. Maps use `{}` because they have no fixed keys. Recursive types expand
twice along each branch, then stop at an empty object or array. Arbitrary JSON
values use `null`. Object keys are sorted for stable output.

Do not combine skeleton generation with positional arguments or command-specific
input flags such as `--json`, `--no-wait`, an inherited service flag like `--var`,
or a request-field flag: those inputs would otherwise be ignored. Authentication
and bundle context flags such as `--profile` and `--target` are also rejected.
Global logging and agent-attribution flags still apply. The deprecated
`--progress-format` remains accepted with its existing deprecation warning.
Output is always JSON. Omit `--output`, or explicitly select `--output json`;
`--output text` is an error.

This option generates API request bodies, not bundle configuration or a complete
JSON schema. A skeleton is not a ready-to-submit request.
