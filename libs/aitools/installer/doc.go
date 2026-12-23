// Package installer installs, updates and removes Databricks AI tools (skill
// files and the databricks plugin) for coding agents.
//
// Three runners use the rest of the package. Each is a plain struct whose
// optional fields default to production behavior (Installer requires Caller
// and Options.Scope; Updater requires Scopes), run with its Run method:
//
//   - Installer installs. `databricks aitools install`, the install after a
//     "yes" at `auth login` or `apps init`, and the first install of
//     AutoUpdater use it. A global install of `databricks aitools install`
//     that set an agent up stores the consent to keep the tools up to date.
//   - Updater updates. `databricks aitools update` and AutoUpdater use it.
//   - AutoUpdater runs after a command, at most once a day, once the user
//     agreed to it: it makes the first install of the global tools, finishes
//     one that failed or stopped partway, and updates an installed one. Only
//     main.go makes one; a lint rule enforces it.
//
// The consent and the run lock that the runners share are in package consent.
package installer
