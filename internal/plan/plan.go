// Package plan turns `tofu show -json` output into a structured,
// risk-ranked impact summary: changes grouped by action, with
// attribute-level before/after values. Sensitive values are masked,
// so summaries are safe to paste into a PR. Optional policy rules
// (.tofuflow.yaml) escalate protected resources and record violations.
package plan

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/Satya-jit/tofu-flow/internal/policy"
)

// Risk is the assessed impact level of a change or a whole plan.
type Risk string

// Risk levels, ordered Low < Medium < High (see Rank).
const (
	Low    Risk = "LOW"
	Medium Risk = "MEDIUM"
	High   Risk = "HIGH"
)

// Rank orders risk levels for threshold comparisons: LOW < MEDIUM < HIGH.
func Rank(r Risk) int {
	switch r {
	case High:
		return 2
	case Medium:
		return 1
	default:
		return 0
	}
}

// ParseRisk validates a risk level name (case-insensitive).
func ParseRisk(s string) (Risk, error) {
	switch r := Risk(strings.ToUpper(strings.TrimSpace(s))); r {
	case Low, Medium, High:
		return r, nil
	default:
		return "", fmt.Errorf("risk level must be LOW, MEDIUM or HIGH, got %q", s)
	}
}

// AttrChange is one flattened attribute-level before/after change.
// Sensitive values are masked before they reach this type.
type AttrChange struct {
	Path      string `json:"path"`
	Before    string `json:"before"`
	After     string `json:"after"`
	Sensitive bool   `json:"sensitive,omitempty"`
}

// Change is one resource change with its assessed risk.
type Change struct {
	Address      string       `json:"address"`
	Action       string       `json:"action"` // create, update, delete, replace, read, forget
	Risk         Risk         `json:"risk"`
	Reasons      []string     `json:"reasons,omitempty"`
	ReplacePaths []string     `json:"replace_paths,omitempty"`
	Attributes   []AttrChange `json:"attributes,omitempty"`
}

// Summary is the structured impact assessment of one saved plan.
type Summary struct {
	Risk      Risk           `json:"risk"`
	Headline  string         `json:"headline"`
	Counts    map[string]int `json:"counts"`
	Unchanged int            `json:"unchanged"`
	Changes   []Change       `json:"changes"`
	Drift     []Change       `json:"drift,omitempty"`
	// PolicyViolations lists explicit .tofuflow.yaml limits the plan
	// exceeds. Non-empty fails the risk gate regardless of threshold.
	PolicyViolations []string `json:"policy_violations,omitempty"`
}

// Destroys returns the delete+replace count.
func (s Summary) Destroys() int {
	return s.Counts["delete"] + s.Counts["replace"]
}

// Total returns the number of resource changes in the plan.
func (s Summary) Total() int {
	n := 0
	for _, c := range s.Counts {
		n += c
	}
	return n
}

type rawPlan struct {
	Errored         bool `json:"errored"`
	ResourceChanges []struct {
		Address      string    `json:"address"`
		Type         string    `json:"type"`
		Mode         string    `json:"mode"`
		ActionReason string    `json:"action_reason"`
		Change       rawChange `json:"change"`
	} `json:"resource_changes"`
	ResourceDrift []struct {
		Address string    `json:"address"`
		Type    string    `json:"type"`
		Change  rawChange `json:"change"`
	} `json:"resource_drift"`
}

type rawChange struct {
	Actions         []string            `json:"actions"`
	Before          any                 `json:"before"`
	After           any                 `json:"after"`
	AfterUnknown    any                 `json:"after_unknown"`
	BeforeSensitive any                 `json:"before_sensitive"`
	AfterSensitive  any                 `json:"after_sensitive"`
	ReplacePaths    [][]json.RawMessage `json:"replace_paths"`
}

// statefulTypes are resource types where delete/replace can lose data.
var statefulHints = []string{
	"db_", "_db", "database", "sql", "rds", "aurora", "redis", "elasticache",
	"bucket", "storage", "volume", "disk", "efs", "fsx", "queue", "sqs",
	"kafka", "msk", "kms", "key_vault", "secret", "cluster", "node_pool",
	"zone", "namespace", "persistent", "snapshot", "backup",
}

func isStateful(resourceType string) bool {
	t := strings.ToLower(resourceType)
	return slices.ContainsFunc(statefulHints, func(hint string) bool {
		return strings.Contains(t, hint)
	})
}

func looksProd(s string) bool {
	// Token match, so "delivery" or "olive" do not read as production.
	tokens := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	return slices.ContainsFunc(tokens, func(tok string) bool {
		return tok == "prod" || tok == "production" || tok == "live"
	})
}

