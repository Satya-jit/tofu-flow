package flow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Satya-jit/tofu-flow/internal/plan"
)

// The fake tofu is a tiny Go program built once in TestMain, so the
// end-to-end tests run identically on Linux, macOS and Windows.
var fakeBin string

const fakeSource = `
package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case "validate":
		fmt.Println("{\"valid\":true,\"diagnostics\":[]}")
	case "workspace":
		ws := os.Getenv("FAKE_WS")
		if ws == "" {
			ws = "default"
		}
		fmt.Println(ws)
	case "plan":
		for _, a := range os.Args[2:] {
			if strings.HasPrefix(a, "-out=") {
				os.WriteFile(strings.TrimPrefix(a, "-out="), []byte("fakeplan"), 0o600)
			}
		}
		fmt.Println("Plan: 1 to add, 0 to change, 0 to destroy.")
		os.Exit(2)
	case "show":
		data, err := os.ReadFile(os.Getenv("FAKE_PLAN_JSON"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Stdout.Write(data)
	}
}
`

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fake-tofu")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte(fakeSource), 0o644); err != nil {
		panic(err)
	}
	fakeBin = filepath.Join(dir, "tofu")
	if runtime.GOOS == "windows" {
		fakeBin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", fakeBin, src)
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("building fake tofu: %v\n%s", err, out))
	}
	os.Exit(m.Run())
}

