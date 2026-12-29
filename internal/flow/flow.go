// Package flow runs fmt -> init -> validate -> plan (OpenTofu or
// Terraform) and renders a structured plan summary: impact grouped by
// action, risk-ranked, with attribute-level changes. Scope ends at
// the plan; apply is performed with OpenTofu or Terraform directly
// against the saved plan file.
package flow

import (
	"bytes"
	"encoding/json"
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

type Options struct {
	Dir           string
	Bin           string // tofu or terraform (path or name)
	Env           string
	VarFiles      []string
	Vars          []string
	ExtraPlanArgs []string
	SkipInit      bool
	SkipFmt       bool
	LockTimeout   string
	NoColor       bool
	// FailOn is the risk gate threshold (LOW, MEDIUM or HIGH). Empty
	// falls back to the policy file's fail_on; both empty disables
	// the threshold gate (policy violations still fail).
	FailOn string
	// PolicyPath overrides the policy file location. Empty means
	// <dir>/.tofuflow.yaml, loaded when present.
	PolicyPath string
	Out        io.Writer
	Now        func() time.Time
	// LookPath resolves a binary name on PATH; injectable for tests.
	// Defaults to exec.LookPath.
	LookPath func(string) (string, error)
}

// GateError reports a failed risk gate: plan risk at or above the
// fail-on threshold, or explicit policy violations. The plan and
// summaries are still written; only the exit status signals failure.
// main maps it to exit code 3.
type GateError struct {
	Risk       plan.Risk
	Threshold  string // empty when only violations triggered the gate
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
	CreatedAt time.Time    `json:"created_at"`
	Workspace string       `json:"workspace"`
	Env       string       `json:"env,omitempty"`
	PlanFile  string       `json:"plan_file"`
	Summary   plan.Summary `json:"summary"`
}

func (o Options) run(args ...string) (int, error) {
	cmd := exec.Command(o.Bin, args...)
	cmd.Dir = o.Dir
	cmd.Stdout = o.Out
	cmd.Stderr = o.Out
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode(), nil
	}
	return 1, fmt.Errorf("could not run %s: %w (is OpenTofu installed and on PATH?)", o.Bin, err)
}

func (o Options) capture(args ...string) (string, int, error) {
	cmd := exec.Command(o.Bin, args...)
	cmd.Dir = o.Dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if err == nil {
		return buf.String(), 0, nil
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return buf.String(), exit.ExitCode(), nil
	}
	return "", 1, fmt.Errorf("could not run %s: %w", o.Bin, err)
}

func (o Options) step(n, total int, title string) {
	c := palette{o.colorEnabled()}
	fmt.Fprintf(o.Out, "\n%s %s\n", c.dim(fmt.Sprintf("[%d/%d]", n, total)), c.cyan(title))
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

// Check runs fmt + init + validate.
func Check(o Options) error {
	o.defaults()
	if err := o.resolveBin(); err != nil {
		return err
	}
	return o.check(o.checkSteps())
}

func (o Options) check(total int) error {
	n := 0
	if !o.SkipFmt {
		n++
		o.step(n, total, "fmt check")
		out, code, err := o.capture("fmt", "-check", "-recursive")
		if err != nil {
			return err
		}
		if code != 0 {
			fmt.Fprintln(o.Out, out)
			return fmt.Errorf("unformatted files listed above; run: %s fmt -recursive", o.Bin)
		}
		fmt.Fprintln(o.Out, "  ok")
	}
	if !o.SkipInit {
		n++
		o.step(n, total, "init")
		code, err := o.run("init", "-input=false")
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("init failed — see output above")
		}
	}
	n++
	o.step(n, total, "validate")
	out, code, err := o.capture("validate", "-json")
	if err != nil {
		return err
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
			fmt.Fprintf(o.Out, "  %s: %s%s\n", strings.ToUpper(d.Severity), d.Summary, loc)
			if d.Detail != "" {
				fmt.Fprintf(o.Out, "    %s\n", d.Detail)
			}
		}
	}
	if code != 0 || !result.Valid {
		return fmt.Errorf("validation failed; plan not generated")
	}
	fmt.Fprintln(o.Out, "  configuration valid")
	return nil
}

func (o Options) workspace() string {
	out, code, err := o.capture("workspace", "show")
	if err != nil || code != 0 {
		return "default"
	}
	return strings.TrimSpace(out)
}

