package flow

import (
	"fmt"
	"strings"

	"github.com/Satya-jit/tofu-flow/internal/plan"
)

// Markdown renders the plan summary for PR comments and CI step
// summaries: headline, risk, counts, grouped changes with attribute
// tables, drift and policy violations. Sensitive values are already
// masked by the plan package.
func Markdown(s plan.Summary, env, bin string) string {
	if bin == "" {
		bin = "tofu"
	}
	var b strings.Builder
	tool := "OpenTofu"
	if bin == "terraform" {
		tool = "Terraform"
	}
	fmt.Fprintf(&b, "## %s plan summary\n\n", tool)
	fmt.Fprintf(&b, "%s\n\n", s.Headline)
	fmt.Fprintf(&b, "**Risk: %s**", s.Risk)
	if env != "" {
		fmt.Fprintf(&b, " · Environment: `%s`", escapeMD(env))
	}
	b.WriteString("\n\n")

	b.WriteString("| Create | Update | Replace | Delete | Unchanged |\n")
	b.WriteString("| ---: | ---: | ---: | ---: | ---: |\n")
	fmt.Fprintf(&b, "| %d | %d | %d | %d | %d |\n\n",
		s.Counts["create"], s.Counts["update"], s.Counts["replace"],
		s.Counts["delete"], s.Unchanged)

	if len(s.PolicyViolations) > 0 {
		b.WriteString("### Policy violations\n\n")
		for _, v := range s.PolicyViolations {
			fmt.Fprintf(&b, "- %s\n", escapeMD(v))
		}
		b.WriteString("\n")
	}

	groups := []struct {
		title   string
		actions []string
		open    bool
	}{
		{"Destroy", []string{"delete"}, true},
		{"Replace", []string{"replace"}, true},
		{"Update in place", []string{"update"}, false},
		{"Create", []string{"create"}, false},
		{"Other", []string{"forget", "read"}, false},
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
		open := ""
		if g.open {
			open = " open"
		}
		fmt.Fprintf(&b, "<details%s>\n<summary><strong>%s</strong> (%d)</summary>\n\n",
			open, g.title, len(changes))
		for _, ch := range changes {
			writeChangeMD(&b, ch)
		}
		b.WriteString("</details>\n\n")
	}

	if len(s.Drift) > 0 {
		fmt.Fprintf(&b, "<details>\n<summary><strong>Drift (modified outside OpenTofu/Terraform)</strong> (%d)</summary>\n\n",
			len(s.Drift))
		for _, ch := range s.Drift {
			writeChangeMD(&b, ch)
		}
		b.WriteString("</details>\n\n")
	}

	if s.Total() > 0 {
		fmt.Fprintf(&b, "Apply the saved plan:\n\n```sh\n%s apply .tofuflow/tfplan\n```\n", bin)
	}
	return b.String()
}

func writeChangeMD(b *strings.Builder, ch plan.Change) {
	fmt.Fprintf(b, "#### [%s] `%s` — %s\n\n", ch.Risk, escapeMD(ch.Address), ch.Action)
	if len(ch.Attributes) > 0 {
		b.WriteString("| Attribute | Before | After |\n| --- | --- | --- |\n")
		for _, attr := range ch.Attributes {
			fmt.Fprintf(b, "| `%s` | %s | %s |\n",
				escapeMD(attr.Path), escapeMD(attr.Before), escapeMD(attr.After))
		}
		b.WriteString("\n")
	}
	for _, r := range ch.Reasons {
		fmt.Fprintf(b, "- %s\n", escapeMD(r))
	}
	if len(ch.Reasons) > 0 {
		b.WriteString("\n")
	}
}

// escapeMD makes a value safe inside markdown tables and code spans.
func escapeMD(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "`", "\\`")
	return s
}