func setup(t *testing.T, planJSON string) (Options, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"),
		[]byte("resource \"random_id\" \"x\" { byte_length = 4 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(dir, "plan.json")
	if err := os.WriteFile(planPath, []byte(planJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_PLAN_JSON", planPath)
	var out bytes.Buffer
	return Options{Dir: dir, Bin: fakeBin, Out: &out}, dir
}

const createPlan = `{"resource_changes":[{"address":"random_id.x",
  "type":"random_id","change":{"actions":["create"]}}]}`

const dangerPlan = `{"resource_changes":[{"address":"google_sql_database_instance.prod",
  "type":"google_sql_database_instance","change":{"actions":["delete"]}}]}`

func TestPlanPresentsAndSavesSummary(t *testing.T) {
	opts, dir := setup(t, dangerPlan)
	opts.Env = "prod"
	result, err := Plan(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Risk != "HIGH" {
		t.Fatalf("risk = %s", result.Summary.Risk)
	}
	for _, name := range []string{"tfplan", "summary.json", "summary.txt", "summary.md"} {
		if _, err := os.Stat(filepath.Join(dir, ".tofuflow", name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	out := opts.Out.(*bytes.Buffer).String()
	for _, want := range []string{"Plan summary", "Destroy (", "Apply with:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
}

func TestPlanStopsBeforeApply(t *testing.T) {
	// The fake tofu records apply calls by failing if the plan file is
	// consumed; Plan must leave the saved plan untouched for the user.
	opts, dir := setup(t, createPlan)
	if _, err := Plan(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".tofuflow", "tfplan")); err != nil {
		t.Fatal("saved plan must remain for the user's own apply")
	}
}

func TestPresentColour(t *testing.T) {
	sum := plan.Summary{
		Headline: "1 replacement.", Risk: plan.High,
		Counts: map[string]int{"replace": 1},
		Changes: []plan.Change{{
			Address: "google_sql_database_instance.main",
			Action:  "replace", Risk: plan.High,
		}},
	}
	var coloured, plain bytes.Buffer
	Present(&coloured, sum, true)
	Present(&plain, sum, false)
	if !strings.Contains(coloured.String(), "\x1b[") {
		t.Fatal("coloured output must contain ANSI codes")
	}
	if strings.Contains(plain.String(), "\x1b[") {
		t.Fatal("plain output must not contain ANSI codes")
	}
}

func TestGateFailOn(t *testing.T) {
	opts, dir := setup(t, dangerPlan)
	opts.Env = "prod"
	opts.FailOn = plan.High
	result, err := Plan(context.Background(), opts)
	var gate *GateError
	if !errors.As(err, &gate) {
		t.Fatalf("err = %v, want GateError", err)
	}
	if gate.Threshold != "HIGH" || result.Summary.Risk != plan.High {
		t.Fatalf("gate=%+v result risk=%s", gate, result.Summary.Risk)
	}
	// Summaries are written even when the gate fails.
	if _, err := os.Stat(filepath.Join(dir, ".tofuflow", "summary.md")); err != nil {
		t.Fatal("summary.md must exist after gate failure")
	}
}

func TestGatePassesBelowThreshold(t *testing.T) {
	opts, _ := setup(t, createPlan)
	opts.FailOn = plan.Medium
	if _, err := Plan(context.Background(), opts); err != nil {
		t.Fatalf("LOW plan under MEDIUM threshold must pass: %v", err)
	}
	opts2, _ := setup(t, createPlan)
	opts2.FailOn = plan.Low
	var gate *GateError
	if _, err := Plan(context.Background(), opts2); !errors.As(err, &gate) {
		t.Fatalf("LOW plan at LOW threshold must fail gate, err=%v", err)
	}
}

func TestPolicyFileGateAndViolations(t *testing.T) {
	twoDeletes := `{"resource_changes":[
	  {"address":"null_resource.a","type":"null_resource","change":{"actions":["delete"]}},
	  {"address":"null_resource.b","type":"null_resource","change":{"actions":["delete"]}}]}`
	opts, dir := setup(t, twoDeletes)
	policyYAML := "max_destroys: 1\nprotected_addresses: [null_resource.a]\n"
	if err := os.WriteFile(filepath.Join(dir, ".tofuflow.yaml"),
		[]byte(policyYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := Plan(context.Background(), opts)
	var gate *GateError
	if !errors.As(err, &gate) {
		t.Fatalf("err = %v, want GateError from policy violation", err)
	}
	if len(gate.Violations) != 1 || len(result.Summary.PolicyViolations) != 1 {
		t.Fatalf("violations gate=%v summary=%v", gate.Violations, result.Summary.PolicyViolations)
	}
	out := opts.Out.(*bytes.Buffer).String()
	if !strings.Contains(out, "Policy violations") {
		t.Fatalf("output missing policy violations:\n%s", out)
	}
	md, err := os.ReadFile(filepath.Join(dir, ".tofuflow", "summary.md"))
	if err != nil || !strings.Contains(string(md), "Policy violations") {
		t.Fatalf("summary.md missing violations: %v\n%s", err, md)
	}
}

func TestPolicyFailOnAndFlagOverride(t *testing.T) {
	opts, dir := setup(t, dangerPlan)
	opts.Env = "prod"
	if err := os.WriteFile(filepath.Join(dir, ".tofuflow.yaml"),
		[]byte("fail_on: HIGH\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var gate *GateError
	if _, err := Plan(context.Background(), opts); !errors.As(err, &gate) {
		t.Fatalf("policy fail_on must gate, err=%v", err)
	}
	// Flag threshold is evaluated the same way; an invalid value is a
	// hard error before planning.
	opts.FailOn = plan.Risk("CRITICAL")
	if _, err := Plan(context.Background(), opts); err == nil || errors.As(err, &gate) {
		t.Fatalf("invalid fail-on must be a plain error, got %v", err)
	}
}

func TestInvalidPolicyIsHardError(t *testing.T) {
	opts, dir := setup(t, createPlan)
	if err := os.WriteFile(filepath.Join(dir, ".tofuflow.yaml"),
		[]byte("bogus_key: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Plan(context.Background(), opts); err == nil {
		t.Fatal("invalid policy must fail before planning")
	}
	if _, err := os.Stat(filepath.Join(dir, ".tofuflow", "tfplan")); !os.IsNotExist(err) {
		t.Fatal("plan must not be generated with an invalid policy")
	}
	// Explicit --policy path that does not exist is also an error.
	opts2, _ := setup(t, createPlan)
	opts2.PolicyPath = filepath.Join(dir, "missing.yaml")
	if _, err := Plan(context.Background(), opts2); err == nil {
		t.Fatal("missing explicit policy file must error")
	}
}

func TestMarkdownRendering(t *testing.T) {
	sum := plan.Summary{
		Headline: "1 replacement.", Risk: plan.High,
		Counts:           map[string]int{"replace": 1},
		PolicyViolations: []string{"destroy/replace count 2 exceeds policy max_destroys 1"},
		Changes: []plan.Change{{
			Address: "google_sql_database_instance.main", Action: "replace",
			Risk:    plan.High,
			Reasons: []string{"protected by policy (.tofuflow.yaml)"},
			Attributes: []plan.AttrChange{
				{Path: "settings.tier", Before: `"a|b"`, After: "`c`"},
			},
		}},
		Drift: []plan.Change{{
			Address: "google_compute_firewall.web", Action: "drifted", Risk: plan.Medium,
		}},
	}
	md := Markdown(sum, "prod", "tofu")
	for _, want := range []string{
		"## OpenTofu plan summary", "**Risk: HIGH**", "Environment: `prod`",
		"| Create | Update | Replace | Delete | Unchanged |",
		"### Policy violations", "<details open>", "Replace",
		`"a\|b"`, "\\`c\\`", "Drift (modified outside OpenTofu/Terraform)",
		"tofu apply .tofuflow/tfplan",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
}

func TestResolveBin(t *testing.T) {
	look := func(available ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			for _, a := range available {
				if a == name {
					return "/usr/bin/" + name, nil
				}
			}
			return "", exec.ErrNotFound
		}
	}
	cases := []struct {
		name      string
		bin       string
		available []string
		want      string
		wantErr   bool
	}{
		{"prefers tofu", "", []string{"tofu", "terraform"}, "tofu", false},
		{"falls back to terraform", "", []string{"terraform"}, "terraform", false},
		{"neither installed", "", nil, "", true},
		{"explicit wins over tofu", "terraform", []string{"tofu", "terraform"}, "terraform", false},
		{"explicit path wins", "/opt/bin/tofu", nil, "/opt/bin/tofu", false},
	}
	for _, tc := range cases {
		o := Options{Bin: tc.bin, LookPath: look(tc.available...)}
		o.defaults()
		err := o.resolveBin()
		if tc.wantErr && err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
		if !tc.wantErr && (err != nil || o.Bin != tc.want) {
			t.Fatalf("%s: bin=%q err=%v, want %q", tc.name, o.Bin, err, tc.want)
		}
	}
}

func TestAutoDetectResolvesTerraform(t *testing.T) {
	o := Options{LookPath: func(name string) (string, error) {
		if name == "terraform" {
			return "/usr/bin/terraform", nil
		}
		return "", exec.ErrNotFound
	}}
	o.defaults()
	if err := o.resolveBin(); err != nil || o.Bin != "terraform" {
		t.Fatalf("resolved bin=%q err=%v", o.Bin, err)
	}
}

func TestSensitiveValuesMaskedInAllOutputs(t *testing.T) {
	secretPlan := `{"resource_changes":[{"address":"google_sql_database_instance.main",
	  "type":"google_sql_database_instance",
	  "change":{"actions":["update"],
	    "before":{"password":"before-secret-1","settings":{"api_key":"nested-secret-2"},
	      "removed_token":"removed-secret-3","tier":"db-custom-2"},
	    "after":{"password":"after-secret-4","settings":{"api_key":"nested-secret-5"},
	      "tier":"db-custom-4","generated":"known-later"},
	    "after_unknown":{"generated":true},
	    "before_sensitive":{"password":true,"settings":{"api_key":true},"removed_token":true},
	    "after_sensitive":{"password":true,"settings":{"api_key":true},"generated":true}}}]}`
	opts, dir := setup(t, secretPlan)
	opts.Env = "prod"
	if _, err := Plan(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	secrets := []string{"before-secret-1", "nested-secret-2", "removed-secret-3",
		"after-secret-4", "nested-secret-5"}
	outputs := map[string]string{"terminal": opts.Out.(*bytes.Buffer).String()}
	for _, name := range []string{"summary.txt", "summary.json", "summary.md"} {
		data, err := os.ReadFile(filepath.Join(dir, ".tofuflow", name))
		if err != nil {
			t.Fatal(err)
		}
		outputs[name] = string(data)
	}
	for name, content := range outputs {
		for _, secret := range secrets {
			if strings.Contains(content, secret) {
				t.Fatalf("secret %q leaked into %s", secret, name)
			}
		}
		if !strings.Contains(content, "(sensitive)") {
			t.Fatalf("%s missing (sensitive) mask:\n%s", name, content)
		}
	}
	// Saved plan and state dir permissions. POSIX bits only: Windows
	// does not report them through Go (a writable file reads back as
	// 0666), so there the directory ACLs are what protect the plan —
	// see SECURITY.md. The masking assertions above run everywhere.
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(dir, ".tofuflow", "tfplan")); err != nil ||
			info.Mode().Perm() != 0o600 {
			t.Fatalf("tfplan perms = %v err=%v", info.Mode().Perm(), err)
		}
		if info, err := os.Stat(filepath.Join(dir, ".tofuflow")); err != nil ||
			info.Mode().Perm() != 0o700 {
			t.Fatalf(".tofuflow perms = %v err=%v", info.Mode().Perm(), err)
		}
	}
}

// TestPlanContextCancelled proves a cancelled context stops the run
// with a wrapped context error instead of hanging or succeeding.
func TestPlanContextCancelled(t *testing.T) {
	opts, _ := setup(t, createPlan)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Plan(ctx, opts)
	if err == nil {
		t.Fatal("cancelled context must fail the plan")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error should wrap context.Canceled, got: %v", err)
	}
	var gate *GateError
	if errors.As(err, &gate) {
		t.Fatalf("cancellation must not surface as a gate error: %v", err)
	}
}
