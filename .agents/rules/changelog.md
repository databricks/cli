---
description: New changelog entries go in .nextchanges/, not CHANGELOG.md
---

**RULE: Do not add new release entries to `CHANGELOG.md`.** For a user-visible change, add a fragment file under `.nextchanges/<section>/` (sections: `notable-changes`, `cli`, `air`, `bundles`, `dependency-updates`, `api-changes`). Each PR adds its own file, so entries never conflict. `CHANGELOG.md` is generated automatically from these fragments by the release process — never hand-edit it. See `.nextchanges/README.md`.

**RULE: Write the entry in the voice of `.agents/skills/pr-checklist/SKILL.md` ("Changelog entry"), and don't prefix it with an engine or component label such as `Direct engine:` or `direct:`.** The direct engine is the only deployment engine since v1.20.0, so the label adds nothing; a `direct:` prefix belongs in commit subjects only.
