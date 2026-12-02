package testguard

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

	"github.com/jrepp/overtruss/internal/testgit"
)

type envName string

const (
	envGOENV         envName     = "GOENV"
	envGOPATH        envName     = "GOPATH"
	envGOCACHE       envName     = "GOCACHE"
	envGOMODCACHE    envName     = "GOMODCACHE"
	envGOROOT        envName     = "GOROOT"
	envGOTOOLCHAIN   envName     = "GOTOOLCHAIN"
	envGOENVRoot     envName     = "GOENV_ROOT"
	envPYENVRoot     envName     = "PYENV_ROOT"
	envRBENVRoot     envName     = "RBENV_ROOT"
	envNVMDir        envName     = "NVM_DIR"
	envASDFDataDir   envName     = "ASDF_DATA_DIR"
	envVoltaHome     envName     = "VOLTA_HOME"
	envCargoHome     envName     = "CARGO_HOME"
	envRustupHome    envName     = "RUSTUP_HOME"
	envHome          envName     = "HOME"
	envUserProfile   envName     = "USERPROFILE"
	envPath          envName     = "PATH"
	envGnuPGHome     envName     = "GNUPGHOME"
	envAppData       envName     = "APPDATA"
	envLocalAppData  envName     = "LOCALAPPDATA"
	envXDGConfigHome envName     = "XDG_CONFIG_HOME"
	envXDGCacheHome  envName     = "XDG_CACHE_HOME"
	envXDGDataHome   envName     = "XDG_DATA_HOME"
	envXDGStateHome  envName     = "XDG_STATE_HOME"
	privateDirMode   os.FileMode = 0o700
)

func goToolVariables() []envName { return []envName{envGOENV, envGOPATH, envGOCACHE, envGOMODCACHE} }

// versionManagerRoots maps each manager's root variable to its default
// directory under the real home. Pinning these locations keeps shims from
// recursing after the test process moves to an isolated home.
func versionManagerRoots() map[envName]string {
	return map[envName]string{
		envGOENVRoot:   ".goenv",
		envPYENVRoot:   ".pyenv",
		envRBENVRoot:   ".rbenv",
		envNVMDir:      ".nvm",
		envASDFDataDir: ".asdf",
		envVoltaHome:   ".volta",
		envCargoHome:   ".cargo",
		envRustupHome:  ".rustup",
	}
}

// Pins are the real, machine-specific toolchain locations a hermetic process
// keeps after HOME moves: without them `go` and the other tools resolve to
// shims or empty caches under the temporary home.
type Pins struct {
	// Vars are variables to set (Go caches, version-manager roots, GOTOOLCHAIN).
	Vars map[envName]string
	// PathPrefix is prepended to PATH so the real binaries win over shims.
	PathPrefix []string
}

// Environ returns the environment a hermetic test process runs with. base is
// the inherited environment, root an empty temporary directory the process may
// use as its whole world, and pins the real toolchain locations to keep.
//
// The result has:
//   - HOME, XDG_* and the Windows profile variables inside root, so anything
//     that reads user config, caches, or state (on macOS, Application Support
//     under HOME) sees an empty machine;
//   - git isolated as testgit.Environ describes: no user or system config, no
//     signing, a fixed identity, no prompts, no inherited repository locators;
//   - SSH and GPG agent access removed;
//   - the pinned toolchain locations, with PATH starting at pins.PathPrefix.
//
// It is pure: it reads neither the process environment nor the filesystem.
func Environ(base []string, root string, pins Pins) []string {
	home := filepath.Join(root, "home")
	set := map[envName]string{
		envHome:          home,
		envUserProfile:   home,
		envAppData:       filepath.Join(home, "AppData", "Roaming"),
		envLocalAppData:  filepath.Join(home, "AppData", "Local"),
		envXDGConfigHome: filepath.Join(root, "xdg", "config"),
		envXDGCacheHome:  filepath.Join(root, "xdg", "cache"),
		envXDGDataHome:   filepath.Join(root, "xdg", "data"),
		envXDGStateHome:  filepath.Join(root, "xdg", "state"),

		activeEnv:    root,
		envGnuPGHome: filepath.Join(root, "gnupg"),
	}
	for k, v := range pins.Vars {
		set[k] = v
	}
	var out []string
	for _, kv := range testgit.Environ(base) {
		name, value, _ := strings.Cut(kv, "=")
		key := envName(name)
		if key == envPath && len(pins.PathPrefix) > 0 {
			value = strings.Join(append(append([]string{}, pins.PathPrefix...), value), string(os.PathListSeparator))
			out = append(out, "PATH="+value)
			continue
		}
		if _, replaced := set[key]; replaced || dropped(name) {
			continue
		}
		out = append(out, kv)
	}
	for name, value := range set {
		out = append(out, string(name)+"="+value)
	}
	return out
}

// dropped reports whether an inherited variable must not reach the tests.
func dropped(name string) bool {
	switch name {
	case "SSH_AUTH_SOCK", "SSH_AGENT_PID", "GPG_AGENT_INFO", "GPG_TTY", "SSH_ASKPASS", "GIT_ASKPASS":
		return true
	}
	return false
}

// pinToolchain resolves, while HOME is still the real one, everything the
// toolchain would otherwise look up under HOME. A missing go binary or
// unparsable output pins fewer things; it never fails the run.
func pinToolchain(ctx context.Context, base []string) Pins {
	pins := Pins{Vars: map[envName]string{envGOTOOLCHAIN: "local"}}

	home := homeFrom(base)
	for name, rel := range versionManagerRoots() {
		if v := envValue(base, name); v != "" {
			pins.Vars[name] = v
		} else if home != "" {
			if dir := filepath.Join(home, rel); isDir(dir) {
				pins.Vars[name] = dir
			}
		}
	}

	query := []string{string(envGOROOT)}
	for _, name := range goToolVariables() {
		query = append(query, string(name))
	}
	cmd := exec.CommandContext(ctx, "go", append([]string{"env", "-json"}, query...)...) //nolint:gosec // G204: fixed go env query.
	cmd.Env = base
	out, err := cmd.Output()
	if err != nil {
		return pins
	}
	var values map[envName]string
	if err := json.NewDecoder(bytes.NewReader(out)).Decode(&values); err != nil {
		return pins
	}
	for _, name := range goToolVariables() {
		if v := values[name]; v != "" {
			pins.Vars[name] = v
		}
	}
	if goroot := values[envGOROOT]; goroot != "" {
		pins.Vars[envGOROOT] = goroot
		pins.PathPrefix = []string{filepath.Join(goroot, "bin")}
	}
	return pins
}

func envValue(base []string, name envName) string {
	for _, kv := range base {
		key, value, found := strings.Cut(kv, "=")
		if found && key == string(name) {
			return value
		}
	}
	return ""
}

func homeFrom(base []string) string {
	if runtime.GOOS == "windows" {
		return envValue(base, envUserProfile)
	}
	return envValue(base, envHome)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// apply replaces the process environment with env.
func apply(env []string) error {
	os.Clearenv()
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if err := os.Setenv(name, value); err != nil {
			return fmt.Errorf("set %s: %w", name, err)
		}
	}
	return nil
}

// ensureDirs creates the directories Environ points at.
func ensureDirs(root string) error {
	for _, rel := range []string{"home", "xdg/config", "xdg/cache", "xdg/data", "xdg/state", "gnupg"} {
		if err := os.MkdirAll(filepath.Join(root, rel), privateDirMode); err != nil {
			return fmt.Errorf("create %s: %w", rel, err)
		}
	}
	return nil
}
