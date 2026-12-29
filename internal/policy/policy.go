// Package policy loads the optional .tofuflow.yaml policy file: risk
// gate threshold, destroy limits, protected resources and production
// patterns. The parser intentionally supports a small YAML subset
// (scalar keys, inline lists, dash lists, comments, quoted strings)
// so tofuflow keeps zero runtime dependencies.
package policy

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// maxPolicyBytes bounds policy file size; a policy is a handful of
// lines, anything larger is a mistake or abuse.
const maxPolicyBytes = 64 * 1024

// FileName is the policy file looked up in the working directory.
const FileName = ".tofuflow.yaml"

// DefaultMaxDestroys is the destroy/replace batch size that escalates
// to HIGH risk when the policy does not set max_destroys.
const DefaultMaxDestroys = 5

// Policy is the parsed .tofuflow.yaml rule set. The zero value is a
// valid policy: default heuristics only, no gate, no violations.
type Policy struct {
	// FailOn is the risk threshold (LOW, MEDIUM or HIGH) at or above
	// which the risk gate fails. Empty means no gate from policy.
	FailOn string
	// MaxDestroys limits delete+replace count. Nil means unset:
	// DefaultMaxDestroys applies to risk escalation, but exceeding it
	// is only a policy violation when set explicitly.
	MaxDestroys *int
	// ProtectedTypes are resource types whose delete/replace is HIGH.
	ProtectedTypes []string
	// ProtectedAddresses are address globs (path.Match syntax) whose
	// delete/replace is HIGH.
	ProtectedAddresses []string
	// ProdPatterns are case-insensitive substrings matched against the
	// environment name and resource addresses; a match escalates
	// delete/replace to HIGH.
	ProdPatterns []string
}

// MaxDestroyLimit returns the effective destroy/replace threshold.
func (p Policy) MaxDestroyLimit() int {
	if p.MaxDestroys != nil {
		return *p.MaxDestroys
	}
	return DefaultMaxDestroys
}

// IsProtected reports whether a delete/replace of this resource is
// protected by type or address glob.
func (p Policy) IsProtected(resourceType, address string) bool {
	for _, t := range p.ProtectedTypes {
		if strings.EqualFold(t, resourceType) {
			return true
		}
	}
	for _, pattern := range p.ProtectedAddresses {
		if ok, err := path.Match(pattern, address); err == nil && ok {
			return true
		}
	}
	return false
}

// MatchesProd reports whether env or address matches a prod pattern.
func (p Policy) MatchesProd(env, address string) bool {
	env = strings.ToLower(env)
	address = strings.ToLower(address)
	for _, pattern := range p.ProdPatterns {
		pattern = strings.ToLower(pattern)
		if pattern != "" && (strings.Contains(env, pattern) || strings.Contains(address, pattern)) {
			return true
		}
	}
	return false
}

// Load reads <dir>/.tofuflow.yaml. A missing file is not an error:
// it returns the zero policy and found=false.
func Load(dir string) (Policy, bool, error) {
	return LoadFile(filepath.Join(dir, FileName))
}

// LoadFile reads a policy file at an explicit path. A missing file
// returns found=false and no error; callers that require the file
// (an explicit --policy flag) check found themselves.
func LoadFile(filePath string) (Policy, bool, error) {
	// Single open + bounded read: no stat/read race, and an oversized
	// or growing file cannot exhaust memory.
	f, err := os.Open(filePath) //nolint:gosec // path is operator-supplied configuration
	if errors.Is(err, fs.ErrNotExist) {
		return Policy{}, false, nil
	}
	if err != nil {
		return Policy{}, false, fmt.Errorf("could not read policy file %s: %w", filePath, err)
	}
	defer f.Close() //nolint:errcheck // read-only handle; close error is not actionable
	data, err := io.ReadAll(io.LimitReader(f, maxPolicyBytes+1))
	if err != nil {
		return Policy{}, true, fmt.Errorf("could not read policy file %s: %w", filePath, err)
	}
	if len(data) > maxPolicyBytes {
		return Policy{}, true, fmt.Errorf("invalid policy file %s: file exceeds %d bytes", filePath, maxPolicyBytes)
	}
	p, err := Parse(data)
	if err != nil {
		return Policy{}, true, fmt.Errorf("invalid policy file %s: %w", filePath, err)
	}
	return p, true, nil
}

var listKeys = map[string]bool{
	"protected_types":     true,
	"protected_addresses": true,
	"prod_patterns":       true,
}

