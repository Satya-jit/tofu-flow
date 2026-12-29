// Package flow runs fmt -> init -> validate -> plan (OpenTofu or
// Terraform) and renders a structured plan summary: impact grouped by
// action, risk-ranked, with attribute-level changes. Scope ends at
// the plan; apply is performed with OpenTofu or Terraform directly
// against the saved plan file.
package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Satya-jit/tofu-flow/internal/plan"
	"github.com/Satya-jit/tofu-flow/internal/policy"
)

// Options configures a Check or Plan run. The zero value is valid:
// current directory, auto-detected binary, default policy lookup.
type Options struct {
	// Dir is the OpenTofu/Terraform working directory (default ".").
	Dir string
	// Bin is the tofu or terraform binary (path or name). Empty
	// auto-detects: tofu preferred, terraform fallback.
	Bin string
	// Env is the environment name for risk assessment, e.g. "prod".
	// Empty falls back to the current workspace name.
	Env string
	// Workspace selects the OpenTofu/Terraform workspace for every
	// child command via TF_WORKSPACE, without changing the
	// workspace selected on disk. Empty uses the selected workspace.
	Workspace string
	// VarFiles are -var-file arguments, in order.
	VarFiles []string
	// Vars are -var KEY=VALUE arguments, in order.
	Vars []string
	// ExtraPlanArgs are passed through to the plan command verbatim.
	ExtraPlanArgs []string
	// SkipInit skips the init step.
	SkipInit bool
	// SkipFmt skips the fmt check step.
	SkipFmt bool
	// LockTimeout is the state lock timeout (default "5m").
	LockTimeout string
	// NoColor disables colour output (NO_COLOR is also honoured).
	NoColor bool
	// FailOn is the risk gate threshold. Empty falls back to the
	// policy file's fail_on; both empty disables the threshold gate
	// (policy violations still fail).
	FailOn plan.Risk
	// PolicyPath overrides the policy file location. Empty means
	// <dir>/.tofuflow.yaml, loaded when present.
	PolicyPath string
	// Out receives step output and the summary (default os.Stdout).
	Out io.Writer
	// Now supplies timestamps; injectable for tests.
	Now func() time.Time
	// LookPath resolves a binary name on PATH; injectable for tests.
	// Defaults to exec.LookPath.
	LookPath func(string) (string, error)
}

// GateError reports a failed risk gate: plan risk at or above the
// fail-on threshold, or explicit policy violations. The plan and
// summaries are still written; only the exit status signals failure.
// main maps it to exit code 3.
type GateError struct {
	// Risk is the assessed plan risk.
	Risk plan.Risk
	// Threshold is the fail-on level that was met or exceeded; empty
	// when only policy violations triggered the gate.
	Threshold plan.Risk
	// Violations lists the policy limits the plan exceeded.
	Violations []string
}

func (e *GateError) Error() string {
	var parts []string
	if e.Threshold != "" {
		parts = append(parts, fmt.Sprintf(
			"risk gate failed: plan risk %s is at or above fail-on threshold %s",
			e.Risk, e.Threshold))
	}
	for _, v := range e.Violations {
		parts = append(parts, "policy violation: "+v)
	}
	return strings.Join(parts, "; ")
}

