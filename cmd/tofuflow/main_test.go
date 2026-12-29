package main

import "testing"

func TestParseArgs(t *testing.T) {
	cmd, opts, err := parseArgs([]string{"plan", "--env", "prod",
		"--fail-on", "high", "--policy", "team.yaml", "--bin=terraform",
		"--", "-target=module.app"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd != "plan" || opts.Env != "prod" || opts.FailOn != "HIGH" ||
		opts.PolicyPath != "team.yaml" || opts.Bin != "terraform" {
		t.Fatalf("cmd=%s opts=%+v", cmd, opts)
	}
	if len(opts.ExtraPlanArgs) != 1 || opts.ExtraPlanArgs[0] != "-target=module.app" {
		t.Fatalf("extra = %v", opts.ExtraPlanArgs)
	}
}

func TestParseArgsDefaults(t *testing.T) {
	cmd, opts, err := parseArgs(nil)
	if err != nil || cmd != "plan" || opts.Bin != "" || opts.FailOn != "" {
		t.Fatalf("cmd=%s opts=%+v err=%v", cmd, opts, err)
	}
}

func TestParseArgsErrors(t *testing.T) {
	for _, args := range [][]string{
		{"plan", "--fail-on", "CRITICAL"},
		{"plan", "--fail-on"},
		{"plan", "--bogus"},
		{"apply"},
	} {
		if _, _, err := parseArgs(args); err == nil {
			t.Fatalf("args %v: expected usage error", args)
		}
	}
}
