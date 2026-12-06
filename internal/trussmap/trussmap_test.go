package trussmap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

const (
	rustSample   = "../../truss/schema/testdata/map-v1.rust.json"
	javaLanguage = Language("java")
	javaProject  = "com.example:shop"
	importsCode  = engine.Code("java.architecture.layered-imports")
	unsafeCode   = engine.Code("java.hygiene.internal-jdk-imports")
	reviewCode   = engine.Code("java.hygiene.reviewed-reflection")
	domainUnit   = "com.example.shop.domain"
	shellUnit    = "com.example.shop.shell"
	headCommit   = "0123456789abcdef0123"
	committedAt  = "2026-12-01T10:00:00Z"
)

// javaAdapter is a language the Go CLI does not know, proving the core needs
// nothing from Go: two Java packages, one importing the other.
type javaAdapter struct{}

func (javaAdapter) Language() Language { return javaLanguage }
func (javaAdapter) Project() string    { return javaProject }
func (javaAdapter) Totals() Totals     { return Totals{Files: 2, Lines: 2000} }
func (javaAdapter) Coverage() Coverage { return Coverage{Note: "no JaCoCo report"} }
func (javaAdapter) Vocabulary() Vocabulary {
	return Vocabulary{Language: "Java", Unit: Noun{"package", "packages"}, Group: Noun{"module", "modules"},
		Edge: EdgeNoun{Noun: Noun{"import", "imports"}, Outgoing: "Imports", Incoming: "Imported by"}}
}
func (javaAdapter) Units() []Unit {
	return []Unit{
		{ID: shellUnit, Group: "shop", DependsOn: []string{domainUnit}, Files: []File{{Path: "src/main/java/com/example/shop/shell/Main.java", Lines: 1200}}},
		{ID: domainUnit, Group: "shop", DependsOn: []string{}, Files: []File{{Path: "src/main/java/com/example/shop/domain/Order.java", Lines: 800}}},
	}
}

func javaBundle() Bundle {
	return Assemble(javaAdapter{}, Audit{
		Registry: "truss/registry.yml",
		Catalog: []Truss{
			{Code: importsCode, Family: "architecture", Mode: engine.ModeBlock},
			{Code: unsafeCode, Family: "hygiene", Mode: engine.ModeRatchet},
			{Code: reviewCode, Family: "hygiene", Mode: engine.ModeReview},
		},
		Result: &engine.Result{Schema: engine.ResultSchema, RegistryDigest: "sha256:aa", HeadCommit: headCommit, Outcomes: []engine.TrussOutcome{
			{TrussCode: importsCode, Status: engine.StatusPass},
			{TrussCode: unsafeCode, Status: engine.StatusViolation, ExistingCount: 3, NewCount: 1, RecordedCount: 5},
		}, Excluded: []engine.Exclusion{{TrussCode: reviewCode, Reason: "decided by review"}}},
		Occurrences: []Occurrence{{TrussCode: unsafeCode, Path: "src/main/java/com/example/shop/shell/Main.java", Text: "imports sun.misc.Unsafe"}},
	})
}

