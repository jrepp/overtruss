package trussmap

import "github.com/jrepp/overtruss/internal/engine"

// ProfileSchema names the version of the profile record. Its shape is fixed
// by truss/schema/map-profile-v1.schema.json.
const ProfileSchema = "overtruss/map-profile/v1"

// Profile is the durable record of one map run: what each family found in
// one project at one commit. It is small and kept beside the page, so later
// runs, and runs over other projects or languages, can be laid over it. It
// holds counts, not ratios, so a reader can derive any rate it shows.
type Profile struct {
	Schema   string   `json:"schema"`
	Language Language `json:"language"`
	Project  string   `json:"project"`
	// Registry names where the catalog came from; RegistryDigest is the
	// digest of the registry the checks ran under. Profiles under different
	// registries count different rules.
	Registry       string `json:"registry"`
	RegistryDigest string `json:"registry_digest,omitempty"`
	// Family is the one family the run counted, or empty for every family.
	Family string `json:"family,omitempty"`
	Head   string `json:"head,omitempty"`
	// Committed is the head commit's date (RFC 3339), which orders runs.
	Committed string `json:"committed,omitempty"`
	Dirty     bool   `json:"dirty,omitempty"`
	// Lines are the physical lines the producer measured, the scale for
	// densities.
	Lines    int           `json:"lines"`
	Families []FamilyScore `json:"families"`
	Trusses  []TrussScore  `json:"trusses"`
}

// FamilyScore is what one family found. Clean counts the measured trusses
// the gate passed. Findings sums the totals of its measured trusses, each in its check's own units, so it compares one
// family between profiles of one registry rather than one family with another.
type FamilyScore struct {
	Family   string `json:"family"`
	Trusses  int    `json:"trusses"`
	Measured int    `json:"measured"`
	Clean    int    `json:"clean"`
	Findings int    `json:"findings"`
}

// TrussScore is one truss's count in a profile.
type TrussScore struct {
	Code   engine.Code          `json:"code"`
	Family string               `json:"family"`
	Mode   engine.Mode          `json:"mode"`
	Status engine.OutcomeStatus `json:"status"`
	Total  int                  `json:"total"`
}

// ProfileOf records a bundle's counts. A measured truss's total is its
// existing and new counts, so debt a ratchet still allows is counted;
// recorded occurrences are approved and not counted. A truss with
// no outcome was not run. Families keep the catalog's order.
func ProfileOf(b Bundle) Profile {
	p := Profile{Schema: ProfileSchema, Language: b.Language, Project: b.Project, Registry: b.Registry, Lines: b.Totals.Lines,
		Families: []FamilyScore{}, Trusses: []TrussScore{}}
	outcomes := map[engine.Code]engine.TrussOutcome{}
	if b.Result != nil {
		p.RegistryDigest, p.Head, p.Dirty = b.Result.RegistryDigest, b.Result.HeadCommit, b.Result.TreeDirty
		for _, o := range b.Result.Outcomes {
			outcomes[o.TrussCode] = o
		}
	}
	if b.Run != nil {
		p.Family, p.Committed = b.Run.Family, b.Run.Committed
	}
	at := map[string]int{}
	for _, t := range b.Catalog {
		o, ok := outcomes[t.Code]
		status := engine.StatusNotRun
		if ok {
			status = o.Status
		}
		score := TrussScore{Code: t.Code, Family: t.Family, Mode: t.Mode, Status: status}
		i, seen := at[t.Family]
		if !seen {
			i = len(p.Families)
			at[t.Family] = i
			p.Families = append(p.Families, FamilyScore{Family: t.Family})
		}
		f := &p.Families[i]
		f.Trusses++
		if status != engine.StatusNotRun {
			score.Total = o.ExistingCount + o.NewCount
			f.Measured++
			f.Findings += score.Total
		}
		if status == engine.StatusPass {
			f.Clean++
		}
		p.Trusses = append(p.Trusses, score)
	}
	return p
}
