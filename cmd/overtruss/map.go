package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/truss"
)

type mapRule struct {
	engine.Truss
	Status        string
	Outcome       engine.TrussOutcome
	Lines         []scan.Finding
	Allowed       int
	Growth, Stale []string
}

type packageFinding struct {
	Code  engine.Code
	Title string
	Count int
}

type mapPage struct {
	Sites                  map[string][]packageFinding
	Graph                  scan.DependencyGraph
	Structure              map[string]typed.PackageStructure
	Rules                  []mapRule
	Audit                  *engine.Result
	Manual                 string
	Registry               string
	Clean, Findings, Other int
}

func mapCmdWithConfig(ctx context.Context, stdout, stderr io.Writer, args []string, config processConfig) int {
	flags := flag.NewFlagSet("map", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var rf runFlags
	rf.register(flags, ".overtruss/map.html", config)
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 || rf.out == "" {
		say(stderr, "usage: overtruss map [--root DIR] [--registry FILE] [--coverage FILE] [--out FILE]\n")
		return exitCommandError
	}
	src, err := rf.loadRegistry()
	if err != nil {
		return fail(err)
	}
	b := rf.bindings(ctx, src.reg)
	tree, err := b.tree()
	if err != nil {
		return fail(err)
	}
	if tree.Module == "" {
		return fail(errors.New("map requires a Go module root"))
	}
	page := mapPage{Graph: tree.DependencyGraph(), Registry: src.label, Structure: map[string]typed.PackageStructure{}, Manual: string(truss.Manual())}
	tallies := map[engine.Code]tally{}
	var mu sync.Mutex
	b.record = func(id engine.Code, t tally) {
		mu.Lock()
		defer mu.Unlock()
		tallies[id] = t
	}
	b.describe = func(pkgs []*typed.Package) {
		for _, pkg := range pkgs {
			page.Structure[pkg.Dir] = typed.Structure(pkg)
		}
	}
	res, err := runAudit(ctx, stderr, rf, src, engine.Scope{Whole: true}, b)
	if res == nil {
		return fail(err)
	}
	if err != nil {
		say(stderr, "%v\n", err)
	}
	page.Audit = res
	page.collectRules(rf.root, src.reg, tallies)
	file := rf.inRoot(rf.out)
	if err := page.write(file); err != nil {
		return fail(err)
	}
	say(stdout, "overtruss: %d trusses, %d with findings; map written to %s\n", len(page.Rules), page.Findings, file)
	return auditExit(res)
}

func (page *mapPage) collectRules(root string, reg *engine.Registry, tallies map[engine.Code]tally) {
	page.Sites = make(map[string][]packageFinding)
	outcomes := map[engine.Code]engine.TrussOutcome{}
	reasons := map[engine.Code]string{}
	for _, o := range page.Audit.Outcomes {
		outcomes[o.TrussCode] = o
	}
	for _, e := range page.Audit.Excluded {
		reasons[e.TrussCode] = e.Reason
	}
	for _, p := range reg.Trusses {
		o, measured := outcomes[p.ID]
		if !measured {
			o.Status = engine.StatusNotRun
		}
		t := tallies[p.ID]
		r := mapRule{Truss: p, Outcome: o, Lines: t.lines}
		switch o.Status {
		case engine.StatusPass:
			r.Status = "Clean"
			page.Clean++
		case engine.StatusViolation:
			r.Status = "Findings"
			page.Findings++
		case engine.StatusNotRun:
			r.Status = "Not measured"
			if p.Mode == engine.ModeReview {
				r.Status = "Review required"
			}
			if reason := reasons[p.ID]; reason != "" {
				r.Outcome.Detail = reason
			}
			page.Other++
		default:
			r.Status = "Not measured"
			r.Outcome.Detail = "unknown outcome status: " + string(o.Status)
			page.Other++
		}
		if o.RatchetBaseline != nil && o.RatchetBaseline.Error == "" {
			base, err := readBaseline(root, p.Baseline)
			if err != nil {
				r.Outcome.RatchetBaseline.Error = err.Error()
			} else {
				r.Allowed, r.Growth, r.Stale = base.Total(), base.Grown(t.counts), base.Stale(t.counts)
			}
		}
		for _, site := range o.Sites {
			page.Sites[site.Label] = append(page.Sites[site.Label], packageFinding{Code: p.ID, Title: p.Title, Count: site.Count})
		}
		page.Rules = append(page.Rules, r)
	}
}

func (page *mapPage) write(file string) error {
	t, err := reportTemplate(nil, "pages/map.html", "pages/map.css", "pages/map.js")
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err = t.Execute(&buf, page); err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err = os.MkdirAll(dir, privateDirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".map-*.html")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, writeErr := buf.WriteTo(tmp)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), file)
}
