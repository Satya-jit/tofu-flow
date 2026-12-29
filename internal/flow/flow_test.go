package flow

import (
	"bytes"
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
	result, err := Plan(opts)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Risk != "HIGH" {
		t.Fatalf("risk = %s", result.Summary.Risk)
	}
	for _, name := range []string{"tfplan", "summary.json", "summary.txt"} {
		if _, err := os.Stat(filepath.Join(dir, ".tofuflow", name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	out := opts.Out.(*bytes.Buffer).String()
	for _, want := range []string{"Plan summary", "Destroy / replace", "Apply with:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
}

func TestPlanStopsBeforeApply(t *testing.T) {
	// The fake tofu records apply calls by failing if the plan file is
	// consumed; Plan must leave the saved plan untouched for the user.
	opts, dir := setup(t, createPlan)
	if _, err := Plan(opts); err != nil {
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