func (o *Options) defaults() {
	if o.Dir == "" {
		o.Dir = "."
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.LockTimeout == "" {
		o.LockTimeout = "5m"
	}
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

// colorEnabled: colour only on a real terminal, honouring NO_COLOR
// (https://no-color.org) and --no-color. Piped output and summary.txt
// stay plain so they are safe for CI logs and PR comments.
func (o Options) colorEnabled() bool {
	if o.NoColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := o.Out.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	enableVirtualTerminal(f) // Windows console opt-in; no-op elsewhere
	return true
}

type palette struct{ enabled bool }

func (p palette) wrap(code, text string) string {
	if !p.enabled {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}
func (p palette) bold(t string) string   { return p.wrap("1", t) }
func (p palette) cyan(t string) string   { return p.wrap("36", t) }
func (p palette) green(t string) string  { return p.wrap("32", t) }
func (p palette) yellow(t string) string { return p.wrap("33", t) }
func (p palette) red(t string) string    { return p.wrap("1;31", t) }
func (p palette) dim(t string) string    { return p.wrap("2", t) }

func (p palette) risk(r plan.Risk) string {
	switch r {
	case plan.High:
		return p.red(string(r))
	case plan.Medium:
		return p.yellow(string(r))
	default:
		return p.green(string(r))
	}
}

func (o Options) stateDir() string { return filepath.Join(o.Dir, ".tofuflow") }
func (o Options) planFile() string { return filepath.Join(o.stateDir(), "tfplan") }

// Result is what a plan run produced, for the caller and for summary.json.
type Result struct {
	CreatedAt time.Time `json:"created_at"`
	Workspace string    `json:"workspace"`
	Env       string    `json:"env,omitempty"`
	// EnvSource records how Env was resolved: --env, workspace,
	// var-file name or directory name. Empty when Env is empty.
	EnvSource string       `json:"env_source,omitempty"`
	PlanFile  string       `json:"plan_file"`
	Summary   plan.Summary `json:"summary"`
}

// command builds a child process bound to ctx: cancelling ctx (for
// example Ctrl+C in main) terminates the child instead of orphaning
// it. Stdin is deliberately not inherited; every command runs with
// -input=false so a run can never block on a prompt. WaitDelay bounds
// shutdown if a grandchild keeps the output pipes open.
func (o Options) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, o.Bin, args...)
	cmd.Dir = o.Dir
	if o.Workspace != "" {
		cmd.Env = append(os.Environ(), "TF_WORKSPACE="+o.Workspace)
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func (o Options) run(ctx context.Context, args ...string) (int, error) {
	cmd := o.command(ctx, args...)
	cmd.Stdout = o.Out
	cmd.Stderr = o.Out
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return 1, fmt.Errorf("%s %s interrupted: %w", o.Bin, args[0], ctxErr)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 1, fmt.Errorf("could not run %s: %w (is OpenTofu or Terraform installed and on PATH?)", o.Bin, err)
}

func (o Options) capture(ctx context.Context, args ...string) (string, int, error) {
	cmd := o.command(ctx, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if err == nil {
		return buf.String(), 0, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return buf.String(), 1, fmt.Errorf("%s %s interrupted: %w", o.Bin, args[0], ctxErr)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return buf.String(), exit.ExitCode(), nil
	}
	return "", 1, fmt.Errorf("could not run %s: %w", o.Bin, err)
}

func (o Options) step(n, total int, title string) {
	c := palette{o.colorEnabled()}
	o.printf("\n%s %s\n", c.dim(fmt.Sprintf("[%d/%d]", n, total)), c.cyan(title))
}

// printf writes progress output on a best-effort basis: a broken
// output pipe must not fail a plan whose artifacts are written and
// error-checked separately (see writeSummaries).
func (o Options) printf(format string, args ...any) {
	writef(o.Out, format, args...)
}

// HintFor adds remediation guidance for common OpenTofu failures.
func HintFor(output string) string {
	lower := strings.ToLower(output)
	switch {
	case strings.Contains(lower, "error acquiring the state lock"):
		return "Someone or something else holds the state lock. Check who (Lock Info above) and whether that run is still alive before even thinking about force-unlock."
	case strings.Contains(lower, "no valid credential"), strings.Contains(lower, "could not load the default credentials"), strings.Contains(lower, "accessdenied"), strings.Contains(lower, "unauthorized"):
		return "This looks like a credentials/permissions problem, not a config problem. Check your cloud login and the identity this run uses."
	case strings.Contains(lower, "backend initialization required"), strings.Contains(lower, "initialization required"):
		return "The working directory is not initialised for this backend. Run tofu init (tofuflow does this unless --skip-init is set)."
	case strings.Contains(lower, "does not match the checksums"), strings.Contains(lower, "lock file"):
		return "Provider versions and .terraform.lock.hcl disagree. Do not hand-edit the lock file; re-run init and commit the updated lock file if the change is intended."
	default:
		return ""
	}
}

func (o Options) checkSteps() int {
	n := 1 // validate always runs
	if !o.SkipFmt {
		n++
	}
	if !o.SkipInit {
		n++
	}
	return n
}

// resolveBin picks the IaC binary when --bin is not set: OpenTofu
// (tofu) is preferred, Terraform is the fallback. An explicit Bin
// always wins, even if it is not on PATH (the run error says so).
func (o *Options) resolveBin() error {
	if o.Bin != "" {
		return nil
	}
	for _, name := range []string{"tofu", "terraform"} {
		if _, err := o.LookPath(name); err == nil {
			o.Bin = name
			return nil
		}
	}
	return fmt.Errorf("neither tofu nor terraform found on PATH; install OpenTofu or Terraform, or pass --bin")
}

// Check runs fmt + init + validate. Cancelling ctx terminates the
// running child process.
func Check(ctx context.Context, o Options) error {
	o.defaults()
	if o.Workspace != "" && !validWorkspaceName(o.Workspace) {
		return fmt.Errorf("invalid workspace name %q: use letters, digits, - and _", o.Workspace)
	}
	if err := o.resolveBin(); err != nil {
		return err
	}
	return o.check(ctx, o.checkSteps())
}

func (o Options) check(ctx context.Context, total int) error {
	n := 0
	if !o.SkipFmt {
		n++
		o.step(n, total, "fmt check")
		out, code, err := o.capture(ctx, "fmt", "-check", "-recursive")
		if err != nil {
			return fmt.Errorf("fmt check: %w", err)
		}
		if code != 0 {
			o.printf("%s\n", out)
			return fmt.Errorf("unformatted files listed above; run: %s fmt -recursive", o.Bin)
		}
		o.printf("  ok\n")
	}
	if !o.SkipInit {
		n++
		o.step(n, total, "init")
		code, err := o.run(ctx, "init", "-input=false")
		if err != nil {
			return fmt.Errorf("init: %w", err)
		}
		if code != 0 {
			return fmt.Errorf("init failed — see output above")
		}
	}
	n++
	o.step(n, total, "validate")
	out, code, err := o.capture(ctx, "validate", "-json")
	if err != nil {
		return fmt.Errorf("validate: %w", err)
	}
	var result struct {
		Valid       bool `json:"valid"`
		Diagnostics []struct {
			Severity string `json:"severity"`
			Summary  string `json:"summary"`
			Detail   string `json:"detail"`
			Range    *struct {
				Filename string `json:"filename"`
				Start    struct {
					Line int `json:"line"`
				} `json:"start"`
			} `json:"range"`
		} `json:"diagnostics"`
	}
	if json.Unmarshal([]byte(out), &result) == nil {
		for _, d := range result.Diagnostics {
			loc := ""
			if d.Range != nil {
				loc = fmt.Sprintf(" (%s:%d)", d.Range.Filename, d.Range.Start.Line)
			}
			o.printf("  %s: %s%s\n", strings.ToUpper(d.Severity), d.Summary, loc)
			if d.Detail != "" {
				o.printf("    %s\n", d.Detail)
			}
		}
	}
	if code != 0 || !result.Valid {
		return fmt.Errorf("validation failed; plan not generated")
	}
	o.printf("  configuration valid\n")
	return nil
}

func (o Options) workspace(ctx context.Context) string {
	out, code, err := o.capture(ctx, "workspace", "show")
	if err != nil || code != 0 {
		return "default"
	}
	return strings.TrimSpace(out)
}

// Present renders the structured plan summary: headline, risk, then
// changes grouped by action as colour-coded tables with attribute detail.
func Present(out io.Writer, s plan.Summary, color bool) {
	c := palette{color}
	writef(out, "\n%s\n  %s\n", c.bold("Plan summary"), s.Headline)
	writef(out, "  Risk: %s\n", c.risk(s.Risk))
	writef(out, "  %s create %d   %s update %d   %s replace %d   %s delete %d   %s unchanged %d\n",
		c.green("+"), s.Counts["create"],
		c.yellow("~"), s.Counts["update"],
		c.red("-")+"/"+c.green("+"), s.Counts["replace"],
		c.red("-"), s.Counts["delete"],
		c.dim("="), s.Unchanged)

	for _, g := range groupChanges(s) {
		writef(out, "\n%s (%d)\n", c.bold(g.group.title), len(g.changes))
		renderTable(out, c, g.changes)
	}

	if len(s.PolicyViolations) > 0 {
		writef(out, "\n%s\n", c.bold("Policy violations"))
		for _, v := range s.PolicyViolations {
			writef(out, "  %s %s\n", c.red("!"), v)
		}
	}

	if len(s.Drift) > 0 {
		writef(out, "\n%s (%d)\n", c.bold("Drift (modified outside OpenTofu/Terraform)"), len(s.Drift))
		renderTable(out, c, s.Drift)
	}
}

// loadPolicy reads the policy file: an explicit --policy path must
// exist; the default <dir>/.tofuflow.yaml is loaded when present.
func (o Options) loadPolicy() (policy.Policy, error) {
	if o.PolicyPath != "" {
		pol, found, err := policy.LoadFile(o.PolicyPath)
		if err != nil {
			return policy.Policy{}, err
		}
		if !found {
			return policy.Policy{}, fmt.Errorf("policy file not found: %s", o.PolicyPath)
		}
		return pol, nil
	}
	pol, _, err := policy.Load(o.Dir)
	return pol, err
}

// Plan runs checks, writes a saved plan and renders its summary.
// Apply is out of scope and performed with OpenTofu or Terraform
// directly. Cancelling ctx terminates the running child process.
// When the risk gate fails, Plan returns the Result together with a
// *GateError (match it with errors.As); summaries are written either
// way.
func Plan(ctx context.Context, o Options) (Result, error) {
	o.defaults()
	if o.Workspace != "" && !validWorkspaceName(o.Workspace) {
		return Result{}, fmt.Errorf("invalid workspace name %q: use letters, digits, - and _", o.Workspace)
	}
	if err := o.resolveBin(); err != nil {
		return Result{}, err
	}
	// Policy is loaded and validated before any plan work: an invalid
	// policy file is a hard error, never silently ignored.
	pol, err := o.loadPolicy()
	if err != nil {
		return Result{}, err
	}
	failOn, err := o.failOnThreshold(pol)
	if err != nil {
		return Result{}, err
	}
	total := o.checkSteps() + 2
	if err := o.check(ctx, total); err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(o.stateDir(), 0o700); err != nil {
		return Result{}, fmt.Errorf("create state directory %s: %w", o.stateDir(), err)
	}

	o.step(total-1, total, "plan")
	args := []string{"plan", "-input=false", "-detailed-exitcode",
		"-lock-timeout=" + o.LockTimeout, "-out=.tofuflow/tfplan"}
	for _, vf := range o.VarFiles {
		args = append(args, "-var-file="+vf)
	}
	for _, v := range o.Vars {
		args = append(args, "-var", v)
	}
	args = append(args, o.ExtraPlanArgs...)
	code, err := o.run(ctx, args...)
	if err != nil {
		return Result{}, fmt.Errorf("plan: %w", err)
	}
	if code == 1 {
		return Result{}, fmt.Errorf("plan failed — see output above. Nothing was applied")
	}
	// detailed-exitcode: 0 = no changes, 2 = changes present. Both fine.

	o.step(total, total, "summary")
	out, code, err := o.capture(ctx, "show", "-json", ".tofuflow/tfplan")
	if err != nil {
		return Result{}, fmt.Errorf("read saved plan: %w", err)
	}
	if code != 0 {
		o.printf("%s\n", out)
		return Result{}, fmt.Errorf("could not read the saved plan back")
	}
	ws := o.workspace(ctx)
	env, envSource := inferEnv(o.Env, ws, o.Dir, o.VarFiles)
	summary, err := plan.SummarizeWithPolicy([]byte(out), env, pol)
	if err != nil {
		return Result{}, fmt.Errorf("summarize plan: %w", err)
	}
	// Saved plans can contain sensitive values in plain text; a
	// permissions failure is a hard error, not a warning.
	if err := os.Chmod(o.planFile(), 0o600); err != nil {
		return Result{}, fmt.Errorf("restrict saved plan permissions: %w", err)
	}

	result := Result{
		CreatedAt: o.Now(), Workspace: ws, Env: env, EnvSource: envSource,
		PlanFile: o.planFile(), Summary: summary,
	}
	if err := o.writeSummaries(result, env); err != nil {
		return result, err
	}
	if env != "" {
		o.printf("\nEnvironment: %s (%s)\n", env, envSource)
	}
	Present(o.Out, summary, o.colorEnabled())

	if summary.Total() > 0 {
		o.printf("\nSaved plan: .tofuflow/tfplan\nApply with: %s apply .tofuflow/tfplan\n",
			filepath.Base(o.Bin))
	}

	if gate := gateError(summary, failOn); gate != nil {
		return result, gate
	}
	return result, nil
}

// failOnThreshold resolves the effective gate threshold: explicit
// option wins over the policy file. Both are validated.
func (o Options) failOnThreshold(pol policy.Policy) (plan.Risk, error) {
	raw := string(o.FailOn)
	if raw == "" {
		raw = pol.FailOn
	}
	if raw == "" {
		return "", nil
	}
	threshold, err := plan.ParseRisk(raw)
	if err != nil {
		return "", fmt.Errorf("invalid fail-on threshold: %w", err)
	}
	return threshold, nil
}

// writeSummaries persists summary.json/txt/md with restricted
// permissions. Write failures are returned, never silently dropped:
// CI depends on these artifacts existing.
func (o Options) writeSummaries(result Result, env string) error {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return fmt.Errorf("encode summary.json: %w", err)
	}
	var text bytes.Buffer
	if result.Env != "" {
		fmt.Fprintf(&text, "\nEnvironment: %s (%s)\n", result.Env, result.EnvSource)
	}
	Present(&text, result.Summary, false)
	artifacts := []struct {
		name string
		data []byte
	}{
		{"summary.json", data},
		{"summary.txt", text.Bytes()},
		{"summary.md", []byte(Markdown(result.Summary, env, filepath.Base(o.Bin)))},
	}
	for _, a := range artifacts {
		path := filepath.Join(o.stateDir(), a.name)
		if err := os.WriteFile(path, a.data, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	return nil
}

func gateError(s plan.Summary, failOn plan.Risk) *GateError {
	gate := &GateError{Risk: s.Risk, Violations: s.PolicyViolations}
	if failOn != "" && plan.Rank(s.Risk) >= plan.Rank(failOn) {
		gate.Threshold = failOn
	}
	if gate.Threshold == "" && len(gate.Violations) == 0 {
		return nil
	}
	return gate
}
