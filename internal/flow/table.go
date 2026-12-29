package flow

import (
	"fmt"
	"io"
	"strings"

	"github.com/Satya-jit/tofu-flow/internal/plan"
)

// writef is the renderers' best-effort output helper: terminal and
// buffer writes cannot fail the run; persisted artifacts are written
// and error-checked separately in writeSummaries.
func writef(out io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(out, format, args...)
}

// actionStyle maps an action to its symbol and colour, matching the
// symbols OpenTofu/Terraform use in native plan output.
func actionStyle(c palette, action string) (symbol, label string) {
	switch action {
	case "create":
		return c.green("+"), c.green("create")
	case "update":
		return c.yellow("~"), c.yellow("update")
	case "delete":
		return c.red("-"), c.red("delete")
	case "replace":
		return c.red("-") + "/" + c.green("+"), c.red("replace")
	case "forget":
		return c.dim("x"), c.dim("forget")
	case "read":
		return c.cyan("o"), c.cyan("read")
	default:
		return "?", action
	}
}

// visibleLen counts runes, ignoring ANSI escape sequences.
func visibleLen(s string) int {
	n, inEsc := 0, false
	for _, r := range s {
		switch {
		case r == '\x1b':
			inEsc = true
		case inEsc:
			if r == 'm' {
				inEsc = false
			}
		default:
			n++
		}
	}
	return n
}

func pad(s string, width int) string {
	if d := width - visibleLen(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// wrapText wraps plain text to width, hard-splitting long tokens such as
// resource addresses.
func wrapText(s string, width int) []string {
	width = max(width, 8)
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		line := ""
		flush := func() {
			if line != "" {
				lines = append(lines, line)
				line = ""
			}
		}
		for _, w := range words {
			for len([]rune(w)) > width {
				flush()
				r := []rune(w)
				lines = append(lines, string(r[:width]))
				w = string(r[width:])
			}
			if line == "" {
				line = w
			} else if len([]rune(line))+1+len([]rune(w)) <= width {
				line += " " + w
			} else {
				flush()
				line = w
			}
		}
		flush()
	}
	return lines
}

// renderTable draws one group's changes as a bordered, colour-coded table.
func renderTable(out io.Writer, c palette, changes []plan.Change) {
	const (
		riskW     = 6
		actionW   = 12
		resourceW = 34
		changesW  = 46
	)
	border := func(left, mid, right string) string {
		seg := func(w int) string { return strings.Repeat("─", w+2) }
		return c.dim(left + seg(riskW) + mid + seg(actionW) + mid +
			seg(resourceW) + mid + seg(changesW) + right)
	}
	row := func(risk, action, resource, changes string) {
		writef(out, "%s %s %s %s %s %s %s %s %s\n",
			c.dim("│"), pad(risk, riskW), c.dim("│"), pad(action, actionW),
			c.dim("│"), pad(resource, resourceW), c.dim("│"),
			pad(changes, changesW), c.dim("│"))
	}

	writef(out, "%s\n", border("┌", "┬", "┐"))
	row(c.cyan("RISK"), c.cyan("ACTION"), c.cyan("RESOURCE"), c.cyan("KEY CHANGES"))
	writef(out, "%s\n", border("├", "┼", "┤"))

	for i, ch := range changes {
		if i > 0 {
			writef(out, "%s\n", border("├", "┼", "┤"))
		}
		symbol, label := actionStyle(c, ch.Action)
		actionCell := symbol + " " + label

		var changeLines []string
		for _, attr := range ch.Attributes {
			changeLines = append(changeLines,
				fmt.Sprintf("%s: %s -> %s", attr.Path, attr.Before, attr.After))
		}
		if len(changeLines) == 0 {
			changeLines = append(changeLines, "(no attribute changes)")
		}
		var wrapped []string
		for _, l := range changeLines {
			wrapped = append(wrapped, wrapText(l, changesW)...)
		}
		for _, r := range ch.Reasons {
			for j, l := range wrapText(r, changesW-8) {
				if j == 0 {
					wrapped = append(wrapped, c.dim("reason: "+l))
				} else {
					wrapped = append(wrapped, c.dim("        "+l))
				}
			}
		}
		resourceLines := wrapText(ch.Address, resourceW)
		height := max(len(wrapped), len(resourceLines))
		for j := 0; j < height; j++ {
			risk, action, resource, change := "", "", "", ""
			if j == 0 {
				risk = c.risk(ch.Risk)
				action = actionCell
			}
			if j < len(resourceLines) {
				resource = c.bold(resourceLines[j])
			}
			if j < len(wrapped) {
				change = wrapped[j]
			}
			row(risk, action, resource, change)
		}
	}
	writef(out, "%s\n", border("└", "┴", "┘"))
}
