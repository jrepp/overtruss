package testguard

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEnvironIsolatesUserStateAndKeepsPinnedToolchains(t *testing.T) {
	root := filepath.Join(t.TempDir(), "isolated")
	pins := Pins{
		Vars:       map[envName]string{envGOTOOLCHAIN: "local", envGOCACHE: "/toolchain/cache", envNVMDir: "/toolchain/nvm"},
		PathPrefix: []string{"/toolchain/bin", "/toolchain/shims"},
	}
	base := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/home/developer",
		"USERPROFILE=C:\\Users\\developer",
		"XDG_CONFIG_HOME=/home/developer/.config",
		"GOCACHE=/home/developer/.cache/go-build",
		"GIT_DIR=/checkout/.git",
		"SSH_AUTH_SOCK=/tmp/agent.sock",
		"KEEP=present",
	}
	originalBase := slices.Clone(base)
	got := Environ(base, root, pins)

	for _, want := range []string{
		"HOME=" + filepath.Join(root, "home"),
		"USERPROFILE=" + filepath.Join(root, "home"),
		"XDG_CONFIG_HOME=" + filepath.Join(root, "xdg", "config"),
		"XDG_CACHE_HOME=" + filepath.Join(root, "xdg", "cache"),
		"XDG_DATA_HOME=" + filepath.Join(root, "xdg", "data"),
		"XDG_STATE_HOME=" + filepath.Join(root, "xdg", "state"),
		"GOCACHE=/toolchain/cache",
		"GOTOOLCHAIN=local",
		"NVM_DIR=/toolchain/nvm",
		"PATH=/toolchain/bin:/toolchain/shims:/usr/bin:/bin",
		"KEEP=present",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("environment missing %q: %v", want, got)
		}
	}
	for _, unwanted := range []string{
		"HOME=/home/developer",
		"USERPROFILE=C:\\Users\\developer",
		"XDG_CONFIG_HOME=/home/developer/.config",
		"GOCACHE=/home/developer/.cache/go-build",
		"GIT_DIR=/checkout/.git",
		"SSH_AUTH_SOCK=/tmp/agent.sock",
	} {
		if slices.Contains(got, unwanted) {
			t.Errorf("inherited %q survived", unwanted)
		}
	}
	if !slices.Equal(base, originalBase) {
		t.Fatalf("Environ modified its input: %v", base)
	}
}

func TestDroppedCoversAgentSocketsAndPrompts(t *testing.T) {
	for _, name := range []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID", "GPG_AGENT_INFO", "GPG_TTY", "SSH_ASKPASS", "GIT_ASKPASS"} {
		t.Run(name, func(t *testing.T) {
			if !dropped(name) {
				t.Errorf("dropped(%q) = false", name)
			}
		})
	}
	for _, name := range []string{"PATH", "DISPLAY", "GIT_CONFIG_GLOBAL"} {
		if dropped(name) {
			t.Errorf("dropped(%q) = true", name)
		}
	}
}

func TestEnsureDirsCreatesPrivateIsolationRoots(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := ensureDirs(root); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"home", "xdg/config", "xdg/cache", "xdg/data", "xdg/state", "gnupg"} {
		info, err := os.Stat(filepath.Join(root, rel))
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		if !info.IsDir() {
			t.Errorf("%s is not a directory", rel)
		}
	}
}

func TestPinToolchainKeepsTheActiveGoInstallationReachable(t *testing.T) {
	goPath, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not available")
	}
	out, err := exec.CommandContext(t.Context(), goPath, "env", "GOROOT", "GOCACHE", "GOMODCACHE").Output()
	if err != nil {
		t.Fatalf("go env: %v", err)
	}
	values := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(values) != 3 {
		t.Fatalf("go env returned %d values, want 3: %q", len(values), out)
	}

	pins := pinToolchain(t.Context(), os.Environ())
	if pins.Vars[envGOTOOLCHAIN] != "local" {
		t.Errorf("GOTOOLCHAIN = %q, want local", pins.Vars[envGOTOOLCHAIN])
	}
	if pins.Vars[envGOROOT] != values[0] {
		t.Errorf("GOROOT = %q, want %q", pins.Vars[envGOROOT], values[0])
	}
	if pins.Vars[envGOCACHE] != values[1] {
		t.Errorf("GOCACHE = %q, want %q", pins.Vars[envGOCACHE], values[1])
	}
	if pins.Vars[envGOMODCACHE] != values[2] {
		t.Errorf("GOMODCACHE = %q, want %q", pins.Vars[envGOMODCACHE], values[2])
	}
	if len(pins.PathPrefix) != 1 || pins.PathPrefix[0] != filepath.Join(values[0], "bin") {
		t.Errorf("PATH prefix = %v, want [%q]", pins.PathPrefix, filepath.Join(values[0], "bin"))
	}
}
