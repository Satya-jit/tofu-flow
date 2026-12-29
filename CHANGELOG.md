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
