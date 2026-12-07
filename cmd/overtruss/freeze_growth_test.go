package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

// A rise at any key is growth, even when other keys fell; a first freeze
// grows nothing; and the notes of earlier decisions are carried forward.
func TestBaselineGrowthNamesRisenKeysAndKeepsNotes(t *testing.T) {
	root := t.TempDir()
	p := &engine.Truss{ID: testTruss001, Baseline: "truss/baselines/go.t.case-001.txt"}
	var now tally
	now.addN("cmd/a: Server", "cmd/a/a.go", "", 3)
	now.addN("cmd/b: Store", "cmd/b/b.go", "", 1)

	grown, notes, err := baselineGrowth(root, p, now, nil)
	require.NoError(t, err)
	require.Empty(t, grown, "a truss with no recorded baseline grows nothing")
	require.Empty(t, notes)

	file := filepath.Join(root, "truss", "baselines", "go.t.case-001.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), privateDirMode))
	recorded := "# go.t.case-001: t\n# Grown at abc: owner approved the split (cmd/b: Store: 2, allowed 1)\n2 cmd/a: Server\n5 cmd/b: Store\n"
	require.NoError(t, os.WriteFile(file, []byte(recorded), privateFileMode))

	grown, notes, err = baselineGrowth(root, p, now, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"cmd/a: Server: 3, allowed 2"}, grown, "a fall at one key does not pay for a rise at another")
	require.Equal(t, []string{"Grown at abc: owner approved the split (cmd/b: Store: 2, allowed 1)"}, notes)

	written, err := writeBaseline(root, p, now, "def456", append(notes, "Grown at def456: "+oneLine("decided\n  by the owner")+" ("+summarizeKeys(grown)+")"))
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(root, written))
	require.NoError(t, err)
	require.Contains(t, string(data), "# Grown at abc: owner approved the split")
	require.Contains(t, string(data), "# Grown at def456: decided by the owner (cmd/a: Server: 3, allowed 2)")
	base, err := engine.ParseBaseline(strings.NewReader(string(data)))
	require.NoError(t, err)
	require.Equal(t, engine.Baseline{"cmd/a: Server": 3, "cmd/b: Store": 1}, base)
}

func TestBaselineAndFreezeAliasRejectBlockTrussesBeforeGitOrScan(t *testing.T) {
	f := newFixture(t)
	args := []string{flagRoot, f.dir, flagRegistry, f.registry, "go.t.case-001"}
	require.Equal(t, exitCommandError, baselineCmdWithConfig(t.Context(), args, testProcessConfig()))
	code := freezeCmd(t.Context(), args)
	require.Equal(t, exitCommandError, code)
	require.NoDirExists(t, filepath.Join(f.dir, ".git"))
	require.NoFileExists(t, filepath.Join(f.dir, "truss", "baselines", "go.t.case-001.txt"))
}

// A file or a type that moves keeps its debt under a new key; that is not
// growth. A new key with no vanished match, or a recorded key that rose, is.
func TestUnmovedTreatsAMatchedRenameAsAMove(t *testing.T) {
	old := engine.Baseline{"cmd/sample: hubServer": 546, "cmd/sample/tui.go": 318, "a.go": 2}
	now := engine.Baseline{"internal/hub: hubServer": 546, "internal/tui/tui.go": 318, "a.go": 3, "b.go": 1}
	require.Equal(t, []string{"a.go: 3, allowed 2", "b.go: 1, allowed 0"}, unmoved(old, now))
	require.Empty(t, unmoved(old, old))
}

func TestUnmovedNeedsAKeyToKeepItsPlaceOrName(t *testing.T) {
	old := engine.Baseline{"a -> b": 1, "cmd/sample: hubServer": 40, "x/big.go": 7}
	now := engine.Baseline{"c -> d": 1, "internal/other: Model": 40, "y/huge.go": 7}
	require.Equal(t, []string{"c -> d: 1, allowed 0", "internal/other: Model: 40, allowed 0", "y/huge.go: 7, allowed 0"}, unmoved(old, now))
}

