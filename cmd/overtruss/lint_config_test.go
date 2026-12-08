package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/testgit"
)

const layeredImportsCode engine.Code = "go.architecture.layered-imports"

func testConsumerRuleConfiguration(t *testing.T) {
	root := t.TempDir()
	inputs := filepath.Join("testdata", "consumer-rule-configuration")
	writeLintConsumerFile(t, root, moduleManifestFile, "module example.test/configuredlint\n\ngo 1.27\n")
	writeLintConsumerFile(t, root, "consumer.go", "package main\n\nfunc main() {}\n")
	var stdout, stderr bytes.Buffer
	require.Equal(t, 0, initCmd(&stdout, &stderr, []string{flagRoot, root}), stderr.String())
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", moduleManifestFile, "consumer.go", "truss"},
		{"-c", "user.name=Consumer test", "-c", "user.email=consumer@example.test", "commit", "-qm", "initial policy"},
	} {
		testgit.Run(t, os.Environ(), root, args...)
	}
	configure := func(fixture string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(inputs, fixture, ".golangci.toml"))
		require.NoError(t, err)
		writeLintConsumerFile(t, root, ".golangci.toml", string(data))
	}

	checkConsumerLintAudit(t, root, 1, engine.StatusNotRun)
	configure("missing")
	checkConsumerLintAudit(t, root, 1, engine.StatusNotRun)
	stdout.Reset()
	stderr.Reset()
	findingsArgs := []string{flagRoot, root, string(layeredImportsCode)}
	require.Equal(t, exitCommandError, findingsCmd(t.Context(), &stdout, &stderr, findingsArgs))
	require.Equal(t, exitCommandError, baselineCmdWithConfig(t.Context(), findingsArgs, testProcessConfig()))
	require.NoFileExists(t, filepath.Join(root, "truss", "baselines", string(layeredImportsCode)+".txt"))

	configure("configured")
	checkConsumerLintAudit(t, root, 0, engine.StatusPass)
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, 0, findingsCmd(t.Context(), &stdout, &stderr, findingsArgs), stderr.String())
	require.Equal(t, 0, baselineCmdWithConfig(t.Context(), findingsArgs, testProcessConfig()))
	require.FileExists(t, filepath.Join(root, "truss", "baselines", string(layeredImportsCode)+".txt"))

	promoteConsumerLintRule(t, root)
	checkArgs := []string{flagRoot, root, testFlagStrict, "--point", "ci", "."}
	configure("missing")
	require.Equal(t, 1, checkCmd(t.Context(), checkArgs))
	result := readLintConsumerResult(t, root, artifactDefault)
	require.Equal(t, engine.StatusNotRun, outcomeFor(t, result.Outcomes, layeredImportsCode).Status)
	configure("configured")
	require.Equal(t, 0, checkCmd(t.Context(), checkArgs))

	writeLintConsumerFile(t, root, "consumer.go", "package main\n\nimport _ \"fmt\"\n\nfunc main() {}\n")
	require.Equal(t, 1, checkCmd(t.Context(), checkArgs))
	result = readLintConsumerResult(t, root, artifactDefault)
	out := outcomeFor(t, result.Outcomes, layeredImportsCode)
	require.Equal(t, engine.StatusViolation, out.Status)
	require.Equal(t, 1, out.NewCount)
}

func checkConsumerLintAudit(t *testing.T, root string, wantExit int, status engine.OutcomeStatus) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := auditCmd(t.Context(), &stdout, &stderr, []string{flagRoot, root})
	require.Equal(t, wantExit, code, "%s\n%s", stdout.String(), stderr.String())
	result := readLintConsumerResult(t, root, auditDefault)
	layered := outcomeFor(t, result.Outcomes, layeredImportsCode)
	require.Equal(t, status, layered.Status, layered.Detail)
	require.Zero(t, layered.NewCount+layered.ExistingCount)
	require.Equal(t, engine.StatusPass, outcomeFor(t, result.Outcomes, "go.errors.check-returned-errors").Status)

	stdout.Reset()
	stderr.Reset()
	args := []string{flagRegistry, filepath.Join(root, registryDefault), filepath.Join(root, auditDefault)}
	require.Equal(t, wantExit, planCmd(&stdout, &stderr, args, ""), stderr.String())
	var plan engine.Plan
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &plan))
	require.Equal(t, wantExit == 0, plan.Complete)
	promotions := 0
	for _, group := range plan.Groups {
		if group.TrussCode == layeredImportsCode {
			require.Equal(t, engine.PhasePromote, group.Phase)
			promotions++
		}
	}
	require.Equal(t, 1-wantExit, promotions)
	if wantExit == 1 {
		require.Contains(t, layered.Detail, "depguard rule \"layered-imports\" is missing")
		require.Contains(t, stderr.String(), string(layeredImportsCode))
	}
}