// Present renders the structured plan summary: headline, risk, then
// changes grouped by action with attribute-level detail.
func Present(out io.Writer, s plan.Summary, color bool) {
	c := palette{color}
	fmt.Fprintf(out, "\n%s\n  %s\n", c.bold("Plan summary"), s.Headline)
	fmt.Fprintf(out, "  Risk: %s\n", c.risk(s.Risk))
	fmt.Fprintf(out, "  create %d · update %d · replace %d · delete %d · unchanged %d\n",
		s.Counts["create"], s.Counts["update"], s.Counts["replace"],
		s.Counts["delete"], s.Unchanged)

	groups := []struct {
		title   string
		actions []string
	}{
		{"Destroy / replace", []string{"replace", "delete"}},
		{"Update in place", []string{"update"}},
		{"Create", []string{"create"}},
		{"Other", []string{"forget", "read"}},
	}
	for _, g := range groups {
		var changes []plan.Change
		for _, ch := range s.Changes {
			for _, a := range g.actions {
				if ch.Action == a {
					changes = append(changes, ch)
				}
			}
		}
		if len(changes) == 0 {
			continue
		}
		fmt.Fprintf(out, "\n%s\n", c.bold(g.title))
		for _, ch := range changes {
			fmt.Fprintf(out, "  [%s] %s — %s\n", c.risk(ch.Risk), ch.Address, ch.Action)
			for _, attr := range ch.Attributes {
				fmt.Fprintf(out, "      %s: %s -> %s\n", attr.Path, attr.Before, attr.After)
			}
			for _, r := range ch.Reasons {
				fmt.Fprintf(out, "      %s %s\n", c.dim("reason:"), r)
			}
		}
	}

	if len(s.PolicyViolations) > 0 {
		fmt.Fprintf(out, "\n%s\n", c.bold("Policy violations"))
		for _, v := range s.PolicyViolations {
			fmt.Fprintf(out, "  %s %s\n", c.red("!"), v)
		}
	}

	if len(s.Drift) > 0 {
		fmt.Fprintf(out, "\n%s\n", c.bold("Drift (modified outside OpenTofu/Terraform)"))
		for _, ch := range s.Drift {
			fmt.Fprintf(out, "  %s\n", ch.Address)
			for _, attr := range ch.Attributes {
				fmt.Fprintf(out, "      %s: %s -> %s\n", attr.Path, attr.Before, attr.After)
			}
		}
	}
}

func (o Options) loadPolicy() (policy.Policy, error) {
	if o.PolicyPath != "" {
		pol, found, err := policy.LoadFile(o.PolicyPath)
		if err != nil {
			return policy.Policy{}, err
		}
		if !found {
			return policy.Policy{}, fmt.Errorf("policy file %s not found", o.PolicyPath)
		}
		return pol, nil
	}
	pol, _, err := policy.Load(o.Dir)
	return pol, err
}

// Plan runs checks, writes a saved plan and renders its summary.
// Apply is out of scope and performed with OpenTofu directly. When
// the risk gate fails, Plan returns the Result together with a
// *GateError; summaries are written either way.
func Plan(o Options) (Result, error) {
	o.defaults()
	if err := o.resolveBin(); err != nil {
		return Result{}, err
	}
	// Policy is loaded and validated before any plan work: an invalid
	// policy file is a hard error, never silently ignored.
	pol, err := o.loadPolicy()
	if err != nil {
		return Result{}, err
	}
	failOn := o.FailOn
	if failOn == "" {
		failOn = pol.FailOn
	}
	if failOn != "" {
		threshold, err := plan.ParseRisk(failOn)
		if err != nil {
			return Result{}, fmt.Errorf("invalid fail-on threshold: %w", err)
		}
		failOn = string(threshold)
	}
	total := o.checkSteps() + 2
	if err := o.check(total); err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(o.stateDir(), 0o700); err != nil {
		return Result{}, err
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
	code, err := o.run(args...)
	if err != nil {
		return Result{}, err
	}
	if code == 1 {
		return Result{}, fmt.Errorf("plan failed — see output above. Nothing was applied")
	}
	// detailed-exitcode: 0 = no changes, 2 = changes present. Both fine.

	o.step(total, total, "summary")
	out, code, err := o.capture("show", "-json", ".tofuflow/tfplan")
	if err != nil {
		return Result{}, err
	}
	if code != 0 {
		fmt.Fprintln(o.Out, out)
		return Result{}, fmt.Errorf("could not read the saved plan back")
	}
	ws := o.workspace()
	env := o.Env
	if env == "" && ws != "default" {
		env = ws
	}
	summary, err := plan.SummarizeWithPolicy([]byte(out), env, pol)
	if err != nil {
		return Result{}, err
	}
	// Saved plans can contain sensitive values in plain text.
	_ = os.Chmod(o.planFile(), 0o600)

	result := Result{
		CreatedAt: o.Now(), Workspace: ws, Env: env,
		PlanFile: o.planFile(), Summary: summary,
	}
	if data, err := json.MarshalIndent(result, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(o.stateDir(), "summary.json"), data, 0o600)
	}
	var text bytes.Buffer
	Present(&text, summary, false)
	_ = os.WriteFile(filepath.Join(o.stateDir(), "summary.txt"), text.Bytes(), 0o600)
	_ = os.WriteFile(filepath.Join(o.stateDir(), "summary.md"),
		[]byte(Markdown(summary, env, filepath.Base(o.Bin))), 0o600)
	Present(o.Out, summary, o.colorEnabled())

	if summary.Total() > 0 {
		fmt.Fprintf(o.Out, "\nSaved plan: .tofuflow/tfplan\nApply with: %s apply .tofuflow/tfplan\n",
			filepath.Base(o.Bin))
	}

	if gate := gateError(summary, failOn); gate != nil {
		return result, gate
	}
	return result, nil
}

func gateError(s plan.Summary, failOn string) *GateError {
	gate := &GateError{Risk: s.Risk, Violations: s.PolicyViolations}
	if failOn != "" && plan.Rank(s.Risk) >= plan.Rank(plan.Risk(failOn)) {
		gate.Threshold = failOn
	}
	if gate.Threshold == "" && len(gate.Violations) == 0 {
		return nil
	}
	return gate
}
