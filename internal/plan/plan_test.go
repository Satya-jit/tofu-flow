package plan

import (
	"testing"

	"github.com/Satya-jit/tofu-flow/internal/policy"
)

const sample = `{
  "format_version": "1.2",
  "resource_changes": [
    {"address":"google_storage_bucket.assets","type":"google_storage_bucket",
     "change":{"actions":["delete","create"],"replace_paths":[["location"]]}},
    {"address":"google_compute_instance.web","type":"google_compute_instance",
     "change":{"actions":["update"]}},
    {"address":"random_id.suffix","type":"random_id",
     "change":{"actions":["create"]}},
    {"address":"google_project_iam_member.old","type":"google_project_iam_member",
     "action_reason":"delete_because_no_resource_config",
     "change":{"actions":["delete"]}},
    {"address":"data.google_project.current","type":"google_project","mode":"data",
     "change":{"actions":["read"]}},
    {"address":"google_compute_network.main","type":"google_compute_network",
     "change":{"actions":["no-op"]}}
  ]
}`

func TestSummarizeHighRiskFirst(t *testing.T) {
	sum, err := Summarize([]byte(sample), "dev")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Risk != High {
		t.Fatalf("risk = %s, want HIGH (stateful bucket replace)", sum.Risk)
	}
	if sum.Changes[0].Address != "google_storage_bucket.assets" {
		t.Fatalf("high-risk change not first: %+v", sum.Changes[0])
	}
	if len(sum.Changes[0].ReplacePaths) != 1 || sum.Changes[0].ReplacePaths[0] != "location" {
		t.Fatalf("replace paths lost: %+v", sum.Changes[0])
	}
	if sum.Destroys() != 2 {
		t.Fatalf("destroys = %d, want 2", sum.Destroys())
	}
	if sum.Counts["no-op"] != 0 {
		t.Fatal("no-op leaked into counts")
	}
}

func TestProdEscalatesDelete(t *testing.T) {
	data := `{"resource_changes":[{"address":"google_compute_instance.web",
	  "type":"google_compute_instance","change":{"actions":["delete"]}}]}`
	dev, _ := Summarize([]byte(data), "dev")
	if dev.Risk != Medium {
		t.Fatalf("dev delete risk = %s, want MEDIUM", dev.Risk)
	}
	prod, _ := Summarize([]byte(data), "prod")
	if prod.Risk != High {
		t.Fatalf("prod delete risk = %s, want HIGH", prod.Risk)
	}
}

