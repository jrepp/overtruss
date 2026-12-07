package trussmap

import (
	"fmt"
	"strings"

	"github.com/jrepp/overtruss/internal/engine"
)

// ForFamily limits a bundle to one family, matched without regard to case:
// its catalog, outcomes, exclusions, occurrences and previews. Units stay, so
// the page still draws the whole graph under that family's findings. The
// caller's bundle is not changed.
func ForFamily(b Bundle, family string) (Bundle, error) {
	keep := map[engine.Code]bool{}
	catalog := []Truss{}
	for _, t := range b.Catalog {
		if strings.EqualFold(t.Family, family) {
			keep[t.Code] = true
			catalog = append(catalog, t)
			family = t.Family
		}
	}
	if len(catalog) == 0 {
		return Bundle{}, fmt.Errorf("no truss of family %q in the catalog; families are %s", family, strings.Join(Families(b), ", "))
	}
	b.Catalog = catalog
	b.Occurrences = filter(b.Occurrences, func(o Occurrence) bool { return keep[o.TrussCode] })
	b.Previews = filter(b.Previews, func(p Preview) bool { return keep[p.TrussCode] })
	if b.Result != nil {
		result := *b.Result
		result.Outcomes = filter(result.Outcomes, func(o engine.TrussOutcome) bool { return keep[o.TrussCode] })
		result.Excluded = filter(result.Excluded, func(e engine.Exclusion) bool { return keep[e.TrussCode] })
		b.Result = &result
	}
	run := Run{}
	if b.Run != nil {
		run = *b.Run
	}
	run.Family = family
	b.Run = &run
	return b, nil
}

// Families lists a bundle's families in catalog order.
func Families(b Bundle) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range b.Catalog {
		if !seen[t.Family] {
			seen[t.Family] = true
			out = append(out, t.Family)
		}
	}
	return out
}

func filter[T any](list []T, keep func(T) bool) []T {
	if list == nil {
		return nil
	}
	out := make([]T, 0, len(list))
	for _, item := range list {
		if keep(item) {
			out = append(out, item)
		}
	}
	return out
}