func promoteConsumerLintRule(t *testing.T, root string) {
	t.Helper()
	reg, err := engine.LoadRegistry(filepath.Join(root, registryDefault))
	require.NoError(t, err)
	rule := trussByID(reg, layeredImportsCode)
	rule.Mode, rule.PromoteWhen = engine.ModeBlock, ""
	data, err := yaml.Marshal(reg)
	require.NoError(t, err)
	writeLintConsumerFile(t, root, registryDefault, string(data))
}

func readLintConsumerResult(t *testing.T, root, path string) engine.Result {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, path))
	require.NoError(t, err)
	var result engine.Result
	require.NoError(t, json.Unmarshal(data, &result))
	return result
}

func writeLintConsumerFile(t *testing.T, root, name, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(content), privateFileMode))
}

func writeFakeExecutable(t *testing.T, path, script string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), privateDirMode))
	require.NoError(t, os.WriteFile(path, []byte(script), 0o700))
}

func testCacheEnv(root string, pathDirs ...string) []string {
	list := ""
	for i, d := range pathDirs {
		if i > 0 {
			list += string(os.PathListSeparator)
		}
		list += d
	}
	return []string{
		"PATH=" + list,
		"HOME=" + root,
		"XDG_CACHE_HOME=" + filepath.Join(root, "cache"),
		"LocalAppData=" + filepath.Join(root, "cache"),
	}
}

func TestResolveLintCommandPrefersPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	want := filepath.Join(binDir, golangciLintBinary)
	writeFakeExecutable(t, want, "#!/bin/sh\nexit 0\n")

	got, err := resolveLintCommand(t.Context(), testCacheEnv(root, binDir))
	require.NoError(t, err)
	require.Equal(t, want, got.path)
	require.Empty(t, got.prefix)
}

func TestResolveLintCommandUsesCachedBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	env := testCacheEnv(root)
	cached, ok := lintCacheBinary(env)
	require.True(t, ok)
	writeFakeExecutable(t, cached, "#!/bin/sh\nexit 0\n")

	got, err := resolveLintCommand(t.Context(), env)
	require.NoError(t, err)
	require.Equal(t, cached, got.path)
	require.Empty(t, got.prefix)
}

func TestResolveLintCommandInstallsOnDemandIntoCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	fakeGo := filepath.Join(binDir, "go")
	writeFakeExecutable(t, fakeGo, "#!/bin/sh\nif [ \"$1\" = \"install\" ] && [ -n \"$GOBIN\" ]; then\n  printf '#!/bin/sh\\nexit 0\\n' > \"$GOBIN/golangci-lint\"\n  /bin/chmod 0700 \"$GOBIN/golangci-lint\"\n  exit 0\nfi\nexit 1\n")

	env := testCacheEnv(root, binDir)
	want, ok := lintCacheBinary(env)
	require.True(t, ok)

	got, err := resolveLintCommand(t.Context(), env)
	require.NoError(t, err)
	require.Equal(t, want, got.path)
	require.Empty(t, got.prefix)
	require.FileExists(t, want)
}

func TestResolveLintCommandFallsBackToGoRunWhenCacheUnavailable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	fakeGo := filepath.Join(binDir, "go")
	writeFakeExecutable(t, fakeGo, "#!/bin/sh\nexit 0\n")

	env := []string{"PATH=" + binDir}
	got, err := resolveLintCommand(t.Context(), env)
	require.NoError(t, err)
	require.Equal(t, fakeGo, got.path)
	require.Equal(t, []string{"run", golangciLintTarget}, got.prefix)
}

func TestResolveLintCommandErrorsWhenNeitherLintNorGoFound(t *testing.T) {
	root := t.TempDir()
	_, err := resolveLintCommand(t.Context(), testCacheEnv(root))
	require.Error(t, err)
	require.Contains(t, err.Error(), golangciLintBinary)
	require.Contains(t, err.Error(), golangciLintTarget)
}
