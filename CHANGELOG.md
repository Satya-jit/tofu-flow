# Changelog

## v0.2.0 (unreleased)

- PR-ready markdown summary written to `.tofuflow/summary.md` on every
  plan, alongside `summary.txt` and `summary.json`.
- Risk gate for CI: `--fail-on LOW|MEDIUM|HIGH` exits with code 3 when
  plan risk is at or above the threshold. Plan and summaries are still
  written.
- Policy file `.tofuflow.yaml`: `fail_on`, `max_destroys`,
  `protected_types`, `protected_addresses` (globs) and `prod_patterns`.
  Protected delete/replace escalates to HIGH; exceeding an explicit
  `max_destroys` is a policy violation and fails the gate.
- Composite GitHub Action (`action.yml`) with step-summary output,
  `risk`/`headline` outputs and optional PR comment.
- OpenTofu and Terraform in one tool: when `--bin` is not set, tofuflow
  auto-detects `tofu` first, then `terraform`, and errors clearly when
  neither is on PATH. Explicit `--bin` always wins.
- Toolchain: language level moved from end-of-life Go 1.24 to
  Go 1.26 (oldest supported line); builds and releases use the
  latest patched toolchain go1.27.5 via the go.mod `toolchain`
  directive. CI tests both Go 1.26 and 1.27.5 across
  Linux/macOS/Windows. Verified against OpenTofu 1.13.13 and
  Terraform 1.17.3.
- Hardening: Ctrl+C/SIGTERM cancels the running tofu/terraform child
  (context-aware execution, no orphaned processes); summary artifact
  and saved-plan permission failures are hard errors instead of being
  silently ignored; policy file read is single-handle and
  size-bounded; strict golangci-lint configuration, fuzz targets for
  the policy parser and plan summariser, and exported-symbol
  documentation enforced by lint.
- Security: the GitHub Action verifies the release binary SHA-256
  against `checksums.txt` before executing (fail closed); third-party
  actions pinned to commit SHAs; sensitive masking audited across all
  outputs including removed/nested attributes; bounded policy parser;
  SECURITY.md and Dependabot configuration added.

## v0.1.0

- Initial release: fmt + init + validate + saved plan, structured
  impact summary grouped by action with risk ranking, attribute-level
  changes, replacement reasons and drift. Cross-platform binaries for
  macOS, Linux and Windows (PowerShell).