// Parse parses the YAML subset described in the package comment.
// Unknown keys and invalid values are errors, with line numbers.
func Parse(data []byte) (Policy, error) {
	var p Policy
	seen := map[string]bool{}
	currentList := ""

	if len(data) > maxPolicyBytes {
		return Policy{}, fmt.Errorf("policy exceeds %d bytes", maxPolicyBytes)
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 10000 {
		return Policy{}, fmt.Errorf("policy exceeds 10000 lines")
	}
	for i, raw := range lines {
		lineNo := i + 1
		line := strings.TrimRight(stripComment(raw), " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			if currentList == "" {
				return Policy{}, fmt.Errorf("line %d: list item without a preceding list key", lineNo)
			}
			item := unquote(strings.TrimSpace(strings.TrimPrefix(trimmed, "-")))
			if item == "" {
				return Policy{}, fmt.Errorf("line %d: empty list item", lineNo)
			}
			if err := p.appendList(currentList, item, lineNo); err != nil {
				return Policy{}, err
			}
			continue
		}

		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			return Policy{}, fmt.Errorf("line %d: expected \"key: value\", got %q", lineNo, trimmed)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		currentList = ""

		switch {
		case key == "fail_on" || key == "max_destroys" || listKeys[key]:
		default:
			return Policy{}, fmt.Errorf("line %d: unknown key %q (supported: fail_on, max_destroys, protected_types, protected_addresses, prod_patterns)", lineNo, key)
		}
		if seen[key] {
			return Policy{}, fmt.Errorf("line %d: duplicate key %q", lineNo, key)
		}
		seen[key] = true

		switch key {
		case "fail_on":
			v := strings.ToUpper(unquote(value))
			if v != "LOW" && v != "MEDIUM" && v != "HIGH" {
				return Policy{}, fmt.Errorf("line %d: fail_on must be LOW, MEDIUM or HIGH, got %q", lineNo, value)
			}
			p.FailOn = v
		case "max_destroys":
			n, err := strconv.Atoi(unquote(value))
			if err != nil || n < 0 {
				return Policy{}, fmt.Errorf("line %d: max_destroys must be a non-negative integer, got %q", lineNo, value)
			}
			p.MaxDestroys = &n
		default: // list keys
			if value == "" {
				currentList = key // dash list follows
				continue
			}
			items, err := parseInlineList(value, lineNo)
			if err != nil {
				return Policy{}, err
			}
			for _, item := range items {
				if err := p.appendList(key, item, lineNo); err != nil {
					return Policy{}, err
				}
			}
		}
	}
	return p, nil
}

func (p *Policy) appendList(key, item string, lineNo int) error {
	if key == "protected_addresses" {
		if _, err := path.Match(item, ""); err != nil {
			return fmt.Errorf("line %d: invalid protected_addresses glob %q: %w", lineNo, item, err)
		}
	}
	switch key {
	case "protected_types":
		p.ProtectedTypes = append(p.ProtectedTypes, item)
	case "protected_addresses":
		p.ProtectedAddresses = append(p.ProtectedAddresses, item)
	case "prod_patterns":
		p.ProdPatterns = append(p.ProdPatterns, item)
	}
	return nil
}

func parseInlineList(value string, lineNo int) ([]string, error) {
	if !strings.HasPrefix(value, "[") || !strings.HasSuffix(value, "]") {
		return nil, fmt.Errorf("line %d: expected inline list [a, b] or a dash list", lineNo)
	}
	inner := strings.TrimSpace(value[1 : len(value)-1])
	if inner == "" {
		return nil, nil
	}
	var items []string
	var cur strings.Builder
	var quote rune
	for _, r := range inner {
		switch {
		case quote != 0:
			cur.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
			cur.WriteRune(r)
		case r == ',':
			items = append(items, unquote(strings.TrimSpace(cur.String())))
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("line %d: unterminated quoted string in list", lineNo)
	}
	items = append(items, unquote(strings.TrimSpace(cur.String())))
	for _, item := range items {
		if item == "" {
			return nil, fmt.Errorf("line %d: empty item in inline list", lineNo)
		}
	}
	return items, nil
}

// stripComment removes a trailing # comment, honouring quotes. A #
// only starts a comment at line start or after whitespace, so values
// like "a#b" survive.
func stripComment(line string) string {
	var quote rune
	for i, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			return line[:i]
		}
	}
	return line
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if v, err := strconv.Unquote(s); err == nil {
			return v
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}
