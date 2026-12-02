package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// VerifyLinters is the registry-to-lint-config sync check. enabled is the
// adapter's extraction of the linters the repository's lint config enforces
// with zero tolerance (here: linters.enable of .golangci.yml, plus the
// always-on typecheck). The rules:
//
//  1. No two trusses, in any mode, make the same claim. A finding has one
//     owner; overlap is settled by claiming rules, not by sharing a linter.
//  2. A block truss's linters must all be enabled — otherwise the registry
//     claims enforcement that does not exist.
//  3. Every enabled linter must be claimed by a block truss — otherwise
//     the config enforces a rule the registry does not govern.
//  4. Only block trusses may claim an enabled linter. The lint config has
//     no baseline, so an enabled linter is zero tolerance for every one of
//     its rules; observe and ratchet trusses run from the gate instead.
func VerifyLinters(reg *Registry, enabled []string) []error {
	on := make(map[string]bool, len(enabled))
	for _, l := range enabled {
		on[l] = true
	}
	owners := make(map[Claim]Code)
	blocked := make(map[string]bool)
	var errs []error
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		if p.Control.Tool != ToolGolangciLint {
			continue
		}
		for _, raw := range p.Control.Linters {
			claim, err := ParseClaim(raw)
			if err != nil {
				errs = append(errs, fmt.Errorf("truss %s: %w", p.ID, err))
				continue
			}
			if owner, dup := owners[claim]; dup {
				errs = append(errs, fmt.Errorf("claim %s made by %s and %s", raw, owner, p.ID))
				continue
			}
			owners[claim] = p.ID
			switch {
			case p.Mode == ModeBlock && !on[claim.Linter]:
				errs = append(errs, fmt.Errorf("truss %s: linter %s is not enabled; wire it or demote the truss", p.ID, claim.Linter))
			case p.Mode == ModeBlock:
				blocked[claim.Linter] = true
			case on[claim.Linter]:
				errs = append(errs, fmt.Errorf("truss %s: %s mode claims enabled linter %s; promote the truss or run the linter from the gate only", p.ID, p.Mode, claim.Linter))
			}
		}
	}
	unclaimed := make([]string, 0, len(enabled))
	for _, l := range enabled {
		if !blocked[l] {
			unclaimed = append(unclaimed, l)
		}
	}
	if len(unclaimed) > 0 {
		sort.Strings(unclaimed)
		errs = append(errs, fmt.Errorf("enabled linters claimed by no block truss: %v", unclaimed))
	}
	return errs
}

// VerifyRatchets checks that every ratchet-mode truss's baseline file
// exists. exists receives the registry's baseline path verbatim; the adapter
// resolves it against its own repository root. A ratchet without its
// baseline file is an unenforced count, not a control.
func VerifyRatchets(reg *Registry, exists func(path string) bool) []error {
	var errs []error
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		if p.Mode == ModeRatchet && !exists(p.Baseline) {
			errs = append(errs, fmt.Errorf("truss %s: baseline %s is missing", p.ID, p.Baseline))
		}
	}
	return errs
}

const repoRoot = "../.."

// golangciConfig extracts the parts of .golangci.yml the registry binds to.
type golangciConfig struct {
	Linters struct {
		Enable   []string `yaml:"enable"`
		Settings struct {
			Depguard struct {
				Rules map[string]yaml.Node `yaml:"rules"`
			} `yaml:"depguard"`
		} `yaml:"settings"`
	} `yaml:"linters"`
}

func loadLintConfig(t *testing.T) golangciConfig {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, ".golangci.yml"))
	require.NoError(t, err)
	var cfg golangciConfig
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	require.NotEmpty(t, cfg.Linters.Enable, ".golangci.yml must declare enabled linters")
	return cfg
}

func loadBindingRegistry(t *testing.T) *Registry {
	t.Helper()
	reg, err := LoadRegistry(filepath.Join(repoRoot, "truss", "registry.yml"))
	require.NoError(t, err)
	return reg
}
func TestRepositoryRegistryBindings(t *testing.T) {
	reg := loadBindingRegistry(t)
	cfg := loadLintConfig(t)

	enabled := append([]string{"typecheck"}, cfg.Linters.Enable...)
	errs := VerifyLinters(reg, enabled)
	require.Empty(t, errs, "registry and .golangci.yml are out of sync")

	errs = VerifyRatchets(reg, func(path string) bool {
		_, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(path)))
		return err == nil
	})
	require.Empty(t, errs, "ratchet baselines are missing")
}

// A depguard rule claim names a list in the lint config. Without the list
// the claim owns findings that can never be produced.
func TestDepguardClaimsNameConfiguredLists(t *testing.T) {
	reg := loadBindingRegistry(t)
	rules := loadLintConfig(t).Linters.Settings.Depguard.Rules
	for _, p := range reg.Trusses {
		for _, raw := range p.Control.Linters {
			claim, err := ParseClaim(raw)
			require.NoError(t, err)
			if claim.Linter == "depguard" && claim.Rule != "" {
				require.Containsf(t, rules, claim.Rule, "%s claims depguard list %q, which .golangci.yml does not define", p.ID, claim.Rule)
			}
		}
	}
}
