// Package installer installs, updates and removes Databricks AI tools (skill
// files and the databricks plugin) for coding agents.
//
// Three runners use the rest of the package:
//
//   - Installer installs. `databricks aitools install`, the install after a
//     "yes" at `auth login` or `apps init`, and the repair of AutoUpdater use
//     it. A global install stores the consent to keep the tools up to date.
//   - Updater updates. `databricks aitools update` and AutoUpdater use it.
//   - AutoUpdater runs after a command: it repairs a global installation that
//     failed or stopped partway, and updates an installed one, at most once a
//     day. Only main.go constructs it.
//
// The consent and the run lock that the runners share are in package consent.
package installer
