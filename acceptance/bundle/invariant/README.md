Invariant tests are acceptance tests that can be run against many configs to check for certain properties.
Unlike regular acceptance tests full output is not recorded, unless the condition is not met. For example,
no_drift test checks that there are no actions planned after successful deploy. If that's not the case, the
test will dump full JSON plan to the output.

In order to add a new test, add a config to configs/ and include it in test.toml.

The no_drift test additionally exercises removing non-required fields. Tag a field with a
`# CAN_REMOVE` comment on each of its lines; after the baseline no-drift check the test strips those
lines (`grep -v '# CAN_REMOVE'`), then asserts the resulting plan is an update and that deploying it
leaves no drift. This guards the class of bug where a field the config stops declaring is dropped from
the update request instead of being cleared. Configs without `# CAN_REMOVE` only run the baseline. If a
field's removal does not converge, tag it `# CANNOT_REMOVE` with a comment explaining the error or drift,
rather than leaving a failing `# CAN_REMOVE`. The marker is matched with its `# ` prefix, so
`# CANNOT_REMOVE` and prose that mentions the marker are neither stripped nor treated as a tag.

The continue_293 test deploys with the current CLI on top of a deploy by the released v0.293.0 CLI.
Locally it does not run that binary: `replay_cli.py` rebuilds its deploy from
`fixtures/continue_293/<config>.json`, which `capture_cli.py` recorded from the binary: its
requests with their responses, and the state files it left. The fixture pins the bundle files it was
captured from, so after changing a config or a file in data/, or adding a config to the test, the test
fails until you re-capture the fixture with the command it prints (`CAPTURE_CLI=1` runs the binary):

    CAPTURE_CLI=1 go test ./acceptance -run 'TestAccept/bundle/invariant/continue_293/DMS=/INPUT_CONFIG=<config>$'

Changing data/ affects every config; re-capture them all with `-run 'TestAccept/bundle/invariant/continue_293'`.
The fixture does not pin python/databricks/bundles, which PyDABs configs run with: a change there
that alters what they emit is not seen until a re-capture. Nor does it pin libs/testserver: the
replay fails when a request gets another status than at capture time, but a server change that would
only make v0.293.0 send different requests goes unnoticed, so re-capture after changing how the
server answers the resources a config deploys. On a real workspace (`CLOUD_ENV` set) the test still
runs the binary.

Neither script is tied to v0.293.0: a test on top of another release runs `capture_cli.py <version>`
under `CAPTURE_CLI` and `replay_cli.py` otherwise, and the harness downloads that release only for
cloud runs and re-captures.
