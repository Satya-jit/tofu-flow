# tofuflow

OpenTofu and Terraform plan workflow with a structured impact summary,
PR-ready markdown and a risk gate for CI.

`tofuflow plan` runs fmt, init and validate, writes a saved plan, and
renders the plan as an impact summary: changes grouped by action,
risk-ranked, with attribute-level changes and replacement reasons.
Scope ends at the plan; apply is performed with OpenTofu or Terraform
directly against the saved plan file.

One tool for both: when `--bin` is not set, tofuflow auto-detects
`tofu` on PATH first and falls back to `terraform`. An explicit
`--bin tofu` or `--bin terraform` always wins.

```sh
tofuflow plan
```

```
[1/5] fmt check
  ok
[2/5] init
[3/5] validate
  configuration valid
[4/5] plan
[5/5] summary

Plan summary
  1 replacement, 1 in-place update, 1 creation. 1 resource unchanged.
  Risk: HIGH
  create 1 · update 1 · replace 1 · delete 0 · unchanged 1

Destroy (1)
  [HIGH] google_sql_database_instance.main — replace
      settings.tier: "db-custom-2" -> "db-custom-4"
      reason: forced by attribute(s): settings.tier
      reason: stateful resource; replacement risks data loss and downtime
      reason: production environment

Update in place
  [MEDIUM] google_container_node_pool.workers — update
      node_count: 3 -> 5

Create
  [LOW] google_storage_bucket.logs — create
      location: (none) -> "asia-south1"

Saved plan: .tofuflow/tfplan
Apply with: tofu apply .tofuflow/tfplan
```

![tofuflow demo](docs/image.gif?v=2)

## Summary contents

- **Headline** — impact counts and unchanged resources, one line.
- **Risk** — `LOW` (creates only), `MEDIUM` (updates/deletes),
  `HIGH` (stateful or production delete/replace, or a destroy batch
  larger than five).
- **Grouped changes** — destroy/replace, update in place, create.
- **Attribute changes** — flattened paths, `(known after apply)` for
  unknown values, sensitive values masked as `(sensitive)`.
- **Replacement reasons** — forcing attributes from `replace_paths`,
  plus `action_reason` values (tainted, `-replace`, triggers, removed
  or moved blocks).
- **Drift** — resources modified outside OpenTofu since last apply,
  with attribute changes.
- **Colour** — risk levels colour-coded on a terminal (HIGH red,
  MEDIUM yellow, LOW green). Automatically disabled when output is
  piped, in CI logs, with `--no-color`, or when `NO_COLOR` is set.
- **Artifacts** — `.tofuflow/summary.txt`, `summary.json` and
  PR-ready `summary.md` for review; none contains sensitive values.

Saved plan files can contain sensitive values in plain text. tofuflow
writes `.tofuflow/` with restricted permissions; add it to
`.gitignore` and do not commit it.

## Commands

| Command | Description |
| --- | --- |
| `tofuflow plan` | fmt + init + validate + saved plan + summary |
| `tofuflow check` | fmt + init + validate |
| `tofuflow` | same as `plan` |

OpenTofu and Terraform are both supported; `--bin` selects explicitly,
otherwise tofuflow auto-detects (`tofu` preferred, `terraform`
fallback) and errors clearly when neither is on PATH.

## Flags

```
--dir DIR            working directory (default .)
--bin NAME           tofu or terraform binary (default: auto-detect,
                     tofu preferred, terraform fallback)
--env NAME           environment name, e.g. prod (default: inferred from
                     workspace, var-file name or directory name)
--var-file FILE      variable file, repeatable
--var KEY=VALUE      variable, repeatable
--fail-on LEVEL      risk gate: exit 3 at or above LEVEL (LOW, MEDIUM, HIGH)
--policy FILE        policy file (default: .tofuflow.yaml in --dir)
--skip-init          skip init
--skip-fmt           skip the fmt check
--no-color           disable colour output (also honours NO_COLOR)
-- ...               anything after -- is passed to tofu/terraform plan
```

