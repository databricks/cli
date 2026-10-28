---
name: add-new-resource-to-dabs
description: "Use when adding a new resource type to the direct deployment engine, adding fields or update behavior to an existing direct-engine resource, or reviewing a PR that does either."
---

# Add, extend, or review a direct-engine resource

`bundle/direct/dresources/README.md` is the canonical guide: adapter constraints, field classification, update masks, async waits, approval prompts, and testing requirements. Read it first. This skill gives the order of work and the files involved; it links to the README instead of restating it.

## Mode 1: Add a new resource type

A recent end-to-end example is the `features` resource (#6952): `git show --stat 0a32c93de`.

1. **Probe the live API** before writing code. See `docs/exploration.md`.
2. **Config type**: add `bundle/config/resources/<resource>.go` (the struct, `Exists`, `ResourceDescription`) and register the type in `bundle/config/resources.go`.
3. **Adapter**: add `bundle/direct/dresources/<resource>.go` and register it in `SupportedResources` in `bundle/direct/dresources/all.go`. Put hand-written field rules in `bundle/direct/dresources/configs/<resource_type>.yml`. Handle `ForceSendFields` per `.agents/rules/direct-resource-force-send-fields.md`.
4. **Regenerate** with `./task generate` (JSON schema, annotations, validation, `configs/<resource_type>.generated.yml`, pydabs). Never hand-edit the generated files.
5. **Fake API**: add `libs/testserver/<resource>.go`, wire its routes in `libs/testserver/handlers.go`, and keep its state in `libs/testserver/fake_workspace.go`. Return the same errors as the real API there (404 when missing, 409 on duplicate create), not in per-test `[[Server]]` stubs.
6. **Unit tests**: add a fixture to `bundle/direct/dresources/all_test.go`. Add the type to tests that list every resource type: `allResourceTypes` and `allowList` in `bundle/config/mutator/resourcemutator/run_as_test.go`, `mockBundle` in `apply_target_mode_test.go`, and `TestResourcesBindSupport` in `bundle/config/resources_test.go`.
7. **Acceptance tests**, as listed in the README's "Testing" section: scenarios under `acceptance/bundle/resources/<resource>/`, an invariant config in `acceptance/bundle/invariant/configs/` added to `EnvMatrix.INPUT_CONFIG` in `acceptance/bundle/invariant/test.toml`, and a bind test in `acceptance/bundle/deployment/bind/<resource>/`.
8. **Approval prompt**: if deleting or recreating the resource loses data or is expensive to rebuild, add it to the approval groups (README section "Deploy and destroy approval").
9. **Optional wiring**: a workspace URL pattern in `libs/workspaceurls/urls.go` if the resource has a UI page; catalog/schema dependency capture in `bundle/config/mutator/resourcemutator/capture_uc_dependencies.go` for UC resources.
10. **Changelog**: add a fragment under `.nextchanges/bundles/`.

## Mode 2: Extend an existing resource

Use this when an SDK bump or API change adds fields, endpoints, or update modes to a resource that already exists.

1. Run `./task generate-direct` and read the diff in `configs/<resource_type>.generated.yml`: it already carries the OpenAPI annotations (output-only, immutable) for the new fields.
2. Probe the new fields against the live API (`docs/exploration.md`, probe 3; probe 2 if the change is asynchronous).
3. Classify each field per the README's "Field classification": updatable, `recreate_on_changes`, `ignore_local_changes`, `ignore_remote_changes` (`input_only`, `output_only`, `managed`), or `backend_defaults`. Write the hand-authored rules in `configs/<resource_type>.yml`.
4. Update the adapter: map the field in `DoCreate` and `DoRead`, and add it to the static update mask in `DoUpdate`. If the API updates it through a separate endpoint, see the README's "Update mask" section.
5. If the change can now plan a recreate of a resource in the approval groups, make sure the prompt still describes what is lost.
6. Extend the fake in `libs/testserver/` to accept and return the field.
7. Extend an acceptance test that deploys, changes the field, and asserts the planned action (update vs. recreate) and the request sent (`print_requests.py`).
8. If the state struct changes incompatibly, add a migration (README section "State backward compatibility").

## Mode 3: Review a resource PR

- The adapter follows `bundle/direct/dresources/README.md`. In particular: `RemapState` is a plain copy, `DoUpdate` uses a static update mask, and nothing in `DoUpdate` reads remote state to decide what to send.
- `ForceSendFields` is filtered with `utils.FilterFields[T](...)` (`.agents/rules/direct-resource-force-send-fields.md`).
- Every rule in `configs/<resource_type>.yml` has a `reason`, and `ignore_local_changes` entries also have a comment explaining why the field can't be updated.
- The fake in `libs/testserver/` matches real API behavior. If unsure, probe the live API with `--debug`.
- Acceptance tests cover the lifecycle, out-of-band deletion, drift, and bind/unbind, plus a recreate test with the approval prompt for data-bearing resources.
- Generated files were regenerated, not hand-edited.

## Reference

- `bundle/direct/dresources/README.md`: implementation contract and policy
- `bundle/direct/dresources/adapter.go`: required and optional adapter methods
- `bundle/direct/dresources/configs/`: per-resource field rules
- `docs/exploration.md`: probing the live API
- `.agents/rules/direct-resource-force-send-fields.md`: `ForceSendFields` handling
- `.agents/rules/testing.md`: acceptance test conventions and helpers