func actionName(actions []string) string {
	joined := strings.Join(actions, ",")
	switch joined {
	case "create":
		return "create"
	case "update":
		return "update"
	case "delete":
		return "delete"
	case "delete,create", "create,delete":
		return "replace"
	case "read":
		return "read"
	case "forget":
		return "forget"
	case "no-op":
		return "no-op"
	default:
		return joined
	}
}

var reasonText = map[string]string{
	"replace_because_cannot_update":     "attribute cannot be updated in place; replacement required",
	"replace_because_tainted":           "resource is tainted; replacement required",
	"replace_by_request":                "replacement was explicitly requested with -replace",
	"replace_by_triggers":               "a replace_triggered_by dependency changed",
	"delete_because_no_resource_config": "resource block removed from configuration; verify moved block if renamed",
	"delete_because_wrong_repetition":   "the count/for_each key for this instance no longer exists",
	"delete_because_count_index":        "count was reduced below this instance index",
	"delete_because_each_key":           "this for_each key was removed",
	"delete_because_no_module":          "the module containing this resource was removed",
	"read_because_config_unknown":       "data source read deferred to apply",
	"read_because_dependency_pending":   "data source depends on a resource that is changing",
}

// Summarize parses plan JSON with default heuristics only.
func Summarize(data []byte, env string) (Summary, error) {
	return SummarizeWithPolicy(data, env, policy.Policy{})
}

