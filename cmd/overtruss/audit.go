package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jrepp/overtruss/internal/engine"
)

// auditCmd inventories standing debt: every mechanical truss runs over the
// whole module (or the given paths), whatever its mode. Stdout is a report a
// person or an agent can read; --json makes it the artifact instead. An
// audit exits 1 only when a check did not run; debt itself is the expected
// content of an inventory.
//
// A repository with no registry of its own is audited against the built-in
// one. Trusses whose control only exists in the owning repository are
// excluded and listed, and nothing is written into the audited tree unless
// --out asks for it.
func auditCmdWithConfig(ctx context.Context, stdout, stderr io.Writer, args []string, config processConfig) int {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var rf runFlags
	rf.register(fs, "", config)
	asJSON := fs.Bool("json", false, "print the truss-result artifact as JSON instead of the report")
	sampleCount := fs.Int("sample", 0, "sample N eligible commits for a change-locality report")
	sampleSeed := fs.Int64("sample-seed", 1, "reproducible random seed for history sampling")
	sampleOut := fs.String("sample-out", "", "write detailed change-locality report to this path (relative to --root)")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if *sampleCount < 0 || (*sampleCount == 0 && *sampleOut != "") || (*sampleCount > 0 && *asJSON) {
		say(stderr, "overtruss: --sample must be positive with --sample-out; --sample cannot be combined with --json\n")
		return exitCommandError
	}
	var sample localitySample
	if *sampleCount > 0 {
		git := gitIn(ctx, rf.root)
		head, err := git("rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			say(stderr, "overtruss: sampling requires a Git HEAD: %v\n", err)
			return exitCommandError
		}
		sample, err = sampleHistory(git, strings.TrimSpace(head), *sampleCount, *sampleSeed)
		if err != nil {
			say(stderr, "overtruss: sample history: %v\n", err)
			return exitCommandError
		}
	}
	src, err := rf.loadRegistry()
	if err != nil {
		return fail(err)
	}
	reg := src.reg
	if rf.out == "" && !src.builtin {
		rf.out = auditDefault
	}
	if err := validateAuditOutputs(rf, *sampleOut); err != nil {
		say(stderr, "overtruss: %v\n", err)
		return exitCommandError
	}
	scope := engine.Scope{Whole: true}
	if fs.NArg() > 0 {
		if scope, err = explicitScope(rf.root, fs.Args()); err != nil {
			say(stderr, "overtruss: %v\n", err)
			return exitCommandError
		}
	}
	res, runErr := runAudit(ctx, stderr, rf, src, scope, rf.bindings(ctx, reg))
	if res == nil {
		return fail(runErr)
	}
	if runErr != nil {
		say(stderr, "%v\n", runErr)
	}
	if rf.out != "" {
		if err := writeJSON(rf.inRoot(rf.out), res); err != nil {
			return fail(err)
		}
	}
	if *asJSON {
		if err := emitJSON(stdout, "", res); err != nil {
			return fail(err)
		}
	} else {
		root, absErr := filepath.Abs(rf.root)
		if absErr != nil {
			root = rf.root
		}
		report := bufio.NewWriter(stdout)
		writeAuditReport(report, reg, res, auditContext{root: root, registry: src.label, artifact: rf.out, rustHint: rustCheckerHint(res, root)})
		if err := report.Flush(); err != nil {
			say(stderr, "overtruss: write audit report: %v\n", err)
			return exitCommandError
		}
	}
	if *sampleCount > 0 {
		var detail strings.Builder
		writeLocalitySample(&detail, sample, true)
		var output strings.Builder
		if *sampleOut != "" {
			if err := os.WriteFile(rf.inRoot(*sampleOut), []byte(detail.String()), privateFileMode); err != nil {
				say(stderr, "overtruss: write sample report: %v\n", err)
				return exitCommandError
			}
			writeLocalitySample(&output, sample, false)
			say(&output, "  detailed report: %s\n", reportField(*sampleOut))
		} else {
			output.WriteString(detail.String())
		}
		if _, err := io.WriteString(stdout, output.String()); err != nil {
			say(stderr, "overtruss: write sample report: %v\n", err)
			return exitCommandError
		}
	}
	return auditExit(res)
}

func auditExit(res *engine.Result) int {
	for _, o := range res.Outcomes {
		if o.Status == engine.StatusNotRun {
			return 1
		}
	}
	return 0
}

func validateAuditOutputs(rf runFlags, sampleOut string) error {
	if sampleOut != "" && rf.out != "" {
		samplePath, err1 := filepath.Abs(rf.inRoot(sampleOut))
		auditPath, err2 := filepath.Abs(rf.inRoot(rf.out))
		if err1 != nil || err2 != nil {
			return errors.New("cannot resolve report paths")
		}
		sampleInfo, sampleErr := os.Stat(samplePath)
		auditInfo, auditErr := os.Stat(auditPath)
		if samplePath == auditPath || (sampleErr == nil && auditErr == nil && os.SameFile(sampleInfo, auditInfo)) {
			return errors.New("--sample-out and --out must name different files")
		}
	}
	return nil
}
