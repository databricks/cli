---
description: Architecture, security, accessibility, and card rules for the OAuth callback landing page
paths:
  - "libs/auth/landing/**"
  - "libs/auth/u2m/callback.go"
  - "libs/auth/u2m/callback_test.go"
---

# Auth callback landing page

**RULE: Keep `libs/auth/landing` stdlib-only and put tip-card targeting in `libs/auth/landing/cards`.** `bundle/config` imports `libs/auth` -> `libs/auth/u2m` -> `libs/auth/landing`, so `libs/auth/landing` must not import `bundle/*` or `libs/skills`. Give each card its own file under `cards/`, embed card icons from `cards/icons/` (`fill="currentColor"`, `aria-hidden="true"`), keep fixed chrome SVGs inline in `page.tmpl`, and expose `cards.Select` as the sole entry point so eligibility checks cannot be bypassed.

**RULE: Landing-page rendering must never break or hang OAuth login.** Recover panics and fall back to a plain-text response on render errors while still delivering the callback on `feedbackCh`. Return `404` on non-root paths (such as `/favicon.ico`) without signaling `feedbackCh`, and `Flush()` before signaling `feedbackCh` so `Close()` does not truncate error pages.

**RULE: Zero external requests and strict nonce-based CSP.** Never reference external fonts, scripts, stylesheets, or images from `page.tmpl`. Keep `landing.CSPHeader` aligned with `page.tmpl` (nonced `<style>`/`<script>`, no `unsafe-inline` or inline `style=`, omit `<script>` tags when no command is rendered), and use `template.HTML` only for compile-time embedded SVGs.

**RULE: Validate every rendered URL and never display unvalidated callback targets.** Restrict rendered links (`Workspace`, `Account`, card `Links`) to `http`/`https` with a hostname and no userinfo, preserve the scheme prefix, and only append `/?w=<workspaceID>` on unified hosts (never legacy workspace hosts). Never render unvalidated routing parameters (`iss`, `per_account_url`, `target_workspace_id`) before `state` verification.

**RULE: Maintain light/dark WCAG AA contrast and responsive alignment.** Keep >= 4.5:1 text contrast (using opaque surfaces for button `:hover`/`--copied`/`--error` states) and >= 3.0:1 interactive border/icon contrast in both light and `prefers-color-scheme: dark` themes. Use `min-height` on `.terminal-panel`/`.terminal-line`, keep `.identity-value` single-line (`overflow-x: auto`) with a non-color link cue, align `.status-body` flush-left on narrow viewports (`<= 480px`), and keep mobile footer touch targets >= 44px.

**RULE: Keep status copy card-independent and tip cards desktop-only, single-command, and workspace-safe.** Omit tip cards on error pages, inline `databricks auth token` logins, and non-workspace logins (account-only, resource-scoped, or unsaved profiles), and hide `.tip-band` on narrow/phone viewports. Emit one command for `runtime.GOOS` (no OS tabs), quote profiles with `libs/shellquote.Arg` (omitting `-p` for empty/`DEFAULT` and marking profile-bearing cards ineligible when unquotable), respect `skills.AgentFeaturesDisabled(ctx)` on AI/agent cards, and use cloud-neutral `https://docs.databricks.com/...` links.