// A family that moves to another package keeps its file's name and takes
// its declarations with it, exported. The debt moved with them, so the new
// key is a move and not growth.
func TestUnmovedTreatsAMovedAndExportedDeclarationAsAMove(t *testing.T) {
	old := engine.Baseline{
		"cmd/sample/upgrade.go: buildUpgradePromptText": 1,
		"cmd/sample/upgrade.go: runUpgradePreChecks":    1,
	}
	now := engine.Baseline{
		"cmd/sample/internal/upgradecmd/upgrade.go: BuildUpgradePromptText": 1,
		"cmd/sample/internal/upgradecmd/upgrade.go: RunUpgradePreChecks":    1,
	}
	require.Empty(t, unmoved(old, now))
}

// A move that also shrinks its debt is not growth: the vanished key allowed
// for what the new key holds now. gomove rekeys a moved row on this rule.
func TestUnmovedAcceptsAMoveThatShrankItsDebt(t *testing.T) {
	old := engine.Baseline{"cmd/sample/skill_build.go": 55}
	now := engine.Baseline{"cmd/sample/internal/skillcmd/skill_build.go": 48}
	require.Empty(t, unmoved(old, now))
}

// Splitting a large file adds files to its package. Each declaration the
// recorded large files of a directory lost pays for one new file there,
// and only when the large-file truss is frozen in the same run.
func TestSplitCreditPaysPackageFilesForAFileSplit(t *testing.T) {
	root := t.TempDir()
	reg := &engine.Registry{Trusses: []engine.Truss{
		{ID: testTruss003, Baseline: "truss/baselines/go.t.case-003.txt", Control: engine.Control{Tool: engine.ToolScan, Check: "package-files"}},
		{ID: testTruss012, Baseline: "truss/baselines/go.t.case-012.txt", Control: engine.Control{Tool: engine.ToolGoAnalysis, Check: "large-file"}},
	}}
	dir := filepath.Join(root, "truss", "baselines")
	require.NoError(t, os.MkdirAll(dir, privateDirMode))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.t.case-003.txt"), []byte("30 cmd/app\n25 lib\n"), privateFileMode))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.t.case-012.txt"), []byte("40 cmd/app/main.go\n9 lib/big.go\n"), privateFileMode))

	var files, large tally
	files.addN(testPackageApp, testPackageApp, "", 32)
	files.addN("lib", "lib", "", 26)
	large.addN("cmd/app/main.go", "cmd/app/main.go", "", 38)
	large.addN("lib/big.go", "lib/big.go", "", 9)
	tallies := map[engine.Code]tally{testTruss003: files, testTruss012: large}

	none, err := splitCredit(root, reg, []engine.Code{testTruss003}, tallies)
	require.NoError(t, err)
	require.Empty(t, none, "no large-file truss frozen, no credit")

	credit, err := splitCredit(root, reg, []engine.Code{testTruss003, testTruss012}, tallies)
	require.NoError(t, err)
	require.Equal(t, map[string]int{testPackageApp: 2}, credit)

	grown, _, err := baselineGrowth(root, &reg.Trusses[0], files, credit)
	require.NoError(t, err)
	require.Equal(t, []string{"lib: 26, allowed 25"}, grown, "two declarations moved out of main.go pay for two new files in cmd/app only")

	grown, _, err = baselineGrowth(root, &reg.Trusses[0], files, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"cmd/app: 32, allowed 30", "lib: 26, allowed 25"}, grown)
}

