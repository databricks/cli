---
description: New changelog entries go in .nextchanges/, not CHANGELOG.md
---

**RULE: Do not add new release entries to `CHANGELOG.md`.** For a user-visible change, add a fragment file under `.nextchanges/<section>/` (sections: `notable-changes`, `cli`, `air`, `bundles`, `dependency-updates`, `api-changes`). Each PR adds its own file, so entries never conflict. `CHANGELOG.md` is generated automatically from these fragments by the release process — never hand-edit it. See `.nextchanges/README.md`.

**RULE: Write the entry in the voice of `.agents/skills/pr-checklist/SKILL.md` ("Changelog entry"), and don't name the deployment engine in it, as a prefix (`Direct engine:`, `direct:`) or a suffix (`in the direct deployment engine`).** The direct engine is the only one since v1.20.0, so naming it adds nothing; name it only when the entry is about the engine itself, such as migrating Terraform state to it. A `direct:` prefix belongs in commit subjects only.
