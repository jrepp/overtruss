package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/jrepp/overtruss/internal/engine"
)

const (
	golangciLintBinary  = "golangci-lint"
	golangciLintModule  = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"
	golangciLintVersion = "v2.14.0"
	golangciLintTarget  = golangciLintModule + "@" + golangciLintVersion
)

// lintCommand describes how to invoke golangci-lint: either a resolved binary
// path (from PATH or the on-demand tool cache) or `go run <module>@<version>`.
type lintCommand struct {
	path   string
	prefix []string
}

func (c lintCommand) apply(cmd *exec.Cmd) {
	cmd.Path = c.path
	cmd.Err = nil
	if len(c.prefix) > 0 {
		args := make([]string, 0, 1+len(c.prefix)+len(cmd.Args)-1)
		args = append(args, c.path)
		args = append(args, c.prefix...)
		args = append(args, cmd.Args[1:]...)
		cmd.Args = args
	}
}

// resolveLintCommand locates golangci-lint on PATH, reuses or populates the
// on-demand binary cache under os.UserCacheDir, and falls back to `go run`
// (using Go's build cache) when the tool cache directory is unavailable.
func resolveLintCommand(ctx context.Context, environ []string) (lintCommand, error) {
	if path, ok := lookPathInEnv(golangciLintBinary, environ); ok {
		return lintCommand{path: path}, nil
	}
	cached, hasCache := lintCacheBinary(environ)
	if hasCache && isExecutableFile(cached) {
		return lintCommand{path: cached}, nil
	}
	goPath, ok := lookPathInEnv("go", environ)
	if !ok {
		return lintCommand{}, fmt.Errorf("%s is not on PATH and go is not available to install %s", golangciLintBinary, golangciLintTarget)
	}
	if !hasCache {
		return lintCommand{path: goPath, prefix: []string{"run", golangciLintTarget}}, nil
	}
	installed, err := installCachedLintBinary(ctx, goPath, environ, cached)
	if err != nil {
		return lintCommand{}, err
	}
	if installed {
		return lintCommand{path: cached}, nil
	}
	return lintCommand{path: goPath, prefix: []string{"run", golangciLintTarget}}, nil
}

func installCachedLintBinary(ctx context.Context, goPath string, environ []string, dest string) (bool, error) {
	staging, ok := prepareLintStagingDir(filepath.Dir(dest))
	if !ok {
		return false, nil
	}
	defer func() { _ = os.RemoveAll(staging) }()

	cmd := exec.CommandContext(ctx, "go", "install", golangciLintTarget)
	cmd.Path = goPath
	cmd.Err = nil
	cmd.Env = setEnvVar(environ, "GOBIN", staging)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("%s not on PATH; on-demand `go install %s` failed: %w: %s", golangciLintBinary, golangciLintTarget, err, toolFailure(stderr.String()))
	}
	built := filepath.Join(staging, executableName(golangciLintBinary))
	if !isExecutableFile(built) {
		return false, fmt.Errorf("on-demand `go install %s` did not produce %s", golangciLintTarget, filepath.Base(built))
	}
	if os.Rename(built, dest) != nil {
		return isExecutableFile(dest), nil
	}
	return true, nil
}

func prepareLintStagingDir(dir string) (string, bool) {
	if os.MkdirAll(dir, privateDirMode) != nil {
		return "", false
	}
	staging, err := os.MkdirTemp(dir, "install-*")
	if err != nil {
		return "", false
	}
	return staging, true
}

func lintCacheBinary(environ []string) (string, bool) {
	base, ok := userCacheDirFromEnv(environ)
	if !ok {
		return "", false
	}
	return filepath.Join(base, "overtruss", "tools", golangciLintBinary, golangciLintVersion, executableName(golangciLintBinary)), true
}

func userCacheDirFromEnv(environ []string) (string, bool) {
	if len(environ) == 0 {
		dir, err := os.UserCacheDir()
		return dir, err == nil && dir != ""
	}
	switch runtime.GOOS {
	case "darwin":
		if home := envValue(environ, "HOME"); home != "" {
			return filepath.Join(home, "Library", "Caches"), true
		}
		return "", false
	case "windows":
		if dir := envValue(environ, "LocalAppData"); dir != "" {
			return dir, true
		}
		return "", false
	default:
		if dir := envValue(environ, "XDG_CACHE_HOME"); dir != "" {
			return dir, true
		}
		if home := envValue(environ, "HOME"); home != "" {
			return filepath.Join(home, ".cache"), true
		}
		return "", false
	}
}

func lookPathInEnv(name string, environ []string) (string, bool) {
	if len(environ) == 0 {
		path, err := exec.LookPath(name)
		return path, err == nil
	}
	pathEnv := envValue(environ, "PATH")
	if pathEnv == "" {
		return "", false
	}
	exe := executableName(name)
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			dir = "."
		}
		candidate := filepath.Join(dir, exe)
		if isExecutableFile(candidate) {
			return candidate, true
		}
	}
	return "", false
}

func executableName(name string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		return name + ".exe"
	}
	return name
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}

func envValue(environ []string, key string) string {
	prefix := key + "="
	val := ""
	for _, entry := range environ {
		if strings.HasPrefix(entry, prefix) {
			val = entry[len(prefix):]
		}
	}
	return val
}

