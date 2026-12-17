//! One check's run over the audit root, and the `truss-result/v1` artifact
//! the audit assembles from them, in the shape every producer shares: the
//! gate, `overtruss report` and the map bundles read it without an adapter.

use crate::catalog::Truss;
use overtruss_core::baseline::Allowance;
use overtruss_core::catalog::Finding;
use overtruss_core::result::{
    Exclusion, Kind, Metrics, Outcome, Point, Producer, RatchetBaseline, Scope, Site, Status,
    TrussResult,
};
use overtruss_core::run::Mode;
use std::collections::{BTreeMap, BTreeSet};
use std::fmt::Write;

/// One truss and what its check concluded over the audit root. A run can
/// hold findings and an error at once: a file that fails to parse leaves
/// the outcome not run while the findings of the files that did parse stay
/// visible, the way the JVM and TypeScript frontends report a partial run.
pub struct Run {
    pub truss: Truss,
    pub findings: Vec<Finding>,
    /// Why the check could not run over the whole root, when it could not.
    pub error: Option<String>,
    /// The configuration key the check needs when the project gave none. The
    /// outcome is not run, and the audit still succeeds: the project has not
    /// asked for this check.
    pub needs_config: Option<String>,
    /// The truss's baseline, when the audit root records one.
    pub allowance: Option<Allowance>,
}

impl Run {
    /// A truss with a recorded baseline is a ratchet; any other is observed.
    pub fn mode(&self) -> Mode {
        if self.allowance.is_some() {
            Mode::Ratchet
        } else {
            Mode::Observe
        }
    }
}

/// The outcome of one run: its findings clustered by the directory that
/// holds them — kept even when the run was partial — or, beside them, why
/// the check could not run.
pub fn outcome(run: &Run) -> Outcome {
    outcome_by(run, |file| match file.rsplit_once('/') {
        Some((directory, _)) => directory,
        None => ".",
    })
}

/// The outcome of one run with sites clustered by `label_of` over each
/// finding's root-relative file path.
pub fn outcome_by<'a>(run: &'a Run, label_of: impl Fn(&'a str) -> &'a str) -> Outcome {
    let mut sites: BTreeMap<&str, (usize, BTreeSet<&str>)> = BTreeMap::new();
    for finding in &run.findings {
        let file = finding.file.as_deref().unwrap_or_default();
        let label = label_of(file);
        let site = sites.entry(label).or_default();
        site.0 += 1;
        site.1.insert(file);
    }
    Outcome {
        truss_code: run.truss.code().to_owned(),
        status: if run.error.is_some() || run.needs_config.is_some() {
            Status::NotRun
        } else if run.findings.is_empty() {
            Status::Pass
        } else {
            Status::Violation
        },
        existing_count: run.findings.len(),
        sites: sites
            .into_iter()
            .map(|(label, (count, files))| Site {
                label: label.to_owned(),
                count,
                files: files.into_iter().map(str::to_owned).collect(),
            })
            .collect(),
        detail: run.error.clone().unwrap_or_else(|| {
            run.needs_config
                .as_ref()
                .map(|key| format!("needs {key}"))
                .unwrap_or_default()
        }),
        // An audit counts all of a ratchet's debt, as the Go CLI's does, and
        // says which baseline it read.
        ratchet_baseline: run
            .allowance
            .as_ref()
            .map(|allowance| match &allowance.baseline {
                Ok(recorded) => RatchetBaseline {
                    entries: Some(recorded.entries()),
                    error: None,
                },
                Err(error) => RatchetBaseline {
                    entries: None,
                    error: Some(error.clone()),
                },
            }),
    }
}

/// The `truss-result/v1` artifact of an audit over `runs`.
pub fn result(runs: &[Run], skipped: &[String], version: &str, metrics: &Metrics) -> TrussResult {
    result_by(runs, skipped, version, metrics, outcome)
}

/// The `truss-result/v1` artifact with sites keyed by file path, matching
/// the file-level unit IDs in an `overtruss/map/v1` bundle.
pub fn result_by_file(
    runs: &[Run],
    skipped: &[String],
    version: &str,
    metrics: &Metrics,
) -> TrussResult {
    result_by(runs, skipped, version, metrics, |run| {
        outcome_by(run, |file| if file.is_empty() { "." } else { file })
    })
}

fn result_by(
    runs: &[Run],
    skipped: &[String],
    version: &str,
    metrics: &Metrics,
    to_outcome: impl Fn(&Run) -> Outcome,
) -> TrussResult {
    TrussResult {
        schema: TrussResult::SCHEMA.to_owned(),
        registry_digest: None,
        head_commit: None,
        tree_dirty: None,
        point: Point::Nightly,
        kind: Kind::Audit,
        scope: Scope { whole: true },
        producer: Producer {
            tool: "overtruss-web".to_owned(),
            version: version.to_owned(),
        },
        outcomes: runs.iter().map(to_outcome).collect(),
        excluded: exclusions(runs, skipped),
        metrics: metrics.clone(),
    }
}

