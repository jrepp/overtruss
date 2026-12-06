package trussmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A kept run is a directory holding its page and its profile. Runs are kept
// one per commit, so mapping again at one commit replaces that run and
// nothing reads the clock.
const (
	// RunsDir is where a repository keeps its runs, relative to its root.
	RunsDir = ".overtruss/maps"
	// RunPage and RunProfile are the files a run directory holds.
	RunPage    = "index.html"
	RunProfile = "profile.json"

	unversioned = "unversioned"
	undated     = "undated"
	dayLayout   = "20060102"
	dateLayout  = "2006-01-02"
	shortHeadAt = 12
	labelHeadAt = 7
	dirMode     = 0o750
	fileMode    = 0o600
)

// KeptRun is a run directory and the profile it holds.
type KeptRun struct {
	Dir     string
	Profile Profile
}

// RunName names a run's directory after the commit it counted: its date,
// its short hash, the family when one was chosen, and whether the tree had
// changes. A tree outside git is one unversioned run per family.
func RunName(p Profile) string {
	name := unversioned
	if p.Head != "" {
		day := undated
		if t, err := time.Parse(time.RFC3339, p.Committed); err == nil {
			day = t.UTC().Format(dayLayout)
		}
		name = day + "-" + p.Head[:min(len(p.Head), shortHeadAt)]
	}
	if p.Family != "" {
		name += "-" + strings.ToLower(p.Family)
	}
	if p.Dirty {
		name += "-dirty"
	}
	return name
}

// Label names a run on the page: its project's last path element, its
// language, short head and commit day.
func Label(p Profile) string {
	name := p.Project[strings.LastIndexAny(p.Project, "/:")+1:]
	if p.Language != "" {
		name += " (" + string(p.Language) + ")"
	}
	if p.Head != "" {
		name += " " + p.Head[:min(len(p.Head), labelHeadAt)]
	}
	if len(p.Committed) >= len(dateLayout) {
		name += " " + p.Committed[:len(dateLayout)]
	}
	if p.Family != "" {
		name += " · " + p.Family
	}
	if p.Dirty {
		name += " (changes)"
	}
	return name
}

// ReadRun reads the profile of the run in dir.
func ReadRun(dir string) (KeptRun, error) {
	file := filepath.Join(dir, RunProfile)
	raw, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return KeptRun{}, err
	}
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return KeptRun{}, fmt.Errorf("%s: %w", file, err)
	}
	if p.Schema != ProfileSchema {
		return KeptRun{}, fmt.Errorf("%s: schema %q, want %q", file, p.Schema, ProfileSchema)
	}
	return KeptRun{Dir: dir, Profile: p}, nil
}

// RunsIn reads the runs directly under dir; a directory without a readable
// profile is not a run.
func RunsIn(dir string) []KeptRun {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var runs []KeptRun
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if r, err := ReadRun(filepath.Join(dir, e.Name())); err == nil {
			runs = append(runs, r)
		}
	}
	return runs
}

// Latest is the run with the newest commit; runs at one date keep their
// directory order.
func Latest(runs []KeptRun) (KeptRun, bool) {
	if len(runs) == 0 {
		return KeptRun{}, false
	}
	runs = append([]KeptRun(nil), runs...)
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Profile.Committed > runs[j].Profile.Committed })
	return runs[0], true
}

// Resolve finds the run a compare path names: a run directory, a directory
// of runs, or a repository root whose latest kept run is taken.
func Resolve(path string) (KeptRun, error) {
	r, err := ReadRun(path)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return KeptRun{}, err
	}
	for _, dir := range []string{filepath.Join(path, filepath.FromSlash(RunsDir)), path} {
		if r, ok := Latest(RunsIn(dir)); ok {
			return r, nil
		}
	}
	return KeptRun{}, fmt.Errorf("no map run at %s: give a run directory, a directory of runs, or a repository where `overtruss map` has run", path)
}

// Previous is the latest earlier run of the same project, language and
// family under runsDir, other than the run being written to current.
func Previous(runsDir, current string, p Profile) (KeptRun, bool) {
	var same []KeptRun
	for _, r := range RunsIn(runsDir) {
		q := r.Profile
		if filepath.Clean(r.Dir) != filepath.Clean(current) && q.Project == p.Project && q.Language == p.Language && q.Family == p.Family {
			same = append(same, r)
		}
	}
	return Latest(same)
}

// OverlayOf is a kept run as the page draws it over this one, labelled
// when its registry differs from the current run's.
func OverlayOf(r KeptRun, current Profile, prefix string) Overlay {
	label := prefix + Label(r.Profile)
	if r.Profile.RegistryDigest != current.RegistryDigest {
		label += " · different registry"
	}
	return Overlay{Label: label, Profile: r.Profile}
}

// WriteRun writes the page and the profile into dir.
func WriteRun(dir string, page []byte, p Profile) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create the map run directory: %w", err)
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the profile: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, RunProfile), append(raw, '\n'), fileMode); err != nil {
		return fmt.Errorf("write the profile: %w", err)
	}
	return WritePage(filepath.Join(dir, RunPage), page)
}