// A grow note quotes the move's reason, and a moved name like
// replaceCheckoutKey reads to detect-secrets as a secret keyword, which
// refused the commit the freeze was preparing. Every note this tool writes
// carries detect-secrets' own per-line allowlist so the suite can commit.
func TestGrownNoteCarriesTheSecretsPragma(t *testing.T) {
	note := grownNote("abc123", "gomove extract renewBeforeEnrolling,replaceCheckoutKey from ./cmd/sample to internal/factorycred", []string{"cmd/sample -> internal/factorycred"})
	require.True(t, strings.HasPrefix(note, "Grown at abc123: "), note)
	require.Contains(t, note, "replaceCheckoutKey")
	require.True(t, strings.HasSuffix(note, allowlistPragma), note)
}

// A split that carried part of a file's debt to another key is not growth:
// the debt that left the old key pays for the key it arrived at. The totals
// are flat, which is what the ratchet means.
func TestUnmovedAcceptsAPartialSplitThatCarriesDebtToANewKey(t *testing.T) {
	old := engine.Baseline{"internal/clihelpers/cli_task_support.go": 2}
	now := engine.Baseline{
		"internal/clihelpers/cli_task_support.go": 1,
		"internal/hubclitask/cli_task_support.go": 1,
	}
	require.Empty(t, unmoved(old, now))
}

// The debt that left a key pays for one new key only: a second new key of
// the same debt is still growth.
func TestUnmovedPaysForOneKeyAndStillReportsGrowth(t *testing.T) {
	old := engine.Baseline{"cmd/a/x.go": 10, "cmd/a/y.go": 2}
	now := engine.Baseline{"cmd/b/x.go": 9, "cmd/b/z.go": 1, "cmd/a/y.go": 3}
	require.Equal(t, []string{"cmd/a/y.go: 3, allowed 2", "cmd/b/z.go: 1, allowed 0"}, unmoved(old, now))
}

// A baseline that records debt the module no longer has is stale, and only a
// whole-module run can tell: a key out of scope says nothing about the debt.
func TestJudgeReportsAStaleBaselineOnlyForAWholeModuleRun(t *testing.T) {
	root := t.TempDir()
	reg := &engine.Registry{Trusses: []engine.Truss{
		{ID: testTruss002, Mode: engine.ModeRatchet, Baseline: "truss/baselines/go.t.case-002.txt", Control: engine.Control{Tool: engine.ToolScan, Check: "dead-code"}},
	}}
	dir := filepath.Join(root, "truss", "baselines")
	require.NoError(t, os.MkdirAll(dir, privateDirMode))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.t.case-002.txt"), []byte("3 cmd/sample/gone.go\n"), privateFileMode))

	var t2 tally
	t2.addN("cmd/sample/other.go", "cmd/sample/other.go", "", 1)

	whole := &bindings{root: root, reg: reg, scope: engine.Scope{Whole: true}}
	out := whole.judge(engine.KindEnforce, testTruss002, t2)
	require.Equal(t, 1, out.StaleCount)
	require.Contains(t, out.Detail, "stale baseline rows")

	scoped := &bindings{root: root, reg: reg, scope: engine.Scope{Files: []string{"cmd/sample/other.go"}}}
	require.Zero(t, scoped.judge(engine.KindEnforce, testTruss002, t2).StaleCount)
}

// A flag given after the truss codes is still a flag: `baseline CODE
// --grow-reason TEXT` once read "--grow-reason" as an unknown truss code.
func TestBaselineFlagsMayFollowTheTrussCodes(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		positional []string
		reason     string
	}{
		{name: "flag first", args: []string{"--grow-reason", "why", "a"}, positional: []string{"a"}, reason: "why"},
		{name: "flag after a code", args: []string{"a", "--grow-reason", "why", "b"}, positional: []string{"a", "b"}, reason: "why"},
		{name: "double dash ends flags", args: []string{"a", "--", "--grow-reason"}, positional: []string{"a", "--grow-reason"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fs := flag.NewFlagSet("baseline", flag.ContinueOnError)
			reason := fs.String("grow-reason", "", "")
			positional, err := parseInterspersed(fs, tc.args)
			require.NoError(t, err)
			require.Equal(t, tc.positional, positional)
			require.Equal(t, tc.reason, *reason)
		})
	}
}