/// One exclusion per truss when the root holds regions extraction does
/// not read: the region is named, so the shared pages' measurement gaps
/// say what the artifact does not cover and why. Findings from the rest
/// of the tree stand beside them.
fn exclusions(runs: &[Run], skipped: &[String]) -> Vec<Exclusion> {
    if skipped.is_empty() {
        return Vec::new();
    }
    let mut reason = String::from("unscanned template composition: ");
    reason.push_str(&skipped.join("; "));
    runs.iter()
        .map(|run| Exclusion {
            truss_code: run.truss.code().to_owned(),
            reason: reason.clone(),
        })
        .collect()
}

/// The text inventory an audit prints, laid out like the other producers'.
pub fn inventory(root: &str, runs: &[Run], skipped: &[String]) -> String {
    let outcomes: Vec<_> = runs.iter().map(outcome).collect();
    let count = |status| outcomes.iter().filter(|o| o.status == status).count();
    let mut out = String::new();
    let _ = writeln!(out, "truss audit: {root}");
    let _ = writeln!(out, "  registry  built-in catalog, {} trusses", runs.len());
    let _ = writeln!(out, "  scope     whole audit root");
    let _ = writeln!(
        out,
        "  result    {} audited: {} with findings, {} clean, {} not run",
        runs.len(),
        count(Status::Violation),
        count(Status::Pass),
        count(Status::NotRun),
    );
    let width = runs
        .iter()
        .map(|run| run.truss.code().len())
        .max()
        .unwrap_or(0);
    let mut found: Vec<_> = runs
        .iter()
        .zip(&outcomes)
        .filter(|(_, outcome)| outcome.status == Status::Violation)
        .collect();
    found.sort_by_key(|(_, outcome)| std::cmp::Reverse(outcome.existing_count));
    if !found.is_empty() {
        let _ = writeln!(
            out,
            "\nFINDINGS (mode is how the registry enforces the rule)"
        );
        let _ = writeln!(
            out,
            "  {:<26}  {:<width$} {:<8} RULE",
            "COUNT", "TRUSS", "MODE"
        );
    }
    for (run, outcome) in found {
        let _ = writeln!(
            out,
            "  {:<26}  {:<width$} {:<8} {}",
            outcome.existing_count,
            outcome.truss_code,
            run.mode().name(),
            run.truss.title()
        );
        let sites: Vec<_> = outcome
            .sites
            .iter()
            .map(|site| format!("{} {}", site.label, site.count))
            .collect();
        if !sites.is_empty() {
            let _ = writeln!(out, "            where: {}", sites.join(", "));
        }
        if let Some(first) = run.findings.first() {
            let _ = writeln!(out, "            rule:  {}", run.truss.rule());
            let _ = writeln!(out, "            e.g.:  {first}");
            let _ = writeln!(out, "            fix:   {}", run.truss.fix());
        }
    }
    if !skipped.is_empty() {
        let _ = writeln!(
            out,
            "\nSKIPPED (regions the audit does not read, named in the artifact's exclusions)"
        );
        for note in skipped {
            let _ = writeln!(out, "  {note}");
        }
    }
    if count(Status::NotRun) > 0 {
        let _ = writeln!(out, "\nNOT RUN");
    }
    for outcome in outcomes.iter().filter(|o| o.status == Status::NotRun) {
        let _ = writeln!(out, "  {:<width$} {}", outcome.truss_code, outcome.detail);
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::Config;
    use crate::css;
    use overtruss_core::baseline::{self, Baseline, Counts};

    const SCALE: &str = r#"{"font-sizes": ["16px"], "font-weights": [400, 600]}"#;

    fn run(findings: Vec<Finding>) -> Run {
        Run {
            truss: Truss::TypeScale,
            findings,
            error: None,
            needs_config: None,
            allowance: None,
        }
    }

    fn scanned(source: &str) -> Vec<css::SlotFinding> {
        css::scan_tree(
            &[("styles/site.css".to_owned(), source.to_owned())],
            &Config::parse(SCALE).unwrap(),
        )
        .unwrap()
    }

    /// The findings of one scan split by the truss that owns each slot.
    fn partition(source: &str) -> Vec<Run> {
        let findings = scanned(source);
        Truss::ALL
            .into_iter()
            .map(|truss| {
                let outcome: Vec<_> = findings
                    .iter()
                    .filter(|slot| slot.truss == truss)
                    .map(|slot| slot.finding.clone())
                    .collect();
                run(outcome)
            })
            .collect()
    }

    #[test]
    fn an_audit_of_findings_is_violation_with_directory_sites() {
        let runs = partition(".a { font-size: 19px; font-weight: 550; }");
        let outcomes: Vec<_> = runs.iter().map(outcome).collect();
        assert_eq!(outcomes[0].status, Status::Violation);
        assert_eq!(outcomes[0].existing_count, 1);
        assert_eq!(outcomes[1].status, Status::Violation);
        let site = &outcomes[0].sites[0];
        assert_eq!(site.label, "styles");
        assert_eq!(site.files, ["styles/site.css"]);
    }

    #[test]
    fn a_clean_check_passes_with_no_sites() {
        let outcome = outcome(&run(Vec::new()));
        assert_eq!(outcome.status, Status::Pass);
        assert!(outcome.sites.is_empty());
        assert!(outcome.ratchet_baseline.is_none());
    }

    #[test]
    fn a_check_that_could_not_run_is_not_run() {
        let run = Run {
            truss: Truss::TypeScale,
            findings: Vec::new(),
            error: Some("site.css: parse error".to_owned()),
            needs_config: None,
            allowance: None,
        };
        let outcome = outcome(&run);
        assert_eq!(outcome.status, Status::NotRun);
        assert_eq!(outcome.detail, "site.css: parse error");
        assert_eq!(outcome.existing_count, 0);
        assert!(outcome.sites.is_empty());
    }

    /// The partial shape the JVM and TypeScript frontends report: a file
    /// that failed to parse leaves the outcome not run and names the file,
    /// while the findings of the files that parsed stay visible.
    #[test]
    fn a_partial_run_is_not_run_and_retains_its_findings() {
        let run = Run {
            truss: Truss::TokensDefined,
            findings: run(Vec::new())
                .findings
                .into_iter()
                .chain([Finding {
                    file: Some("src/Card.tsx".to_owned()),
                    line: 2,
                    text: "src/Card.tsx var(--x) resolves to no definition".to_owned(),
                    module: None,
                    key: Some("src/Card.tsx var(--x)".to_owned()),
                }])
                .collect(),
            error: Some("src/broken.ts: expected ';'.".to_owned()),
            needs_config: None,
            allowance: None,
        };
        let outcome = outcome(&run);
        assert_eq!(outcome.status, Status::NotRun);
        assert_eq!(outcome.detail, "src/broken.ts: expected ';'.");
        assert_eq!(outcome.existing_count, 1);
        assert_eq!(outcome.sites[0].files, ["src/Card.tsx"]);
    }

    #[test]
    fn the_result_carries_the_shared_schema_and_producer() {
        let metrics = Metrics {
            started_at: "now".to_owned(),
            total_ms: 1,
            workers: Vec::new(),
        };
        let artifact = result(
            &partition(".a { font-size: 19px; }"),
            &[],
            "v0.1.0",
            &metrics,
        );
        assert_eq!(artifact.schema, "truss-result/v1");
        assert_eq!(artifact.producer.tool, "overtruss-web");
        assert_eq!(artifact.outcomes.len(), Truss::ALL.len());
        assert!(artifact.excluded.is_empty());
    }

    /// A skipped region is named in the artifact's exclusions, one entry
    /// per truss, so the shared pages' measurement gaps say what the run
    /// does not cover and why.
    #[test]
    fn a_skipped_region_is_an_exclusion_with_a_reason() {
        let metrics = Metrics {
            started_at: "now".to_owned(),
            total_ms: 1,
            workers: Vec::new(),
        };
        let artifact = result(
            &partition(".a { font-size: 19px; }"),
            &["cmd/pages/layout.html:10 template composition".to_owned()],
            "v0.1.0",
            &metrics,
        );
        assert_eq!(artifact.excluded.len(), artifact.outcomes.len());
        assert!(
            artifact
                .excluded
                .iter()
                .all(|excluded| excluded.reason.contains("layout.html:10"))
        );
    }

    #[test]
    fn the_allowance_flows_into_the_outcome() {
        let baseline = Baseline::parse("1 styles/site.css font-size:19px\n").unwrap();
        let run = Run {
            truss: Truss::TypeScale,
            findings: scanned(".a { font-size: 19px; }")
                .into_iter()
                .map(|slot| slot.finding)
                .collect(),
            error: None,
            needs_config: None,
            allowance: Some(Allowance {
                path: "truss/baselines/css.design.type-scale.txt".to_owned(),
                baseline: Ok(baseline),
            }),
        };
        let outcome = outcome(&run);
        let recorded = outcome.ratchet_baseline.unwrap();
        assert_eq!(recorded.entries, Some(1));
        assert_eq!(run.mode().name(), "ratchet");
    }

    #[test]
    fn the_inventory_names_the_findings_and_their_sites() {
        let runs = partition(".a { font-size: 19px; font-weight: 550; }");
        let text = inventory("example", &runs, &[]);
        assert!(text.contains("truss audit: example"), "{text}");
        assert!(
            text.contains("23 audited: 2 with findings, 21 clean, 0 not run"),
            "{text}"
        );
        assert!(text.contains("css.design.type-scale"), "{text}");
        assert!(text.contains("where: styles 1"), "{text}");
        assert!(
            text.contains("e.g.:  font-size 19px is not in the declared type scale"),
            "{text}"
        );
    }

    /// A first baseline records any count, in the shape every producer
    /// shares: the header names the code, the rows carry the keys.
    #[test]
    fn a_recorded_baseline_holds_the_shared_format() {
        let counts = Counts::from([
            ("site.css font-size:19px".to_owned(), 1),
            ("site.css font-weight:550".to_owned(), 2),
        ]);
        let text = baseline_text(Truss::TypeScale, &counts);
        assert!(text.starts_with("# css.design.type-scale: "), "{text}");
        assert!(text.contains("1 site.css font-size:19px"), "{text}");
        assert!(text.contains("2 site.css font-weight:550"), "{text}");
        assert_eq!(Baseline::parse(&text).unwrap().total(), 3);
    }

    fn baseline_text(truss: Truss, counts: &Counts) -> String {
        baseline::record(
            "overtruss-web",
            &baseline::Words {
                code: truss.code(),
                title: truss.title(),
                rule: truss.rule(),
            },
            counts,
            None,
            None,
            "now",
        )
        .unwrap()
    }

    /// The check-path ratchet semantics over web keys, through the shared
    /// core: a key measured at its allowance passes.
    #[test]
    fn a_count_at_its_allowance_passes() {
        let baseline = Baseline::parse("1 styles/site.css font-size:19px\n").unwrap();
        let findings = scanned(".a { font-size: 19px; }")
            .into_iter()
            .map(|slot| slot.finding)
            .collect::<Vec<_>>();
        let verdict = baseline.judge(&findings, "truss/baselines/css.design.type-scale.txt");
        assert!(verdict.rows.is_empty());
        assert!(verdict.stale.is_empty());
    }

    /// A rise fails, names the key, and prints that key's findings.
    #[test]
    fn a_rise_fails_with_the_key_named() {
        let baseline = Baseline::parse("1 styles/site.css font-size:19px\n").unwrap();
        let findings = scanned(".a { font-size: 19px; } .b { font-size: 19px; }")
            .into_iter()
            .map(|slot| slot.finding)
            .collect::<Vec<_>>();
        let verdict = baseline.judge(&findings, "truss/baselines/css.design.type-scale.txt");
        assert_eq!(
            verdict.rows,
            [
                "font-size 19px is not in the declared type scale",
                "font-size 19px is not in the declared type scale",
                "styles/site.css font-size:19px: 2 measured, 1 allowed by truss/baselines/css.design.type-scale.txt",
            ]
        );
    }

    /// A key measured below its row is stale and still passes.
    #[test]
    fn a_shrunken_key_is_stale_and_passes() {
        let baseline = Baseline::parse("3 styles/site.css font-size:19px\n").unwrap();
        let findings = scanned(".a { font-size: 19px; }")
            .into_iter()
            .map(|slot| slot.finding)
            .collect::<Vec<_>>();
        let verdict = baseline.judge(&findings, "truss/baselines/css.design.type-scale.txt");
        assert!(verdict.rows.is_empty());
        assert_eq!(
            verdict.stale,
            ["styles/site.css font-size:19px: now 1, baseline says 3"]
        );
    }

    /// Recording against a previous baseline refuses growth without a
    /// reason, exactly as core defines it, and keeps an explained rise in
    /// the header the next recording preserves.
    #[test]
    fn recording_refuses_growth_without_a_reason() {
        let previous = Baseline::parse("1 styles/site.css font-size:19px\n").unwrap();
        let counts = Counts::from([("styles/site.css font-size:19px".to_owned(), 2)]);
        let refused = baseline::record(
            "overtruss-web",
            &Truss::TypeScale.words(),
            &counts,
            Some(&previous),
            None,
            "now",
        );
        let error = refused.unwrap_err();
        assert!(error.contains("nothing was written"), "{error}");
        assert!(
            error.contains("styles/site.css font-size:19px: 2, allowed 1"),
            "{error}"
        );
        let recorded = baseline::record(
            "overtruss-web",
            &Truss::TypeScale.words(),
            &counts,
            Some(&previous),
            Some("a size joined the scale; owner decided"),
            "2026-12-03T00:00:00Z",
        )
        .unwrap();
        assert!(
            recorded
                .lines()
                .any(|line| line.starts_with("# Grown at 2026-12-03T00:00:00Z")),
            "{recorded}"
        );
        // The recorded file parses again and holds the debt.
        let reread = Baseline::parse(&recorded).unwrap();
        assert_eq!(reread.total(), 2);
    }
}
