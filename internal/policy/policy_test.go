package policy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseFull(t *testing.T) {
	p, err := Parse([]byte(`
# team policy
fail_on: high
max_destroys: 2
protected_types: [google_sql_database_instance, "google_storage_bucket"]
protected_addresses:
  - google_container_cluster.prod
  - 'module.gke.*'
prod_patterns:
  - production-eu # inline comment
  - "live#1"
`))
	if err != nil {
		t.Fatal(err)
	}
	if p.FailOn != "HIGH" {
		t.Fatalf("fail_on = %q", p.FailOn)
	}
	if p.MaxDestroys == nil || *p.MaxDestroys != 2 {
		t.Fatalf("max_destroys = %v", p.MaxDestroys)
	}
	if len(p.ProtectedTypes) != 2 || len(p.ProtectedAddresses) != 2 {
		t.Fatalf("protected = %+v", p)
	}
	if len(p.ProdPatterns) != 2 || p.ProdPatterns[1] != "live#1" {
		t.Fatalf("prod_patterns = %v", p.ProdPatterns)
	}
	if !p.IsProtected("google_sql_database_instance", "anything") {
		t.Fatal("protected type not matched")
	}
	if !p.IsProtected("other", "module.gke.google_container_cluster.main") {
		t.Fatal("protected address glob not matched")
	}
	if p.IsProtected("other", "google_compute_instance.web") {
		t.Fatal("unprotected resource matched")
	}
	if !p.MatchesProd("Production-EU", "") || !p.MatchesProd("", "x.live#1.y") {
		t.Fatal("prod pattern not matched")
	}
}

func TestParseEmpty(t *testing.T) {
	p, err := Parse([]byte("# only a comment\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if p.FailOn != "" || p.MaxDestroys != nil || p.MaxDestroyLimit() != DefaultMaxDestroys {
		t.Fatalf("empty policy = %+v", p)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"unknown key":        "bogus: 1\n",
		"bad fail_on":        "fail_on: CRITICAL\n",
		"negative destroys":  "max_destroys: -1\n",
		"non-integer":        "max_destroys: many\n",
		"scalar list":        "protected_types: google_storage_bucket\n",
		"duplicate key":      "fail_on: HIGH\nfail_on: LOW\n",
		"orphan list item":   "- google_storage_bucket\n",
		"bad glob":           "protected_addresses: ['[unclosed']\n",
		"no colon":           "fail_on HIGH\n",
		"empty inline item":  "prod_patterns: [prod, ]\n",
		"unterminated quote": "prod_patterns: [\"prod]\n",
	}
	for name, input := range cases {
		if _, err := Parse([]byte(input)); err == nil {
			t.Fatalf("%s: expected error for %q", name, input)
		}
	}
}

func TestLoadMissingAndPresent(t *testing.T) {
	dir := t.TempDir()
	p, found, err := Load(dir)
	if err != nil || found || p.FailOn != "" {
		t.Fatalf("missing: p=%+v found=%v err=%v", p, found, err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName),
		[]byte("fail_on: MEDIUM\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, found, err = Load(dir)
	if err != nil || !found || p.FailOn != "MEDIUM" {
		t.Fatalf("present: p=%+v found=%v err=%v", p, found, err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName),
		[]byte("bogus: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err = Load(dir); err == nil {
		t.Fatal("invalid policy file must error")
	}
}