// SummarizeWithPolicy parses plan JSON and applies policy rules on top
// of the default heuristics. env is the environment name (may be
// empty); a prod-like env, address or policy prod pattern escalates
// deletes/replacements to HIGH risk, as does a protected type/address.
func SummarizeWithPolicy(data []byte, env string, pol policy.Policy) (Summary, error) {
	var raw rawPlan
	if err := json.Unmarshal(data, &raw); err != nil {
		return Summary{}, fmt.Errorf("could not parse plan JSON: %w", err)
	}
	if raw.Errored {
		return Summary{}, fmt.Errorf("this plan errored part-way and must not be applied")
	}

	sum := Summary{Risk: Low, Counts: map[string]int{}}
	prodEnv := looksProd(env)

	for _, rc := range raw.ResourceChanges {
		action := actionName(rc.Change.Actions)
		if action == "no-op" {
			sum.Unchanged++
			continue
		}
		sum.Counts[action]++

		ch := Change{Address: rc.Address, Action: action, Risk: Low,
			Attributes: diffAttributes(rc.Change)}
		for _, path := range rc.Change.ReplacePaths {
			parts := make([]string, 0, len(path))
			for _, step := range path {
				parts = append(parts, strings.Trim(string(step), `"`))
			}
			ch.ReplacePaths = append(ch.ReplacePaths, strings.Join(parts, "."))
		}
		if len(ch.ReplacePaths) > 0 {
			ch.Reasons = append(ch.Reasons,
				"forced by attribute(s): "+strings.Join(ch.ReplacePaths, ", "))
		}
		if text, ok := reasonText[rc.ActionReason]; ok {
			ch.Reasons = append(ch.Reasons, text)
		}

		switch action {
		case "delete", "replace":
			ch.Risk = Medium
			if pol.IsProtected(rc.Type, rc.Address) {
				ch.Risk = High
				ch.Reasons = append(ch.Reasons,
					"protected by policy (.tofuflow.yaml)")
			}
			if isStateful(rc.Type) {
				ch.Risk = High
				ch.Reasons = append(ch.Reasons,
					"stateful resource; "+action+" risks data loss and downtime")
			}
			if prodEnv || looksProd(rc.Address) || pol.MatchesProd(env, rc.Address) {
				ch.Risk = High
				ch.Reasons = append(ch.Reasons, "production environment")
			}
		case "update":
			ch.Risk = Medium
		}
		sum.Changes = append(sum.Changes, ch)
	}

	if sum.Destroys() > pol.MaxDestroyLimit() {
		// Many destroys at once deserve a second pair of eyes even when
		// each one looks harmless on its own.
		for i := range sum.Changes {
			if sum.Changes[i].Action == "delete" || sum.Changes[i].Action == "replace" {
				sum.Changes[i].Risk = High
				sum.Changes[i].Reasons = append(sum.Changes[i].Reasons,
					"part of a large destroy/replace batch")
			}
		}
		if pol.MaxDestroys != nil {
			sum.PolicyViolations = append(sum.PolicyViolations, fmt.Sprintf(
				"destroy/replace count %d exceeds policy max_destroys %d",
				sum.Destroys(), *pol.MaxDestroys))
		}
	}

	slices.SortStableFunc(sum.Changes, func(a, b Change) int {
		if d := cmp.Compare(Rank(b.Risk), Rank(a.Risk)); d != 0 {
			return d
		}
		return cmp.Compare(a.Address, b.Address)
	})
	for _, ch := range sum.Changes {
		if Rank(ch.Risk) > Rank(sum.Risk) {
			sum.Risk = ch.Risk
		}
	}
	for _, rd := range raw.ResourceDrift {
		if actionName(rd.Change.Actions) == "no-op" {
			continue
		}
		sum.Drift = append(sum.Drift, Change{
			Address: rd.Address, Action: "drifted", Risk: Medium,
			Attributes: diffAttributes(rd.Change),
			Reasons:    []string{"modified outside OpenTofu/Terraform since last apply"},
		})
	}
	sum.Headline = headline(sum)
	return sum, nil
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// headline summarises plan impact in one line for summaries and PRs.
func headline(s Summary) string {
	if s.Total() == 0 {
		return "No changes. Infrastructure matches configuration."
	}
	var parts []string
	for _, item := range []struct{ action, noun string }{
		{"replace", "replacement"},
		{"delete", "deletion"},
		{"update", "in-place update"},
		{"create", "creation"},
		{"forget", "state removal"},
	} {
		if n := s.Counts[item.action]; n > 0 {
			parts = append(parts, plural(n, item.noun))
		}
	}
	text := strings.Join(parts, ", ") + "."
	if s.Unchanged > 0 {
		text += fmt.Sprintf(" %s unchanged.", plural(s.Unchanged, "resource"))
	}
	if len(s.Drift) > 0 {
		text += fmt.Sprintf(" Drift detected on %s.", plural(len(s.Drift), "resource"))
	}
	return text
}

var noiseKeys = map[string]bool{"id": true, "arn": true, "self_link": true}

// diffAttributes flattens before/after into readable attribute changes.
// Sensitive values are masked; unknown values say so.
func diffAttributes(c rawChange) []AttrChange {
	var out []AttrChange
	var walk func(path string, before, after, unknown, beforeSensitive, afterSensitive any, depth int)
	walk = func(path string, before, after, unknown, beforeSensitive, afterSensitive any, depth int) {
		if len(out) >= 12 {
			return
		}
		bMap, bOK := before.(map[string]any)
		aMap, aOK := after.(map[string]any)
		if depth < 3 && (bOK || aOK) && path != "" || depth == 0 && (bOK || aOK) {
			keys := maps.Clone(bMap)
			if keys == nil {
				keys = map[string]any{}
			}
			maps.Copy(keys, aMap)
			for _, k := range slices.Sorted(maps.Keys(keys)) {
				if len(out) >= 12 {
					return
				}
				if depth == 0 && noiseKeys[k] {
					continue
				}
				child := k
				if path != "" {
					child = path + "." + k
				}
				walk(child, bMap[k], aMap[k], childOf(unknown, k), childOf(beforeSensitive, k), childOf(afterSensitive, k), depth+1)
			}
			return
		}
		isUnknown := unknown == true
		if !isUnknown && reflect.DeepEqual(before, after) {
			return
		}
		// Sensitive on either side masks both: a removed sensitive
		// attribute must not leak its before value.
		isSensitive := beforeSensitive == true || afterSensitive == true
		ac := AttrChange{Path: path, Sensitive: isSensitive}
		ac.Before = formatValue(before, isSensitive)
		if isUnknown {
			ac.After = "(known after apply)"
		} else {
			ac.After = formatValue(after, isSensitive)
		}
		out = append(out, ac)
	}
	walk("", c.Before, c.After, c.AfterUnknown, c.BeforeSensitive, c.AfterSensitive, 0)
	return out
}

func childOf(v any, key string) any {
	if m, ok := v.(map[string]any); ok {
		return m[key]
	}
	if v == true {
		return true
	}
	return nil
}

func formatValue(v any, sensitive bool) string {
	if sensitive {
		return "(sensitive)"
	}
	switch t := v.(type) {
	case nil:
		return "(none)"
	case string:
		if r := []rune(t); len(r) > 48 {
			return fmt.Sprintf("%q…", string(r[:45]))
		}
		return fmt.Sprintf("%q", t)
	case []any:
		return fmt.Sprintf("[%d items]", len(t))
	case map[string]any:
		return fmt.Sprintf("{%d keys}", len(t))
	default:
		return fmt.Sprintf("%v", t)
	}
}
