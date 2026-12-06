package typed

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/limits"
)

// TestEncapsulationKeysAndWeights verifies that type methods count across
// files, disconnected components include only package-owned links (not
// aliases of another package), and weighted size findings remain keyed
// across ordinary edits.
func TestEncapsulationKeysAndWeights(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	root := t.TempDir()
	write := func(rel, src string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(src), 0o600))
	}
	write("go.mod", "module example.test/encap\n\ngo 1.24\n")

	var a, b strings.Builder
	a.WriteString("// Package hub is one god type.\npackage hub\n\n// Server does everything.\ntype Server struct{ n int }\n")
	b.WriteString("package hub\n")
	for i := range typeMethodLimit + 2 {
		out := &a
		if i%2 == 1 {
			out = &b
		}
		fmt.Fprintf(out, "\nfunc (s *Server) M%02d() int { return s.n }\n", i)
	}
	write("hub/a.go", a.String())
	write("hub/b.go", b.String())

	part := func(name string) string {
		var s strings.Builder
		fmt.Fprintf(&s, "\n// %s is one concern.\nfunc %s() int {\n\tn := 0\n", name, name)
		for range cohesionPartLines {
			s.WriteString("\tn++\n")
		}
		s.WriteString("\treturn n\n}\n")
		return s.String()
	}
	write("mixed/doc.go", "// Package mixed holds two concerns.\npackage mixed\n")
	write("mixed/a.go", "package mixed\n"+part("Billing"))
	write("mixed/b.go", "package mixed\n"+part("Retry"))

	glued := func(name string) string {
		return strings.Replace(part(name), "\tn := 0\n", "\tvar b Builder\n\t_ = b\n\tn := 0\n", 1)
	}
	write("glued/doc.go", "// Package glued holds two concerns and an alias.\npackage glued\n\nimport \"strings\"\n\n// Builder stands for strings.Builder.\ntype Builder = strings.Builder\n")
	write("glued/a.go", "package glued\n"+glued("Billing"))
	write("glued/b.go", "package glued\n"+glued("Retry"))

	var big strings.Builder
	const fileLineLimit = limits.DefaultFileLines
	big.WriteString("// Package big has one long file.\npackage big\n\nimport \"strings\"\n\nvar _ = strings.ToUpper\n\n// Rows is data.\nvar Rows = []int{\n")
	for i := range fileLineLimit {
		fmt.Fprintf(&big, "\t%d,\n", i)
	}
	big.WriteString("}\n\n// Count counts rows.\nfunc Count() int { return len(Rows) }\n")
	write("big/big.go", big.String())

	pkgs, err := Load(t.Context(), root, []string{"./..."})
	require.NoError(t, err)
	findings, err := Run(pkgs, []string{checkGodType, checkPackageCohesion, checkLargeFile, checkPackageContract})
	require.NoError(t, err)
	var got []string
	for _, f := range findings {
		got = append(got, fmt.Sprintf("%s %s=%d", f.Check, f.BaselineKey(), f.Count()))
	}
	require.ElementsMatch(t, []string{
		"god-type hub: Server=2",
		"package-cohesion mixed=1",
		"package-cohesion glued=1",
		"large-file big/big.go=3",
	}, got)

	configured := limits.Config{FileLines: fileLineLimit + 100}
	findings, err = RunWithLimits(pkgs, []string{checkLargeFile}, configured)
	require.NoError(t, err)
	require.Empty(t, findings, "the project-wide file limit applies")
	configured.Paths = []limits.PathConfig{{Path: "big/", PathConfigValues: limits.PathConfigValues{FileLines: fileLineLimit}}}
	findings, err = RunWithLimits(pkgs, []string{checkLargeFile}, configured)
	require.NoError(t, err)
	require.Len(t, findings, 1, "the more specific path limit overrides the default")

	configured = limits.Config{Paths: []limits.PathConfig{{Path: "mixed/", PathConfigValues: limits.PathConfigValues{CohesionParts: 3}}}}
	findings, err = RunWithLimits(pkgs, []string{checkPackageCohesion}, configured)
	require.NoError(t, err)
	require.Len(t, findings, 1)
	require.Equal(t, "glued", findings[0].BaselineKey())
}

// TestPackageCohesionCountsMethodsWithTheirReceiverType proves a 59-line
// method and its one-line type form a 60-line component. A separate
// 60-line function makes the finding depend on receiver ownership.
func TestPackageCohesionCountsMethodsWithTheirReceiverType(t *testing.T) {
	root := t.TempDir()
	for file, contents := range map[string]string{
		"go.mod":  "module example.test/receiver\n\ngo 1.24\n",
		"type.go": "package receiver\ntype Thing struct{}\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, file), []byte(contents), 0o600))
	}

	var source strings.Builder
	source.WriteString("package receiver\nfunc (t *Thing) Method() {\n")
	for range 57 {
		source.WriteString("\t_ = t\n")
	}
	source.WriteString("}\n\nfunc helper() {\n")
	for range 58 {
		source.WriteString("\t_ = 0\n")
	}
	source.WriteString("}\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "parts.go"), []byte(source.String()), 0o600))

	pkgs, err := Load(t.Context(), root, []string{"."})
	require.NoError(t, err)
	findings, err := Run(pkgs, []string{"package-cohesion"})
	require.NoError(t, err)
	require.Len(t, findings, 1)
	require.Equal(t, checkPackageCohesion, findings[0].Check)
}

func TestPackageCohesionAcceptanceIncludesSixtyAndExcludesFiftyNineLines(t *testing.T) {
	pkgs, err := Load(t.Context(), repoRoot, []string{
		"./go/testdata/acceptance/go.architecture.package-cohesion/bad/boundary",
		"./go/testdata/acceptance/go.architecture.package-cohesion/good/boundary",
	})
	require.NoError(t, err)
	findings, err := Run(pkgs, []string{"package-cohesion"})
	require.NoError(t, err)
	require.Len(t, findings, 1)
	require.Equal(t, "go/testdata/acceptance/go.architecture.package-cohesion/bad/boundary/parts.go", findings[0].File)
	require.Contains(t, findings[0].Message, "Billing (60 lines); Retry (60 lines)")
}