func TestCreateOnlyIsLowRisk(t *testing.T) {
	data := `{"resource_changes":[{"address":"random_id.x","type":"random_id",
	  "change":{"actions":["create"]}}]}`
	sum, err := Summarize([]byte(data), "prod")
	if err != nil || sum.Risk != Low {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
}

func TestErroredPlanRefused(t *testing.T) {
	if _, err := Summarize([]byte(`{"errored":true}`), ""); err == nil {
		t.Fatal("errored plan must be refused")
	}
}

func TestLargeDestroyBatchEscalates(t *testing.T) {
	data := `{"resource_changes":[`
	for i := 0; i < 6; i++ {
		if i > 0 {
			data += ","
		}
		data += `{"address":"null_resource.x` + string(rune('0'+i)) +
			`","type":"null_resource","change":{"actions":["delete"]}}`
	}
	data += `]}`
	sum, err := Summarize([]byte(data), "dev")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Risk != High {
		t.Fatalf("6 deletes risk = %s, want HIGH", sum.Risk)
	}
}

func TestDeliveryIsNotProduction(t *testing.T) {
	data := `{"resource_changes":[{"address":"google_compute_instance.delivery",
	  "type":"google_compute_instance","change":{"actions":["delete"]}}]}`
	sum, _ := Summarize([]byte(data), "dev")
	if sum.Risk != Medium {
		t.Fatalf("delivery delete risk = %s, want MEDIUM", sum.Risk)
	}
}

func TestHeadlineAndAttributes(t *testing.T) {
	data := `{"resource_changes":[
	  {"address":"google_sql_database_instance.main","type":"google_sql_database_instance",
	   "change":{"actions":["delete","create"],"replace_paths":[["settings","tier"]],
	     "before":{"settings":{"tier":"db-custom-2"},"password":"old-secret","id":"x"},
	     "after":{"settings":{"tier":"db-custom-4"},"password":"new-secret"},
	     "after_sensitive":{"password":true}}},
	  {"address":"google_container_cluster.prod","type":"google_container_cluster",
	   "change":{"actions":["no-op"]}}
	],
	"resource_drift":[
	  {"address":"google_compute_firewall.web","type":"google_compute_firewall",
	   "change":{"actions":["update"],
	     "before":{"source_ranges":["10.0.0.0/8"]},
	     "after":{"source_ranges":["0.0.0.0/0"]}}}
	]}`
	sum, err := Summarize([]byte(data), "prod")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Unchanged != 1 {
		t.Fatalf("unchanged = %d", sum.Unchanged)
	}
	if len(sum.Drift) != 1 {
		t.Fatalf("drift = %+v", sum.Drift)
	}
	foundTier, foundSensitive := false, false
	for _, a := range sum.Changes[0].Attributes {
		if a.Path == "settings.tier" && a.Before == `"db-custom-2"` && a.After == `"db-custom-4"` {
			foundTier = true
		}
		if a.Path == "password" && a.Before == "(sensitive)" && a.After == "(sensitive)" {
			foundSensitive = true
		}
		if a.Path == "id" {
			t.Fatal("noise attribute id should be skipped")
		}
	}
	if !foundTier || !foundSensitive {
		t.Fatalf("attributes = %+v", sum.Changes[0].Attributes)
	}
	if sum.Headline == "" {
		t.Fatal("headline must be generated")
	}
	t.Log(sum.Headline)
}

func TestPolicyProtectedEscalates(t *testing.T) {
	data := `{"resource_changes":[
	  {"address":"google_compute_instance.web","type":"google_compute_instance",
	   "change":{"actions":["delete"]}},
	  {"address":"module.app.google_compute_instance.api","type":"google_compute_instance",
	   "change":{"actions":["delete","create"]}}]}`
	pol := policy.Policy{
		ProtectedTypes:     []string{"google_compute_instance"},
		ProtectedAddresses: []string{"module.app.*"},
	}
	sum, err := SummarizeWithPolicy([]byte(data), "dev", pol)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Risk != High {
		t.Fatalf("risk = %s, want HIGH", sum.Risk)
	}
	for _, ch := range sum.Changes {
		found := false
		for _, r := range ch.Reasons {
			if r == "protected by policy (.tofuflow.yaml)" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s missing protected reason: %v", ch.Address, ch.Reasons)
		}
	}
	// Protected create/update must not escalate.
	create := `{"resource_changes":[{"address":"google_compute_instance.new",
	  "type":"google_compute_instance","change":{"actions":["create"]}}]}`
	sum, _ = SummarizeWithPolicy([]byte(create), "dev", pol)
	if sum.Risk != Low {
		t.Fatalf("protected create risk = %s, want LOW", sum.Risk)
	}
}

func TestPolicyProdPatternEscalates(t *testing.T) {
	data := `{"resource_changes":[{"address":"google_compute_instance.web",
	  "type":"google_compute_instance","change":{"actions":["delete"]}}]}`
	pol := policy.Policy{ProdPatterns: []string{"eu-live"}}
	sum, _ := SummarizeWithPolicy([]byte(data), "EU-Live", pol)
	if sum.Risk != High {
		t.Fatalf("prod pattern risk = %s, want HIGH", sum.Risk)
	}
	sum, _ = SummarizeWithPolicy([]byte(data), "dev", pol)
	if sum.Risk != Medium {
		t.Fatalf("non-matching risk = %s, want MEDIUM", sum.Risk)
	}
}

func TestPolicyMaxDestroysViolation(t *testing.T) {
	data := `{"resource_changes":[
	  {"address":"null_resource.a","type":"null_resource","change":{"actions":["delete"]}},
	  {"address":"null_resource.b","type":"null_resource","change":{"actions":["delete"]}}]}`
	limit := 1
	sum, err := SummarizeWithPolicy([]byte(data), "dev",
		policy.Policy{MaxDestroys: &limit})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.PolicyViolations) != 1 {
		t.Fatalf("violations = %v", sum.PolicyViolations)
	}
	if sum.Risk != High {
		t.Fatalf("risk = %s, want HIGH (batch over limit)", sum.Risk)
	}
	// Within limit: no violation.
	limit = 5
	sum, _ = SummarizeWithPolicy([]byte(data), "dev",
		policy.Policy{MaxDestroys: &limit})
	if len(sum.PolicyViolations) != 0 || sum.Risk != Medium {
		t.Fatalf("within limit: violations=%v risk=%s", sum.PolicyViolations, sum.Risk)
	}
	// Default threshold escalates risk but records no violation:
	// violations are reserved for explicitly configured limits.
	big := `{"resource_changes":[`
	for i := 0; i < 6; i++ {
		if i > 0 {
			big += ","
		}
		big += `{"address":"null_resource.x` + string(rune('0'+i)) +
			`","type":"null_resource","change":{"actions":["delete"]}}`
	}
	big += `]}`
	sum, _ = Summarize([]byte(big), "dev")
	if sum.Risk != High || len(sum.PolicyViolations) != 0 {
		t.Fatalf("default batch: risk=%s violations=%v", sum.Risk, sum.PolicyViolations)
	}
}
