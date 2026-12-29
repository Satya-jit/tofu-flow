# Security policy

## Supported versions

| Version | Supported |
| --- | --- |
| v0.2.x | Yes |
| v0.1.x | Security fixes only until v0.2.0 is released |

## Reporting a vulnerability

Report privately through GitHub: **Security → Report a vulnerability**
on this repository (private vulnerability reporting). Do not open a
public issue for a suspected vulnerability. Include the tofuflow
version, platform, and a minimal reproduction. Expect an
acknowledgement within a few days.

## Security model

- **Local only.** The tofuflow binary makes no network calls and has
  no telemetry. It executes `tofu` or `terraform` from PATH (or
  `--bin`) with argument arrays — never through a shell — and reads
  the saved plan JSON those tools produce.
- **Zero dependencies.** The Go module has no third-party
  dependencies, which keeps the supply-chain surface limited to the
  Go toolchain and the release pipeline.
- **Saved plans are sensitive.** A saved plan file can contain
  sensitive values in plain text. On Linux and macOS tofuflow writes
  `.tofuflow/` with `0700` permissions and the plan/summary files
  with `0600`, so only the owner can read them. Windows has no POSIX
  permission bits, so there `0600` is not enforced — the saved plan
  relies on the inherited NTFS ACLs of the project directory. Keep
  the project directory private on Windows, the same way you would
  protect a state file. Everywhere: add `.tofuflow/` to `.gitignore`
  and never commit or upload the plan file. Treat it like state.
- **Summaries mask sensitive values.** Attributes marked sensitive by
  the provider are rendered as `(sensitive)` in terminal output,
  `summary.txt`, `summary.json` and `summary.md`, including removed
  attributes and nested values.
- **Release binaries are checksum-verified.** Every release publishes
  `checksums.txt`; the GitHub Action verifies the SHA-256 of the
  downloaded binary against it before executing, and fails closed on
  mismatch. Verify manually when downloading by hand (see README).
- **CI least privilege.** The example workflow requests
  `contents: read`, plus `pull-requests: write` only when PR comments
  are enabled. The Action passes inputs through environment variables,
  never interpolating them into shell scripts, and the PR comment path
  only posts the generated summary — it does not execute PR content.
  Third-party actions in this repository's workflows and examples are
  pinned to full commit SHAs.
- **Policy file is data, not code.** `.tofuflow.yaml` is parsed by a
  bounded, zero-dependency YAML-subset parser; unknown keys and
  invalid values are hard errors. It cannot execute anything.

## Scope notes

tofuflow does not apply changes, manage state, or handle cloud
credentials. Credentials, backend access and state locking remain the
responsibility of OpenTofu/Terraform and the CI environment.
