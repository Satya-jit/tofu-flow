// Command tofuflow runs the OpenTofu/Terraform plan workflow:
// fmt, init, validate, saved plan, structured impact summary with
// risk gate. Scope ends at the plan; apply is performed directly
// against the saved plan file.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/Satya-jit/tofu-flow/internal/flow"
	"github.com/Satya-jit/tofu-flow/internal/plan"
)

// version is injected at release build time via
// -ldflags "-X main.version=vX.Y.Z" (see Makefile dist target).
// go install builds fall back to the module version recorded by
// the Go toolchain; local builds report "dev".
var version = "dev"

func versionString() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok &&
		info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

const usage = `tofuflow — OpenTofu and Terraform plan workflow with structured impact summary

Usage:
  tofuflow plan   [flags] [-- extra plan args]   fmt + init + validate + saved plan + summary
  tofuflow check  [flags]                        fmt + init + validate only
  tofuflow        [flags]                        same as plan
  tofuflow version                               print version and exit

Works with OpenTofu and Terraform in one tool: when --bin is not
set, tofu is auto-detected first, then terraform.

Scope ends at the plan. The summary groups changes by action, ranks
risk, and shows attribute-level changes. Apply the saved plan with
OpenTofu or Terraform directly:
  tofu apply .tofuflow/tfplan

Summaries are written to .tofuflow/summary.txt, summary.json and
summary.md (PR-ready markdown).

Flags:
  --dir DIR           working directory (default .)
  --bin NAME          tofu or terraform binary (default: auto-detect,
                      tofu preferred, terraform fallback)
  --workspace NAME    workspace to plan in, e.g. prod (default: selected
                      workspace; does not change the selection on disk)
  --env NAME          environment name, e.g. prod (default: inferred from
                      workspace, var-file name or directory name)
  --var-file FILE     variable file, repeatable
  --var KEY=VALUE     variable, repeatable
  --fail-on LEVEL     risk gate: exit 3 when plan risk is at or above
                      LEVEL (LOW, MEDIUM or HIGH). Overrides fail_on
                      in the policy file.
  --policy FILE       policy file (default: .tofuflow.yaml in --dir,
                      loaded when present)
  --skip-init         skip init
  --skip-fmt          skip the fmt check
  --no-color          disable colour output (also honours NO_COLOR)
  -- ...              anything after -- is passed to tofu plan

Exit codes:
  0  success
  1  error (fmt, init, validate or plan failure)
  2  usage error
  3  risk gate failed (--fail-on threshold or policy violation);
     plan and summaries are still written
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	cmd, opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n\n%s", err, usage)
		return 2
	}
	// Ctrl+C / SIGTERM cancels the context, which terminates the
	// running tofu/terraform child instead of orphaning it.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch cmd {
	case "version":
		fmt.Printf("tofuflow %s\n", versionString())
		return 0
	case "help":
		fmt.Print(usage)
		return 0
	case "check":
		err = flow.Check(ctx, opts)
	case "plan":
		_, err = flow.Plan(ctx, opts)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "\ntofuflow: %v\n", err)
		var gate *flow.GateError
		if errors.As(err, &gate) {
			return 3
		}
		if hint := flow.HintFor(err.Error()); hint != "" {
			fmt.Fprintf(os.Stderr, "%s\n", hint)
		}
		return 1
	}
	return 0
}

func parseArgs(args []string) (string, flow.Options, error) {
	if len(args) > 0 {
		switch args[0] {
		case "-version", "--version":
			return "version", flow.Options{}, nil
		case "-h", "--help":
			return "help", flow.Options{}, nil
		}
	}
	cmd := "plan"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	switch cmd {
	case "plan", "check":
	case "version", "-version", "--version":
		return "version", flow.Options{}, nil
	case "help", "-h", "--help":
		return "help", flow.Options{}, nil
	default:
		return "", flow.Options{}, fmt.Errorf("unknown command %q", cmd)
	}

	var extra []string
	for i, a := range args {
		if a == "--" {
			extra = args[i+1:]
			args = args[:i]
			break
		}
	}

	opts := flow.Options{ExtraPlanArgs: extra}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, hasValue := strings.Cut(a, "=")
		next := func() (string, error) {
			if hasValue {
				return value, nil
			}
			i++
			if i >= len(args) {
				return "", fmt.Errorf("flag %s needs a value", a)
			}
			return args[i], nil
		}
		var err error
		switch name {
		case "--dir":
			opts.Dir, err = next()
		case "--bin":
			opts.Bin, err = next()
		case "--env":
			opts.Env, err = next()
		case "--workspace":
			opts.Workspace, err = next()
		case "--var-file":
			var v string
			if v, err = next(); err == nil {
				opts.VarFiles = append(opts.VarFiles, v)
			}
		case "--var":
			var v string
			if v, err = next(); err == nil {
				opts.Vars = append(opts.Vars, v)
			}
		case "--fail-on":
			var v string
			if v, err = next(); err == nil {
				var level plan.Risk
				if level, err = plan.ParseRisk(v); err == nil {
					opts.FailOn = level
				} else {
					err = fmt.Errorf("invalid --fail-on value: %w", err)
				}
			}
		case "--policy":
			opts.PolicyPath, err = next()
		case "--skip-init":
			opts.SkipInit = true
		case "--skip-fmt":
			opts.SkipFmt = true
		case "--no-color":
			opts.NoColor = true
		case "-h", "--help":
			return "help", flow.Options{}, nil
		default:
			return "", flow.Options{}, fmt.Errorf("unknown flag %q", a)
		}
		if err != nil {
			return "", flow.Options{}, err
		}
	}
	return cmd, opts, nil
}
