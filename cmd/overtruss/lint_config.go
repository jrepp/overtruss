package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/jrepp/overtruss/internal/engine"
)

type lintSelection struct {
	active     []engine.Code
	missing    []engine.TrussOutcome
	configArgs []string
}

// selectLintControls checks project-defined lists before running depguard.
// With no configured lists, depguard can run its defaults, which cannot
// provide evidence for a truss that claims a named list.
func (b bindings) selectLintControls(ctx context.Context, ids []engine.Code) lintSelection {
	var selected lintSelection
	load := sync.OnceValues(func() (map[string]any, error) {
		file, err := b.lintConfigPath(ctx)
		if err != nil {
			return nil, err
		}
		if file == "" {
			selected.configArgs = []string{"--no-config"}
			return map[string]any{}, nil
		}
		selected.configArgs = []string{"--config", file}
		return depguardRules(file)
	})
	for _, id := range ids {
		if detail := depguardNotRun(trussByID(b.reg, id).Control.Linters, load); detail != "" {
			selected.missing = append(selected.missing, engine.TrussOutcome{
				TrussCode: id, Status: engine.StatusNotRun, Detail: detail,
			})
			continue
		}
		selected.active = append(selected.active, id)
	}
	return selected
}

func depguardNotRun(claims []string, load func() (map[string]any, error)) string {
	for _, raw := range claims {
		claim, err := engine.ParseClaim(raw)
		if err != nil || claim.Linter != "depguard" || claim.Rule == "" {
			continue
		}
		rules, err := load()
		if err != nil {
			return fmt.Sprintf("cannot verify depguard rule %q: %v", claim.Rule, err)
		}
		if _, ok := rules[claim.Rule]; !ok {
			return fmt.Sprintf("depguard rule %q is missing from the module's golangci-lint configuration (linters.settings.depguard.rules)", claim.Rule)
		}
	}
	return ""
}

func (b bindings) lintConfigPath(ctx context.Context) (string, error) {
	tool, err := resolveLintCommand(ctx, b.environ)
	if err != nil {
		return "", fmt.Errorf("resolve golangci-lint configuration: %w", err)
	}
	cmd := tool.command(ctx, "config", "path", "--json")
	cmd.Dir, cmd.Env = b.root, b.environ
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve golangci-lint configuration: %w", err)
	}
	var result struct {
		Path         string `json:"path"`
		AbsolutePath string `json:"absolutePath"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("decode golangci-lint configuration path: %w", err)
	}
	if result.Path == "" {
		return "", nil
	}
	return result.AbsolutePath, nil
}

func depguardRules(file string) (map[string]any, error) {
	var cfg struct {
		Linters struct {
			Settings struct {
				Depguard struct {
					Rules map[string]any `yaml:"rules" toml:"rules"`
				} `yaml:"depguard" toml:"depguard"`
			} `yaml:"settings" toml:"settings"`
		} `yaml:"linters" toml:"linters"`
	}
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return nil, err
	}
	decode := yaml.Unmarshal
	if filepath.Ext(file) == ".toml" {
		decode = toml.Unmarshal
	}
	if err := decode(data, &cfg); err != nil {
		return nil, fmt.Errorf("decode %s: %w", file, err)
	}
	return cfg.Linters.Settings.Depguard.Rules, nil
}

func (b bindings) runLintWorker(ctx context.Context, spec engine.WorkerSpec, targets []string) ([]engine.TrussOutcome, error) {
	selected := b.selectLintControls(ctx, spec.Trusses)
	if len(selected.active) == 0 {
		return selected.missing, nil
	}
	spec.Trusses = selected.active
	issues, err := lintIssues(ctx, b.root, b.environ, engine.LintersFor(b.reg, spec.Trusses), targets, selected.configArgs...)
	if err != nil {
		return nil, err
	}
	outcomes, err := lintOutcomes(b, spec, issues)
	if err != nil {
		return nil, err
	}
	return append(outcomes, selected.missing...), nil
}
