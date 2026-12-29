# tofuflow

OpenTofu plan workflow with a structured impact summary.

`tofuflow plan` runs fmt, init and validate, writes a saved plan, and
renders the plan as an impact summary: changes grouped by action,
risk-ranked, with attribute-level changes and replacement reasons.
Scope ends at the plan; apply is performed with OpenTofu directly
against the saved plan file.

```sh
tofuflow plan --env prod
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

Destroy / replace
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

![tofuflow demo](docs/image.gif)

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
- **Artifacts** — `.tofuflow/summary.txt` and `summary.json` for PR
  review; neither contains sensitive values.

Saved plan files can contain sensitive values in plain text. tofuflow
writes `.tofuflow/` with restricted permissions; add it to
`.gitignore` and do not commit it.

## Commands

| Command | Description |
| --- | --- |
| `tofuflow plan` | fmt + init + validate + saved plan + summary |
| `tofuflow check` | fmt + init + validate |
| `tofuflow` | same as `plan` |

Terraform is supported via `--bin terraform`.

## Flags

```
--dir DIR            working directory (default .)
--bin NAME           tofu or terraform binary (default tofu)
--env NAME           environment name, e.g. prod (default: workspace)
--var-file FILE      variable file, repeatable
--var KEY=VALUE      variable, repeatable
--skip-init          skip init
--skip-fmt           skip the fmt check
--no-color           disable colour output (also honours NO_COLOR)
-- ...               anything after -- is passed to tofu plan
```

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

Requires `tofu` (or `terraform` with `--bin terraform`) on PATH.

## Develop

```sh
make test    # unit + fake-tofu end-to-end tests
make build
```
