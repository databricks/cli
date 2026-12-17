// Package consent stores the user's answer to installing Databricks AI tools
// automatically and keeping them up to date, along with the state that
// automatic updates keep next to that answer.
//
// The state is ~/.databricks/aitools/auto-install.json, written under the lock
// auto-install.json.lock. Global installs, updates and uninstalls, and the runs
// of the auto-updater, hold auto-install.lock. These file names and the fields
// of auto-install.json must not change: every CLI version on the machine reads
// and locks the same files.
// If a newer CLI renamed them, an older CLI on the same machine would miss an
// opt-out that the newer one stored, or install while the newer one uninstalls.
//
// libs/aitools/agents imports this package, so it cannot import agents or
// libs/aitools/installer.
package consent
