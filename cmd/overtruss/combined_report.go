package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/jrepp/overtruss/internal/engine"
)

// Keep each input intact: audits can use different registries, scopes and commits.
type auditInput struct {
	Source string          `json:"source"`
	Audit  json.RawMessage `json:"audit"`
	result engine.Result
}

func loadAuditInput(path string) (auditInput, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return auditInput{}, err
	}
	in := auditInput{Source: path, Audit: data}
	if err := json.Unmarshal(data, &in.result); err != nil {
		return in, err
	}
	result := in.result
	if result.Schema != engine.ResultSchema || result.Kind != engine.KindAudit {
		return in, errors.New("expected a truss-result/v1 audit")
	}
	if result.Producer.Tool == "" || !result.Point.Valid() || result.Outcomes == nil {
		return in, errors.New("missing producer, point or outcomes")
	}
	for _, o := range result.Outcomes {
		if !o.Status.Valid() || o.TrussCode == "" || o.ExistingCount < 0 || o.NewCount < 0 {
			return in, fmt.Errorf("invalid outcome for %q", o.TrussCode)
		}
	}
	return in, nil
}

func combinedReportCmd(stdout, stderr io.Writer, args []string) int {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "emit the combined report with all original audit evidence")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() == 0 {
		say(stderr, "usage: overtruss report [--json] AUDIT.json ...\n")
		return exitCommandError
	}
	var inputs []auditInput
	exit := 0
	for _, path := range flags.Args() {
		input, err := loadAuditInput(path)
		if err != nil {
			say(stderr, "overtruss: %s: %v\n", path, err)
			return exitCommandError
		}
		inputs = append(inputs, input)
		if auditExit(&input.result) != 0 || len(input.result.Outcomes) == 0 {
			exit = 1
		}
	}
	if *asJSON {
		report := struct {
			Schema string       `json:"schema"`
			Inputs []auditInput `json:"inputs"`
		}{"overtruss/audit-report/v1", inputs}
		if err := emitJSON(stdout, "", report); err != nil {
			return fail(err)
		}
	} else {
		out := bufio.NewWriter(stdout)
		say(out, "OverTruss audit report · %d inputs\n", len(inputs))
		for _, in := range inputs {
			say(out, "\n%s · %s\n", reportField(in.Source), reportField(in.result.Producer.Tool))
			for _, o := range in.result.Outcomes {
				say(out, "  %s  %s  (%d findings)\n", reportField(string(o.TrussCode)), o.Status, o.ExistingCount+o.NewCount)
				if o.Detail != "" {
					say(out, "    %s\n", reportField(o.Detail))
				}
				for _, site := range o.Sites {
					say(out, "    %s  (%d)\n", reportField(site.Label), site.Count)
				}
			}
			for _, item := range in.result.Excluded {
				say(out, "  %s  excluded: %s\n", reportField(string(item.TrussCode)), reportField(item.Reason))
			}
		}
		if err := out.Flush(); err != nil {
			return fail(err)
		}
	}
	return exit
}
