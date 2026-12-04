// Package moveanalysis reports names crossing a proposed file-family boundary.
package moveanalysis

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// Analysis is the type-aware crossing report for one family of files: the
// names that cross the family boundary in each direction. It is the read-only
// half of a move, shared by reporting and by the rewriting plan.
type Analysis struct {
	SrcPath string          // package path owning the family
	In      crossings       // family-declared names used outside the family
	Out     crossings       // outside-declared (same package) names used by the family
	Loaded  map[string]bool // family files seen loaded
	root    string
}

// Analyze loads the module at root and computes the names crossing the
// boundary of the given family files (root-relative slash paths).
func Analyze(root string, family []string) (*Analysis, error) {
	fam := make(map[string]bool, len(family))
	for _, f := range family {
		fam[filepath.ToSlash(f)] = true
	}
	l, err := loadModule(root)
	if err != nil {
		return nil, err
	}
	src := srcPackage(l, fam)
	if src == "" {
		return nil, fmt.Errorf("no family file loaded; check the file names")
	}
	res := analyze(l, fam, src)
	return &Analysis{SrcPath: src, In: res.inFamily, Out: res.outFamily, Loaded: res.loaded, root: root}, nil
}

// srcPackage returns the package path that owns a family file in l.
func srcPackage(l *loaded, family map[string]bool) string {
	for rel, p := range l.files {
		if family[rel] {
			return p.PkgPath
		}
	}
	return ""
}

// WriteReport renders the crossing names, one section per direction, for a
// reader deciding whether a family can move.
func (a *Analysis) WriteReport(w io.Writer) {
	_, _ = fmt.Fprintf(w, "package %s  family %d file(s)\n\n", a.SrcPath, len(a.Loaded))

	_, _ = fmt.Fprintln(w, "declared by the family, used outside it (export on move):")
	writeSection(w, a.In)
	_, _ = fmt.Fprintln(w, "\ndeclared outside the family, used by it (qualify or move first):")
	writeSection(w, a.Out)

	inU, outU := unexportedCount(a.In), unexportedCount(a.Out)
	_, _ = fmt.Fprintf(w, "\ntotals: in=%d out=%d (unexported names cross the boundary)\n", inU, outU)
}

// writeSection lists one direction's crossings, most-used first.
func writeSection(w io.Writer, m crossings) {
	if len(m) == 0 {
		_, _ = fmt.Fprintln(w, "  (none)")
		return
	}
	list := sortedObjKeys(m)
	sort.SliceStable(list, func(i, j int) bool {
		if m[list[i]].totalUses() != m[list[j]].totalUses() {
			return m[list[i]].totalUses() > m[list[j]].totalUses()
		}
		return list[i].String() < list[j].String()
	})
	for _, key := range list {
		c := m[key]
		vis := "unexported"
		if c.exported {
			vis = "exported"
		}
		_, _ = fmt.Fprintf(w, "  %-28s %-6s %-10s uses=%-4d declared %s\n",
			key.name, c.kind, vis, c.totalUses(), strings.Join(sortedKeys(c.decl), ","))
		for _, uf := range c.useFiles() {
			_, _ = fmt.Fprintf(w, "    %-58s %d\n", uf.file, uf.count)
		}
	}
}

// unexportedCount counts unexported names in the map.
func unexportedCount(m crossings) int {
	n := 0
	for _, c := range m {
		if !c.exported {
			n++
		}
	}
	return n
}