## PR summary

Every plan writes `.tofuflow/summary.md`: headline, risk, counts
table, changes grouped by action in collapsible sections with
attribute tables, drift and policy violations. Paste it into a PR,
or let the GitHub Action post it (below).

## Workspaces

Workspace users run tofuflow exactly as they run OpenTofu/Terraform.
Select the workspace once, then plan:

```sh
tofu workspace select prod
tofuflow plan
```

Or select it for a single run without changing the selection on disk:

```sh
tofuflow plan --workspace prod
```

`--workspace` sets `TF_WORKSPACE` for every child command, so fmt,
init, validate and plan all run in that workspace. The workspace
name also becomes the environment for risk assessment, so a delete
in the `prod` workspace is HIGH without any `--env` flag. In CI,
`TF_WORKSPACE=prod tofuflow plan` works the same way.

## Risk gate

```sh
tofuflow plan --env prod --fail-on HIGH
```

Exit codes: `0` success, `1` error, `2` usage error, `3` risk gate
failed. The gate fails when plan risk is at or above `--fail-on`, or
when a policy limit is exceeded. The saved plan and all summaries are
written either way, so CI can still publish the summary on failure.

## Policy file

`.tofuflow.yaml` in the configuration directory (override with
`--policy FILE`) turns the built-in risk heuristics into team rules.
All keys are optional; an invalid file is a hard error before
planning. See [`.tofuflow.yaml.example`](.tofuflow.yaml.example).

```yaml
fail_on: HIGH
max_destroys: 2
protected_types:
  - google_sql_database_instance
  - google_storage_bucket
protected_addresses:
  - "module.gke.*"
prod_patterns: [production-eu, live]
```

| Key | Effect |
| --- | --- |
| `fail_on` | Risk gate threshold; `--fail-on` flag overrides it |
| `max_destroys` | Delete+replace limit; exceeding it is a policy violation (exit 3). Default 5 escalates risk only |
| `protected_types` | Delete/replace of these types is HIGH risk |
| `protected_addresses` | Delete/replace matching these address globs is HIGH risk |
| `prod_patterns` | Substrings matched against env/address; delete/replace escalates to HIGH |

## GitHub Action

```yaml
permissions:
  contents: read
  pull-requests: write # only needed when comment: true

steps:
  - uses: actions/checkout@v4
  - uses: opentofu/setup-opentofu@v1 # or hashicorp/setup-terraform
  - uses: Satya-jit/tofu-flow@v0.2.0
    with:
      dir: infra/prod
      env: prod
      fail-on: HIGH
      comment: true
```

The action downloads the tofuflow release binary for the runner,
runs the plan, appends `summary.md` to the job step summary, exposes
`risk` and `headline` outputs, optionally posts/updates one PR
comment, and propagates the exit code — including `3` when the risk
gate fails. Full example: [`examples/github-actions.yml`](examples/github-actions.yml).

## Platforms

Single static binary, no runtime dependencies beyond `tofu` itself:

| Platform | Terminal | Binary |
| --- | --- | --- |
| macOS (Apple Silicon / Intel) | Terminal, iTerm2 | `tofuflow-darwin-arm64` / `-amd64` |
| Linux (x86_64 / ARM64) | bash, zsh, fish | `tofuflow-linux-amd64` / `-arm64` |
| Windows (x86_64 / ARM64) | PowerShell, Windows Terminal, cmd | `tofuflow-windows-amd64.exe` / `-arm64.exe` |

Colour output works in all of them, including PowerShell (the Windows
console virtual-terminal mode is enabled automatically). Commands are
identical everywhere:

```powershell
# PowerShell
.\tofuflow.exe plan --env prod
tofu apply .tofuflow/tfplan
```

```sh
# macOS / Linux
./tofuflow plan --env prod
tofu apply .tofuflow/tfplan
```

