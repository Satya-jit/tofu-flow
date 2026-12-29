package flow

import (
	"slices"

	"github.com/Satya-jit/tofu-flow/internal/plan"
)

// changeGroup is one presentation section: a title, the plan actions
// it contains, and whether markdown renders it expanded by default.
// Destroy and Replace are separate groups, riskiest first, so a pure
// delete can never hide between replacements.
type changeGroup struct {
	title         string
	actions       []string
	openByDefault bool
}

// changeGroups is the single grouping definition shared by the
// terminal table renderer and the markdown renderer.
var changeGroups = []changeGroup{
	{"Destroy", []string{"delete"}, true},
	{"Replace", []string{"replace"}, true},
	{"Update in place", []string{"update"}, false},
	{"Create", []string{"create"}, false},
	{"Other", []string{"forget", "read"}, false},
}

// groupedChange pairs a group definition with its non-empty changes.
type groupedChange struct {
	group   changeGroup
	changes []plan.Change
}

// groupChanges buckets summary changes by changeGroups, preserving
// the risk-ranked order inside each group and skipping empty groups.
func groupChanges(s plan.Summary) []groupedChange {
	var out []groupedChange
	for _, g := range changeGroups {
		var changes []plan.Change
		for _, ch := range s.Changes {
			if slices.Contains(g.actions, ch.Action) {
				changes = append(changes, ch)
			}
		}
		if len(changes) > 0 {
			out = append(out, groupedChange{group: g, changes: changes})
		}
	}
	return out
}
