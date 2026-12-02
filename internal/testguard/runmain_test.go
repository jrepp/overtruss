package testguard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const runMainScenarioEnv = "TESTGUARD_RUNMAIN_SCENARIO"

const (
	scenarioFresh  = "fresh"
	scenarioNested = "nested"
)

// TestMain exercises RunMain's normal process entrypoint for every test run.
func TestMain(m *testing.M) {
	os.Exit(RunMain(context.Background(), m, os.Environ()))
}

func TestRunMainHelper(t *testing.T) {
	scenario := os.Getenv(runMainScenarioEnv)
	if scenario == "" {
		return
	}
	root := os.Getenv(activeEnv)
	if root == "" {
		t.Fatal("RunMain did not set TESTGUARD_ROOT")
	}
	switch scenario {
	case scenarioFresh:
		if want := filepath.Join(root, "home"); os.Getenv("HOME") != want {
			t.Errorf("HOME = %q, want isolated %q", os.Getenv("HOME"), want)
		}
		if _, err := os.Stat(filepath.Join(root, "xdg", "config")); err != nil {
			t.Errorf("isolated config directory was not created: %v", err)
		}
		if os.Getenv("TESTGUARD_SENTINEL") != "preserved" {
			t.Errorf("unrelated environment value was lost")
		}
	case scenarioNested:
		if root != "/already-isolated" {
			t.Errorf("TESTGUARD_ROOT = %q, want existing root", root)
		}
		if os.Getenv("HOME") != "/outer/home" {
			t.Errorf("nested RunMain changed HOME to %q", os.Getenv("HOME"))
		}
		if os.Getenv("TESTGUARD_SENTINEL") != "preserved" {
			t.Errorf("nested RunMain changed inherited environment")
		}
	default:
		t.Fatalf("unknown subprocess scenario %q", scenario)
	}
}

func TestRunMainIsolatesFreshProcessAndPreservesNestedProcess(t *testing.T) {
	for _, scenario := range []string{scenarioFresh, scenarioNested} {
		t.Run(scenario, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRunMainHelper$")
			cmd.Env = envWithout(t, os.Environ(), activeEnv, runMainScenarioEnv, "TESTGUARD_SENTINEL")
			cmd.Env = append(cmd.Env,
				runMainScenarioEnv+"="+scenario,
				"TESTGUARD_SENTINEL=preserved",
				"HOME=/outer/home",
			)
			if scenario == "nested" {
				cmd.Env = append(cmd.Env, activeEnv+"=/already-isolated")
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("RunMain subprocess: %v\n%s", err, out)
			}
		})
	}
}

func envWithout(t *testing.T, env []string, names ...string) []string {
	t.Helper()
	blocked := make(map[string]bool, len(names))
	for _, name := range names {
		blocked[name] = true
	}
	result := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !blocked[name] {
			result = append(result, kv)
		}
	}
	return result
}
