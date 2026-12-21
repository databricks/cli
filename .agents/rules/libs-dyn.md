---
description: libs/dyn is deprecated; do not add imports of it, and flag any new import in review
paths:
  - "**/*.go"
  - ".golangci.yaml"
---

# libs/dyn is deprecated

`libs/dyn` and its subpackages (`convert`, `dynassert`, `dynloc`, `dynref`, `dynvar`, `jsonloader`, `merge`, `yamlloader`, `yamlsaver`) hold configuration as untyped `dyn.Value` trees. Code that still imports them is being moved to typed Go structs.

**RULE: Do not add an import of `github.com/databricks/cli/libs/dyn` or of a subpackage to a package that doesn't import it already.** Keep data in typed Go structs: decode JSON with `encoding/json` and YAML with `go.yaml.in/yaml/v4`, and use `libs/structs` (`structpath` for paths, `structaccess` to get and set by path, `structwalk` to visit fields, `structdiff` to compare) for generic access. In a package that already imports it, prefer the typed value over a new use of `dyn.Value` when both are at hand.

**RULE: Do not add an entry to the `no-libs-dyn` list of `depguard` in `.golangci.yaml`.** The list holds the packages that imported `libs/dyn` when it was deprecated and only shrinks: the PR that removes a package's last import removes its entry, or narrows it to `*_test.go` when only the tests still import it. `./task check-dyn-allowlist` (part of `./task checks`) fails when the list and the importers differ. The one exception is a listed package that moves or is renamed: its entry moves with it.

**Review severity:** a new import of `libs/dyn` outside the listed packages, or a new entry in the list that doesn't replace a moved package's, is a blocking finding. Name the file and the import, and say what to use instead.