func setEnvVar(environ []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}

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
	cmd := exec.CommandContext(ctx, "golangci-lint", "config", "path", "--json")
	tool.apply(cmd)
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
	clean := filepath.Clean(file)
	dirRoot, err := os.OpenRoot(filepath.Dir(clean))
	if err != nil {
		return nil, err
	}
	defer func() { _ = dirRoot.Close() }()
	data, err := dirRoot.ReadFile(filepath.Base(clean))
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

// lintIssue is one golangci-lint finding.
type lintIssue struct {
	FromLinter string `json:"FromLinter"`
	Text       string `json:"Text"`
	Pos        struct {
		Filename string `json:"Filename"`
		Line     int    `json:"Line"`
	} `json:"Pos"`
}

// lintOutput is the subset of golangci-lint's JSON output the worker reads.
type lintOutput struct {
	Issues []lintIssue `json:"Issues"`
	Report struct {
		Error string `json:"Error"`
	} `json:"Report"`
}

// lintArgs builds the golangci-lint invocation. The linter set comes from
// the registry, not from the lint config's enable list, so observe and
// ratchet trusses can run without making the plain lint job zero-tolerance
// for them. Linter settings and exclusions still come from the config. The
// issue caps are lifted: a truncated count is a wrong count.
func lintArgs(linters, targets []string) []string {
	enable := make([]string, 0, len(linters))
	for _, l := range linters {
		if l != typecheckLinter {
			enable = append(enable, l)
		}
	}
	args := []string{"run",
		"--output.json.path", "stdout", "--output.text.path", "stderr",
		"--enable-only", strings.Join(enable, ","),
		"--max-issues-per-linter", "0", "--max-same-issues", "0", "--uniq-by-line=false",
		"--allow-parallel-runners", "--timeout", "30m"}
	return append(args, targets...)
}

// lintTallies attributes findings to the assigned trusses. A finding no
// truss governs is an error: an unattributed finding is a check that ran
// without a rule, and dropping it would let, for one, a compile error read
// as a clean run. Findings governed by a truss not live at this point are
// intentionally excluded from this run's tally.
func lintTallies(b bindings, trusses []engine.Code, issues []lintIssue) (map[engine.Code]tally, error) {
	assigned := make(map[engine.Code]bool, len(trusses))
	for _, id := range trusses {
		assigned[id] = true
	}
	tallies := make(map[engine.Code]tally, len(trusses))
	var ungoverned []string
	for _, issue := range issues {
		file := filepath.ToSlash(issue.Pos.Filename)
		where := fmt.Sprintf("%s:%d", file, issue.Pos.Line)
		id, ok := b.claims.Attribute(issue.FromLinter, issue.Text)
		if !ok {
			if len(ungoverned) < ungovernedIssueLimit {
				ungoverned = append(ungoverned, fmt.Sprintf("%s %s %s", issue.FromLinter, where, issue.Text))
			}
			continue
		}
		if !assigned[id] {
			continue
		}
		t := tallies[id]
		t.add(engine.Fingerprint(file, issue.FromLinter, issue.Text), file, where+" "+issue.Text)
		tallies[id] = t
	}
	if len(ungoverned) > 0 {
		return nil, fmt.Errorf("findings no truss governs: %s", strings.Join(ungoverned, "; "))
	}
	return tallies, nil
}

// lintOutcomes builds one outcome per assigned truss from one
// golangci-lint run. When a package does not compile, only the compile-error
// truss ran; every other linter is recorded as not run.
func lintOutcomes(b bindings, spec engine.WorkerSpec, issues []lintIssue) ([]engine.TrussOutcome, error) {
	tallies, err := lintTallies(b, spec.Trusses, issues)
	if err != nil {
		return nil, err
	}
	uncompiled := compileErrors(issues)
	owner, _ := b.claims.Attribute(typecheckLinter, "")
	outcomes := make([]engine.TrussOutcome, 0, len(spec.Trusses))
	for _, id := range spec.Trusses {
		if uncompiled != "" && id != owner {
			outcomes = append(outcomes, engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun,
				Detail: "not evaluated: the scope does not compile: " + uncompiled})
			continue
		}
		outcomes = append(outcomes, b.judge(spec.Run, id, tallies[id]))
	}
	return outcomes, nil
}

// compileErrors returns the first compile error among the findings, or "".
func compileErrors(issues []lintIssue) string {
	for _, issue := range issues {
		if issue.FromLinter == typecheckLinter {
			return fmt.Sprintf("%s:%d %s", issue.Pos.Filename, issue.Pos.Line, tail(issue.Text, compileErrorLimit))
		}
	}
	return ""
}

func writeJSON(file string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("overtruss: encode: %w", err)
	}
	data = append(data, '\n')
	if file == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	if dir := filepath.Dir(file); dir != "." {
		if err := os.MkdirAll(dir, privateDirMode); err != nil {
			return fmt.Errorf("overtruss: create %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(file, data, privateFileMode); err != nil {
		return fmt.Errorf("overtruss: write %s: %w", file, err)
	}
	return nil
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// toolFailure picks the line of a tool's stderr that says why it failed. A
// crash prints its cause first and a long stack after, so the tail of the
// output is the least useful part; without a recognizable cause the tail is
// still better than nothing.
func toolFailure(stderr string) string {
	for line := range strings.SplitSeq(stderr, "\n") {
		line = strings.TrimSpace(line)
		for _, mark := range []string{"panic: ", "level=error ", "Error: "} {
			if strings.HasPrefix(line, mark) {
				return truncate(line, toolFailureLimit)
			}
		}
	}
	return strings.Join(strings.Fields(tail(stderr, toolOutputTailLimit)), " ")
}
