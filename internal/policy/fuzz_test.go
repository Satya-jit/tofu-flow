package policy

import "testing"

// FuzzParse asserts the policy parser never panics or hangs on
// arbitrary input: every input either parses or returns an error.
func FuzzParse(f *testing.F) {
	seeds := []string{
		"",
		"fail_on: HIGH\n",
		"max_destroys: 2\nprotected_types: [google_sql_database_instance]\n",
		"protected_addresses:\n  - \"module.gke.*\"\n  - 'a#b'\n",
		"prod_patterns: [production-eu, live] # comment\n",
		"unknown_key: 1\n",
		"fail_on: CRITICAL\n",
		"max_destroys: -1\n",
		"protected_types: [unterminated\n",
		"- orphan list item\n",
		"protected_addresses: [\"[invalid glob\"]\n",
		"fail_on: HIGH\nfail_on: LOW\n",
		"::: not yaml :::\n",
		"max_destroys: 999999999999999999999999\n",
		"protected_types: []\n",
		"\x00\x01\x02 binary \xff\xfe\n",
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Parse(data)
		if err != nil {
			return
		}
		// A successfully parsed policy must be safe to evaluate.
		_ = p.MaxDestroyLimit()
		_ = p.IsProtected("google_sql_database_instance", "module.gke.main")
		_ = p.MatchesProd("prod", "google_sql_database_instance.main")
		if p.FailOn != "" && p.FailOn != "LOW" && p.FailOn != "MEDIUM" && p.FailOn != "HIGH" {
			t.Fatalf("parsed invalid fail_on %q", p.FailOn)
		}
		if p.MaxDestroys != nil && *p.MaxDestroys < 0 {
			t.Fatalf("parsed negative max_destroys %d", *p.MaxDestroys)
		}
	})
}
