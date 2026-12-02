package engine

import (
	"fmt"
	"sort"
	"strings"
)

// Claim is one truss's ownership of lint findings: a whole linter, or one
// rule of a linter. Trusses are rules, and one linter often carries several
// unrelated rules (gosec rule IDs, depguard lists, forbidigo patterns), so
// ownership has to be expressible below the linter.
//
// A rule claim owns the findings of its linter whose text names the rule as
// a delimited token: "gosec:G104" owns "G104: Errors unhandled", and
// "depguard:go.architecture.layered-imports" owns "import 'x' is not allowed from list
// 'go.architecture.layered-imports'". For configurable linters the convention is to name the list
// or message after the truss code.
type Claim struct {
	Linter string
	Rule   string // empty for a whole-linter claim
}

// ParseClaim parses registry syntax: "linter" or "linter:rule".
func ParseClaim(raw string) (Claim, error) {
	linter, rule, hasRule := strings.Cut(raw, ":")
	if linter == "" || strings.ContainsAny(raw, " \t") || (hasRule && rule == "") {
		return Claim{}, fmt.Errorf("claim %q is not \"linter\" or \"linter:rule\"", raw)
	}
	return Claim{Linter: linter, Rule: rule}, nil
}

// Claims attributes lint findings to the trusses that own them.
type Claims struct {
	whole map[string]Code            // linter → truss
	rules map[string]map[string]Code // linter → rule → truss
}

// NewClaims indexes every lint claim in the registry, whatever the truss's
// mode: a finding is governed when any truss owns it, and it is live when
// that truss runs. Conflicting claims are VerifyLinters' concern; here the
// first claim in registry order wins.
func NewClaims(reg *Registry) Claims {
	c := Claims{whole: map[string]Code{}, rules: map[string]map[string]Code{}}
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		if p.Control.Tool != ToolGolangciLint {
			continue
		}
		for _, raw := range p.Control.Linters {
			claim, err := ParseClaim(raw)
			if err != nil {
				continue
			}
			if claim.Rule == "" {
				if _, taken := c.whole[claim.Linter]; !taken {
					c.whole[claim.Linter] = p.ID
				}
				continue
			}
			if c.rules[claim.Linter] == nil {
				c.rules[claim.Linter] = map[string]Code{}
			}
			if _, taken := c.rules[claim.Linter][claim.Rule]; !taken {
				c.rules[claim.Linter][claim.Rule] = p.ID
			}
		}
	}
	return c
}

// Attribute returns the truss that owns a finding from linter with the
// given text. A rule claim wins over a whole-linter claim. ok is false when
// no truss governs the finding; a worker must treat that as a failed run,
// never as a clean one.
func (c Claims) Attribute(linter, text string) (trussID Code, ok bool) {
	rules := c.rules[linter]
	names := make([]string, 0, len(rules))
	for rule := range rules {
		names = append(names, rule)
	}
	sort.Slice(names, func(i, j int) bool {
		return len(names[i]) > len(names[j]) || (len(names[i]) == len(names[j]) && names[i] < names[j])
	})
	for _, rule := range names {
		if containsToken(text, rule) {
			return rules[rule], true
		}
	}
	id, ok := c.whole[linter]
	return id, ok
}

// LintersFor returns the sorted linters the given trusses need to run.
func LintersFor(reg *Registry, trussIDs []Code) []string {
	want := make(map[Code]bool, len(trussIDs))
	for _, id := range trussIDs {
		want[id] = true
	}
	seen := map[string]bool{}
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		if !want[p.ID] || p.Control.Tool != ToolGolangciLint {
			continue
		}
		for _, raw := range p.Control.Linters {
			if claim, err := ParseClaim(raw); err == nil {
				seen[claim.Linter] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for l := range seen {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// containsToken reports whether text contains token bounded by characters
// that cannot extend it, so "G104" does not match "G1040" and "go.architecture.layered-imports"
// does not match "go.architecture.package-cohesion".
func containsToken(text, token string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], token)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(token)
		if (start == 0 || !tokenByte(text[start-1])) && (end == len(text) || !tokenByte(text[end])) {
			return true
		}
		from = start + 1
	}
}

func tokenByte(b byte) bool {
	return b == '-' || b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
