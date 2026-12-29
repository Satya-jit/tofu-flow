package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/Satya-jit/tofu-flow/internal/flow"
)

const usage = `tofuflow — OpenTofu plan workflow with structured impact summary

Usage:
  tofuflow plan   [flags] [-- extra plan args]   fmt + init + validate + saved plan + summary
  tofuflow check  [flags]                        fmt + init + validate only
  tofuflow        [flags]                        same as plan

Scope ends at the plan. The summary groups changes by action, ranks
risk, and shows attribute-level changes. Apply the saved plan with
OpenTofu directly:
  tofu apply .tofuflow/tfplan

Flags:
  --dir DIR           working directory (default .)
  --bin NAME          tofu or terraform binary (default tofu)
  --env NAME          environment name, e.g. prod (default: workspace)
  --var-file FILE     variable file, repeatable
  --var KEY=VALUE     variable, repeatable
  --skip-init         skip init
  --skip-fmt          skip the fmt check
  --no-color          disable colour output (also honours NO_COLOR)
  -- ...              anything after -- is passed to tofu plan
`

func main() {
	cmd := "plan"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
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
		next := func() string {
			i++
			if i >= len(args) {
				fmt.Fprintf(os.Stderr, "flag %s needs a value\n", a)
				os.Exit(2)
			}
			return args[i]
		}
		switch {
		case a == "--dir":
			opts.Dir = next()
		case strings.HasPrefix(a, "--dir="):
			opts.Dir = strings.TrimPrefix(a, "--dir=")
		case a == "--bin":
			opts.Bin = next()
		case strings.HasPrefix(a, "--bin="):
			opts.Bin = strings.TrimPrefix(a, "--bin=")
		case a == "--env":
			opts.Env = next()
		case strings.HasPrefix(a, "--env="):
			opts.Env = strings.TrimPrefix(a, "--env=")
		case a == "--var-file":
			opts.VarFiles = append(opts.VarFiles, next())
		case strings.HasPrefix(a, "--var-file="):
			opts.VarFiles = append(opts.VarFiles, strings.TrimPrefix(a, "--var-file="))
		case a == "--var":
			opts.Vars = append(opts.Vars, next())
		case a == "--skip-init":
			opts.SkipInit = true
		case a == "--skip-fmt":
			opts.SkipFmt = true
		case a == "--no-color":
			opts.NoColor = true
		case a == "-h" || a == "--help":
			fmt.Print(usage)
			return
		default:
			fmt.Fprintf(os.Stderr, "unknown flag %q\n\n%s", a, usage)
			os.Exit(2)
		}
	}

	var err error
	switch cmd {
	case "check":
		err = flow.Check(opts)
	case "plan":
		_, err = flow.Plan(opts)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "\ntofuflow: %v\n", err)
		if hint := flow.HintFor(err.Error()); hint != "" {
			fmt.Fprintf(os.Stderr, "%s\n", hint)
		}
		os.Exit(1)
	}
}
