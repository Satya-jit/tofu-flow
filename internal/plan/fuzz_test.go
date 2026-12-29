package plan

import (
	"strings"
	"testing"

	"github.com/Satya-jit/tofu-flow/internal/policy"
)

// FuzzSummarize asserts plan summarisation never panics or hangs on
// arbitrary input, and that sensitive values never leak into the
// summary regardless of input shape.
func FuzzSummarize(f *testing.F) {
	seeds := []string{
		`{}`,
		`{"errored":true}`,
		`{"resource_changes":[]}`,
		`{"resource_changes":[{"address":"a.b","type":"a","change":{"actions":["create"],"after":{"x":1}}}]}`,
		`{"resource_changes":[{"address":"google_sql_database_instance.main","type":"google_sql_database_instance","action_reason":"replace_because_cannot_update","change":{"actions":["delete","create"],"before":{"tier":"db-custom-2","password":"hunter2"},"after":{"tier":"db-custom-4"},"after_unknown":{"id":true},"before_sensitive":{"password":true},"replace_paths":[["tier"]]}}]}`,
		`{"resource_changes":[{"address":"a.b","type":"a","change":{"actions":["delete"],"before":{"nested":{"deep":{"deeper":{"value":"x"}}}}}}]}`,
		`{"resource_drift":[{"address":"a.b","type":"a","change":{"actions":["update"],"before":{"x":1},"after":{"x":2}}}]}`,
		`not json at all`,
		`{"resource_changes":[{"address":123}]}`,
		`{"resource_changes":[{"address":"a.b","type":"a","change":{"actions":["bogus","actions"]}}]}`,
		strings.Repeat(`{"a":`, 200) + `1` + strings.Repeat(`}`, 200),
	}
	for _, seed := range seeds {
		f.Add([]byte(seed), "prod")
	}
	f.Add([]byte(`{"resource_changes":[]}`), "")
	maxDestroys := 1
	pol := policy.Policy{
		MaxDestroys:        &maxDestroys,
		ProtectedAddresses: []string{"module.*"},
		ProdPatterns:       []string{"live"},
	}
	f.Fuzz(func(t *testing.T, data []byte, env string) {
		sum, err := SummarizeWithPolicy(data, env, pol)
		if err != nil {
			return
		}
		if Rank(sum.Risk) < 0 || Rank(sum.Risk) > 2 {
			t.Fatalf("invalid summary risk %q", sum.Risk)
		}
		for _, ch := range append(sum.Changes, sum.Drift...) {
			for _, attr := range ch.Attributes {
				if attr.Sensitive && (attr.Before != "(sensitive)" ||
					(attr.After != "(sensitive)" && attr.After != "(known after apply)")) {
					t.Fatalf("sensitive attribute leaked: %+v", attr)
				}
				if strings.Contains(attr.Before, "hunter2") || strings.Contains(attr.After, "hunter2") {
					t.Fatalf("seed secret leaked: %+v", attr)
				}
			}
		}
	})
}