## Install

From source with Go (macOS, Linux, Windows / PowerShell):

```sh
go install github.com/Satya-jit/tofu-flow/cmd/tofuflow@latest
```

Prebuilt binaries for every platform are attached to each
[GitHub release](https://github.com/Satya-jit/tofu-flow/releases) —
download, verify against `checksums.txt`, and put the binary on PATH:

```powershell
# PowerShell
Invoke-WebRequest -Uri https://github.com/Satya-jit/tofu-flow/releases/latest/download/tofuflow-windows-amd64.exe -OutFile tofuflow.exe
.\tofuflow.exe plan --env prod
```

```sh
# macOS (Apple Silicon)
curl -LO https://github.com/Satya-jit/tofu-flow/releases/latest/download/tofuflow-darwin-arm64
chmod +x tofuflow-darwin-arm64
./tofuflow-darwin-arm64 plan --env prod
```

Requires `tofu` or `terraform` on PATH (auto-detected; `--bin` selects explicitly).

Building from source requires a supported Go release (1.26 or 1.27).
The module language level is Go 1.26 — the oldest supported line, for
the widest build compatibility — while the `toolchain` directive and
release pipeline build with the latest patched toolchain (go1.27.5)
so shipped binaries always carry current security fixes.

## Updating

Check the installed version with `tofuflow version`. To update:

- **Go install:** re-run `go install github.com/Satya-jit/tofu-flow/cmd/tofuflow@latest`
  (or pin a release: `@v0.3.0`).
- **Prebuilt binary:** download the new binary from the
  [latest release](https://github.com/Satya-jit/tofu-flow/releases/latest),
  verify it against `checksums.txt`, and replace the old file. The
  `releases/latest/download/...` URLs in the install examples always
  serve the newest release.
- **GitHub Action:** bump the version in your workflow
  (`uses: Satya-jit/tofu-flow@v0.3.0`), or let Dependabot open the
  pull request for you. Pinning a version is deliberate: CI should
  never change tools silently.

There is no background auto-update and no update check in the
binary: tofuflow makes no network calls, so it cannot phone home
to ask whether a newer release exists.

## Security

- **No telemetry, no network calls** in the binary; zero third-party
  Go dependencies. It runs `tofu`/`terraform` via argument arrays,
  never through a shell.
- **Verify downloaded binaries** against the release `checksums.txt`
  before use:

  ```sh
  curl -LO https://github.com/Satya-jit/tofu-flow/releases/latest/download/tofuflow-linux-amd64
  curl -LO https://github.com/Satya-jit/tofu-flow/releases/latest/download/checksums.txt
  sha256sum --check --ignore-missing checksums.txt
  ```

  The GitHub Action does this verification automatically and fails
  closed on mismatch.
- **Saved plans are sensitive** — they can contain sensitive values in
  plain text. `.tofuflow/` is written `0700` with files `0600`; keep
  it in `.gitignore` and never commit or upload the plan file.
  Summaries (`summary.txt`/`json`/`md`) mask sensitive attributes.
- **Least-privilege CI**: `contents: read`, plus
  `pull-requests: write` only when PR comments are enabled.
  Third-party actions in the examples are pinned to commit SHAs.

Full policy: [SECURITY.md](SECURITY.md).

## Develop

```sh
make test    # unit + fake-tofu end-to-end tests
make build
golangci-lint run ./...   # strict set in .golangci.yml
go test ./internal/policy/ -run x -fuzz FuzzParse -fuzztime 30s
go test ./internal/plan/ -run x -fuzz FuzzSummarize -fuzztime 30s
```

Code quality gates: gofmt, go vet (Linux + Windows), staticcheck,
golangci-lint (errcheck, gosec, revive exported-symbol docs,
errorlint and more), govulncheck, race-enabled tests, and fuzz
targets for the policy parser and plan summariser. Zero third-party
runtime dependencies.