func TestAssembleJoinsAForeignAdapterWithTheAudit(t *testing.T) {
	b := javaBundle()
	require.Equal(t, Schema, b.Schema)
	require.Equal(t, javaLanguage, b.Language)
	require.Equal(t, javaProject, b.Project)
	require.Equal(t, "package", b.Vocabulary.Unit.Singular)
	require.Equal(t, "no JaCoCo report", b.CoverageNote)
	require.Len(t, b.Units, 2)
	require.Equal(t, []string{domainUnit}, b.Units[0].DependsOn)

	empty := Assemble(javaAdapter{}, Audit{Result: &engine.Result{}})
	raw, err := json.Marshal(empty)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"catalog":[]`, "required arrays encode as empty, not null")
	require.Contains(t, string(raw), `"occurrences":[]`)
}

func TestProfileOfCountsEachFamilyInCatalogOrder(t *testing.T) {
	b := javaBundle()
	b.Run = &Run{Committed: committedAt}
	p := ProfileOf(b)
	require.Equal(t, ProfileSchema, p.Schema)
	require.Equal(t, javaLanguage, p.Language)
	require.Equal(t, "sha256:aa", p.RegistryDigest)
	require.Equal(t, headCommit, p.Head)
	require.Equal(t, committedAt, p.Committed)
	require.Equal(t, 2000, p.Lines)
	require.Equal(t, []FamilyScore{
		{Family: "architecture", Trusses: 1, Measured: 1, Clean: 1},
		{Family: "hygiene", Trusses: 2, Measured: 1, Findings: 4},
	}, p.Families)
	require.Equal(t, TrussScore{Code: reviewCode, Family: "hygiene", Mode: engine.ModeReview, Status: engine.StatusNotRun}, p.Trusses[2])
}

func TestProfileOfReadsARustBundle(t *testing.T) {
	b, err := ReadBundle(rustSample)
	require.NoError(t, err)
	p := ProfileOf(b)
	require.Equal(t, Language("rust"), p.Language)
	require.NotEmpty(t, p.Families)
	measured := 0
	for _, f := range p.Families {
		measured += f.Measured
	}
	require.Positive(t, measured)
}

func TestForFamilyKeepsOneFamilyAndTheGraph(t *testing.T) {
	b := javaBundle()
	got, err := ForFamily(b, "HYGIENE")
	require.NoError(t, err)
	require.Equal(t, "hygiene", got.Run.Family, "the catalog's spelling wins")
	require.Len(t, got.Catalog, 2)
	require.Len(t, got.Result.Outcomes, 1)
	require.Equal(t, unsafeCode, got.Result.Outcomes[0].TrussCode)
	require.Len(t, got.Result.Excluded, 1)
	require.Len(t, got.Occurrences, 1)
	require.Len(t, got.Units, 2, "the graph stays whole")
	require.Len(t, b.Result.Outcomes, 2, "the caller's bundle is unchanged")

	_, err = ForFamily(b, "naming")
	require.ErrorContains(t, err, "families are architecture, hygiene")
}

func TestRunNameFollowsTheCommitNotTheClock(t *testing.T) {
	require.Equal(t, "unversioned", RunName(Profile{}))
	require.Equal(t, "unversioned-hygiene", RunName(Profile{Family: "hygiene"}), "a family run never replaces the whole run")
	require.Equal(t, "20261201-0123456789ab", RunName(Profile{Head: headCommit, Committed: committedAt}))
	require.Equal(t, "undated-0123456789ab-hygiene-dirty", RunName(Profile{Head: headCommit, Family: "Hygiene", Dirty: true}))
	require.Equal(t, "shop (java) 0123456 2026-12-01 · hygiene (changes)",
		Label(Profile{Project: javaProject, Language: javaLanguage, Head: headCommit, Committed: committedAt, Family: "hygiene", Dirty: true}))
}

// TestRunStoreResolvesAndFindsThePreviousRun keeps three runs of one project
// and one of another, then finds them the ways --compare and the automatic
// previous overlay do.
func TestRunStoreResolvesAndFindsThePreviousRun(t *testing.T) {
	repo := t.TempDir()
	runs := filepath.Join(repo, filepath.FromSlash(RunsDir))
	base := ProfileOf(javaBundle())
	keep := func(p Profile) string {
		dir := filepath.Join(runs, RunName(p))
		require.NoError(t, WriteRun(dir, []byte("<!doctype html>"), p))
		return dir
	}
	older, newer, other := base, base, base
	older.Head, older.Committed = "aaaaaaaaaaaaaaaa", "2026-11-01T00:00:00Z"
	newer.Head, newer.Committed = "bbbbbbbbbbbbbbbb", "2026-11-20T00:00:00Z"
	other.Project, other.Head, other.Committed = "com.example:other", "cccccccccccccccc", "2026-11-30T00:00:00Z"
	olderDir, newerDir := keep(older), keep(newer)
	keep(other)
	require.NoError(t, os.MkdirAll(filepath.Join(runs, "not-a-run"), dirMode))

	current := base
	current.Head, current.Committed = headCommit, committedAt
	prev, ok := Previous(runs, filepath.Join(runs, RunName(current)), current)
	require.True(t, ok)
	require.Equal(t, newerDir, prev.Dir, "the latest earlier run of the same project")
	_, ok = Previous(runs, newerDir, Profile{Project: javaProject, Language: javaLanguage, Family: "hygiene"})
	require.False(t, ok, "another family has no previous run")

	for path, want := range map[string]string{olderDir: olderDir, runs: filepath.Join(runs, RunName(other)), repo: filepath.Join(runs, RunName(other))} {
		r, err := Resolve(path)
		require.NoError(t, err, path)
		require.Equal(t, want, r.Dir, path)
	}
	_, err := Resolve(t.TempDir())
	require.ErrorContains(t, err, "no map run")

	bad := filepath.Join(t.TempDir(), "run")
	require.NoError(t, os.MkdirAll(bad, dirMode))
	require.NoError(t, os.WriteFile(filepath.Join(bad, RunProfile), []byte(`{"schema":"policy-profile/v1"}`), fileMode))
	_, err = Resolve(bad)
	require.ErrorContains(t, err, "want \"overtruss/map-profile/v1\"")

	o := OverlayOf(prev, Profile{RegistryDigest: "sha256:bb"}, "previous: ")
	require.True(t, strings.HasPrefix(o.Label, "previous: shop (java) bbbbbbb"))
	require.True(t, strings.HasSuffix(o.Label, "different registry"))
}

var mapSlot = regexp.MustCompile(`(?s)<script type="application/json" id="overtruss-map">(.*?)</script>`)

func TestRenderCarriesOverlaysAndEscapesText(t *testing.T) {
	b := javaBundle()
	b.Occurrences[0].Text = "</script><script>alert(1)</script>"
	b.Overlays = []Overlay{{Label: "previous", Profile: ProfileOf(b)}}
	page, err := Render(b, []byte("<section id=\"x\"></section>"))
	require.NoError(t, err)
	match := mapSlot.FindSubmatch(page)
	require.NotNil(t, match)
	require.NotContains(t, string(match[1]), "<")
	var got Bundle
	require.NoError(t, json.Unmarshal(match[1], &got))
	require.Equal(t, b.Occurrences[0].Text, got.Occurrences[0].Text)
	require.Equal(t, "previous", got.Overlays[0].Label)
	require.Equal(t, ProfileSchema, got.Overlays[0].Profile.Schema)
}

func TestReadBundleRefusesWhatTheCoreCannotRead(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"schema":   `{"schema":"overtruss/map/v0","language":"go","project":"p","result":{}}`,
		"language": `{"schema":"overtruss/map/v1","language":"Go!","project":"p","result":{}}`,
		"result":   `{"schema":"overtruss/map/v1","language":"go","project":"p"}`,
	} {
		file := filepath.Join(dir, name+".json")
		require.NoError(t, os.WriteFile(file, []byte(content), fileMode))
		_, err := ReadBundle(file)
		require.ErrorContains(t, err, file, name)
	}
}
