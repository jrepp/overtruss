//! The Node.js checker CLI. It reads JavaScript and TypeScript sources with
//! the oxc parser the web frontend already pins, and shares the domain model
//! with the other producers through the core crate: findings are core
//! findings, baselines are core ratchets, and an audit emits the same
//! `truss-result/v1` artifact.

mod bundle;
mod catalog;
mod checks;
mod config;
mod facts;
mod tree;

use catalog::Truss;
use config::{CONFIG_NAME, Config};
use overtruss_core::baseline::{self, Allowance, Baseline};
use overtruss_core::cli;
use overtruss_core::result::{Metrics, Status, TrussResult, Worker, timestamp};
use overtruss_core::run::{self, Run};
use std::collections::BTreeSet;
use std::env;
use std::ffi::{OsStr, OsString};
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};
use std::time::{Instant, SystemTime, UNIX_EPOCH};

const TOOL: &str = "overtruss-node";
const BUNDLE_DEFAULT: &str = ".overtruss/map.json";
const USAGE: &str = "overtruss-node version | list | llms
overtruss-node check CODE ROOT [POLICY.json] | check --all ROOT
overtruss-node audit [--json] ROOT | map [--data FILE] ROOT
overtruss-node contract-extract ROOT [--service NAME]
overtruss-node baseline CODE ROOT [--grow-reason TEXT]";

fn main() -> ExitCode {
    match run(&env::args_os().skip(1).collect::<Vec<_>>()) {
        Ok(code) => code,
        Err(error) => {
            eprintln!("{TOOL}: {error}");
            ExitCode::from(2)
        }
    }
}

fn run(args: &[OsString]) -> Result<ExitCode, String> {
    let version = concat!("v", env!("CARGO_PKG_VERSION"));
    let words: Vec<_> = args.iter().map(|word| word.to_str()).collect();
    match words.as_slice() {
        [Some("version" | "--version")] => println!("{TOOL} {version}"),
        [Some("--help" | "-h")] => println!("{USAGE}"),
        [Some("llms")] => print!("{}", include_str!("../../../truss/llms.txt")),
        [Some("list")] => print!("{}", cli::format_list(&Truss::ALL)),
        [Some("check"), Some("--all"), Some(_)] => return check_all(Path::new(&args[2])),
        [Some("check"), Some(_), Some(_)] => return check(&args[1], Path::new(&args[2]), None),
        [Some("check"), Some(_), Some(_), Some(_)] => {
            return check(&args[1], Path::new(&args[2]), Some(Path::new(&args[3])));
        }
        [Some("contract-extract"), ..] => {
            let mut root: Option<PathBuf> = None;
            let mut service: Option<String> = None;
            let mut iter = args[1..].iter();
            while let Some(arg) = iter.next() {
                if arg == "--service" {
                    let s = iter.next().and_then(|v| v.to_str()).ok_or(USAGE)?;
                    service = Some(s.to_owned());
                } else if root.is_none() && arg.to_str().is_some_and(|w| !w.starts_with('-')) {
                    root = Some(PathBuf::from(arg));
                } else {
                    return Err(USAGE.into());
                }
            }
            return contract_extract(&root.ok_or(USAGE)?, service.as_deref());
        }
        [Some("baseline"), ..] => {
            let (positional, grow_reason) = cli::parse_baseline_args(&args[1..], USAGE)?;
            let [code, root] = positional.as_slice() else {
                return Err(USAGE.into());
            };
            return record_baseline(OsStr::new(code), Path::new(root), grow_reason.as_deref());
        }
        [Some("audit"), ..] => {
            let mut json = false;
            let mut root = None;
            for arg in &args[1..] {
                if arg == "--json" {
                    json = true;
                } else if root.is_none() && arg.to_str().is_some_and(|w| !w.starts_with('-')) {
                    root = Some(PathBuf::from(arg));
                } else {
                    return Err(USAGE.into());
                }
            }
            return audit(&root.ok_or(USAGE)?, json, version);
        }
        [Some("map"), ..] => {
            let mut data: Option<PathBuf> = None;
            let mut root: Option<PathBuf> = None;
            let mut iter = args[1..].iter();
            while let Some(arg) = iter.next() {
                if arg == "--data" {
                    data = Some(PathBuf::from(iter.next().ok_or(USAGE)?));
                } else if root.is_none() && arg.to_str().is_some_and(|w| !w.starts_with('-')) {
                    root = Some(PathBuf::from(arg));
                } else {
                    return Err(USAGE.into());
                }
            }
            return map(&root.ok_or(USAGE)?, data.as_deref(), version);
        }
        _ => return Err(USAGE.into()),
    }
    Ok(ExitCode::SUCCESS)
}

fn read_config(root: &Path) -> Result<Config, String> {
    match std::fs::read_to_string(root.join(CONFIG_NAME)) {
        Ok(text) => Config::parse(&text),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(Config::default()),
        Err(error) => Err(format!("{CONFIG_NAME}: {error}")),
    }
}

fn read_baseline(root: &Path, code: &str) -> Result<Option<Baseline>, String> {
    let relative = baseline::path(code);
    match std::fs::read_to_string(root.join(&relative)) {
        Ok(text) => Baseline::parse(&text)
            .map(Some)
            .map_err(|error| format!("baseline {relative}: {error}")),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(error) => Err(format!("baseline {relative}: {error}")),
    }
}

fn parse_truss(code: &OsStr) -> Result<Truss, String> {
    Truss::parse(code).ok_or_else(|| format!("unknown truss: {}", code.to_string_lossy()))
}

/// Runs one truss and holds it to its baseline when the root records one.
/// Exit 0 is clean, 1 is findings, 2 is invalid input: a bad config or
/// baseline, a source that does not parse, or a truss with no declaration
/// to check against.
fn check(code: &OsString, root: &Path, policy_file: Option<&Path>) -> Result<ExitCode, String> {
    let truss = parse_truss(code)?;
    let config = match policy_file {
        Some(path) => {
            if truss != Truss::RestrictedNamedImports {
                return Err(USAGE.into());
            }
            let text = std::fs::read_to_string(path)
                .map_err(|error| format!("{}: {error}", path.display()))?;
            Config::parse_restricted_policy(&text)?
        }
        None => read_config(root)?,
    };
    if let Some(reason) = checks::excluded(truss, &config) {
        return Err(format!("{} cannot run: {reason}", truss.code()));
    }
    let recorded = read_baseline(root, truss.code())?;
    let tree = tree::load(root, &config)?;
    let findings = checks::run(truss, &tree, &config);
    let rows = match &recorded {
        Some(recorded) => {
            recorded
                .judge(&findings, &baseline::path(truss.code()))
                .rows
        }
        None => findings.iter().map(|f| f.text.clone()).collect(),
    };
    for row in &rows {
        println!("{} {row}", truss.code());
    }
    for error in &tree.errors {
        eprintln!("{TOOL}: {error}");
    }
    Ok(if !tree.errors.is_empty() {
        ExitCode::from(2)
    } else if rows.is_empty() {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    })
}

/// Runs every applicable truss in one pass, holding each to its baseline when
/// the root records one. Trusses whose declaration is absent are skipped.
fn check_all(root: &Path) -> Result<ExitCode, String> {
    let config = read_config(root)?;
    let tree = tree::load(root, &config)?;
    let mut had_findings = false;
    for truss in Truss::ALL {
        if checks::excluded(truss, &config).is_some() {
            continue;
        }
        let recorded = read_baseline(root, truss.code())?;
        let findings = checks::run(truss, &tree, &config);
        let rows = match &recorded {
            Some(recorded) => {
                recorded
                    .judge(&findings, &baseline::path(truss.code()))
                    .rows
            }
            None => findings.iter().map(|f| f.text.clone()).collect(),
        };
        if !rows.is_empty() {
            had_findings = true;
            for row in &rows {
                println!("{} {row}", truss.code());
            }
        }
    }
    for error in &tree.errors {
        eprintln!("{TOOL}: {error}");
    }
    Ok(if !tree.errors.is_empty() {
        ExitCode::from(2)
    } else if had_findings {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    })
}

fn record_baseline(
    code: &OsStr,
    root: &Path,
    grow_reason: Option<&str>,
) -> Result<ExitCode, String> {
    let truss = parse_truss(code)?;
    let config = read_config(root)?;
    if let Some(reason) = checks::excluded(truss, &config) {
        return Err(format!("{} cannot run: {reason}", truss.code()));
    }
    let tree = tree::load(root, &config)?;
    if !tree.errors.is_empty() {
        return Err(format!(
            "recording refuses a partial scan; these sources did not parse: {}",
            tree.errors.join("; ")
        ));
    }
    let findings = checks::run(truss, &tree, &config);
    let previous = read_baseline(root, truss.code())?;
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    let text = baseline::record(
        TOOL,
        &truss.words(),
        &baseline::counts(&findings),
        previous.as_ref(),
        grow_reason,
        &timestamp(now.as_secs()),
    )?;
    let file = root.join(baseline::path(truss.code()));
    if let Some(directory) = file.parent() {
        std::fs::create_dir_all(directory)
            .map_err(|error| format!("creating {}: {error}", directory.display()))?;
    }
    std::fs::write(&file, text).map_err(|error| format!("writing {}: {error}", file.display()))?;
    println!(
        "{TOOL}: recorded {} findings in {}",
        findings.len(),
        file.display()
    );
    Ok(ExitCode::SUCCESS)
}

struct GitMeta {
    head_commit: String,
    committed: String,
    tree_dirty: bool,
}

fn git_meta(root: &Path) -> Option<GitMeta> {
    let head = Command::new("git")
        .args(["rev-parse", "HEAD"])
        .current_dir(root)
        .output()
        .ok()
        .filter(|o| o.status.success())
        .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_owned())
        .filter(|s| !s.is_empty())?;
    let committed = Command::new("git")
        .args(["show", "-s", "--format=%cI", "HEAD"])
        .current_dir(root)
        .output()
        .ok()
        .filter(|o| o.status.success())
        .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_owned())
        .filter(|s| !s.is_empty())?;
    let tree_dirty = Command::new("git")
        .args(["status", "--porcelain"])
        .current_dir(root)
        .output()
        .ok()
        .filter(|o| o.status.success())
        .map(|o| !String::from_utf8_lossy(&o.stdout).trim().is_empty())
        .unwrap_or(false);
    Some(GitMeta {
        head_commit: head,
        committed,
        tree_dirty,
    })
}

fn project_name(root: &Path) -> String {
    if let Ok(text) = std::fs::read_to_string(root.join("package.json"))
        && let Ok(value) = serde_json::from_str::<serde_json::Value>(&text)
        && let Some(name) = value
            .get("name")
            .and_then(|v| v.as_str())
            .map(str::trim)
            .filter(|s| !s.is_empty())
    {
        return name.to_owned();
    }
    root.canonicalize()
        .ok()
        .and_then(|p| p.file_name().map(|n| n.to_string_lossy().into_owned()))
        .or_else(|| root.file_name().map(|n| n.to_string_lossy().into_owned()))
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "project".to_owned())
}

fn allowance_at(root: &Path, code: &str) -> Option<Allowance> {
    let path = baseline::path(code);
    match read_baseline(root, code) {
        Ok(None) => None,
        Ok(Some(found)) => Some(Allowance {
            path,
            baseline: Ok(found),
        }),
        Err(error) => Some(Allowance {
            path,
            baseline: Err(error),
        }),
    }
}

struct AuditRun {
    tree: tree::Tree,
    runs: Vec<Run<Truss>>,
    result: TrussResult,
    committed: Option<String>,
}

fn collect_audit(root: &Path, version: &str) -> Result<AuditRun, String> {
    let started = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    let clock = Instant::now();
    let config = read_config(root)?;
    let tree = tree::load(root, &config)?;
    let load_ms = elapsed(clock);
    let partial = (!tree.errors.is_empty()).then(|| {
        format!(
            "{} sources did not parse, so the counts would be partial: {}",
            tree.errors.len(),
            tree.errors.join("; ")
        )
    });
    let mut runs = Vec::new();
    for truss in Truss::ALL {
        if let Some(reason) = checks::excluded(truss, &config) {
            runs.push(Run::excluded(truss, reason));
            continue;
        }
        let outcome = match &partial {
            Some(reason) => Err(reason.clone()),
            None => Ok(checks::run(truss, &tree, &config)),
        };
        runs.push(Run::from_result(
            truss,
            outcome,
            allowance_at(root, truss.code()),
        ));
    }
    let total_ms = elapsed(clock);
    let audited_count = runs.iter().filter(|r| r.excluded.is_none()).count();
    let metrics = Metrics {
        started_at: timestamp(started.as_secs()),
        total_ms,
        workers: vec![Worker {
            kind: "module-facts".to_owned(),
            ms: load_ms,
            trusses: audited_count,
        }],
    };
    let mut result = run::result(
        &runs,
        |finding| Some(finding.module.as_deref().unwrap_or(".")),
        TOOL,
        version,
        &metrics,
    );
    let committed = if let Some(meta) = git_meta(root) {
        result.head_commit = Some(meta.head_commit);
        result.tree_dirty = Some(meta.tree_dirty);
        Some(meta.committed)
    } else {
        None
    };
    Ok(AuditRun {
        tree,
        runs,
        result,
        committed,
    })
}

/// The inventory of every truss over evidence loaded once. An audit reports
/// and never blocks: it exits 1 only when a check could not run.
fn audit(root: &Path, json: bool, version: &str) -> Result<ExitCode, String> {
    let run = collect_audit(root, version)?;
    if json {
        let text = serde_json::to_string_pretty(&run.result).map_err(|error| error.to_string())?;
        println!("{text}");
    } else {
        print_inventory(root, &run.tree, &run.runs);
    }
    Ok(if run.runs.iter().any(Run::has_error) {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    })
}

/// Writes an `overtruss/map/v1` bundle for the root so `overtruss map --data`
/// can render interactive dependency layers, heatmaps, and run overlays.
fn map(root: &Path, data: Option<&Path>, version: &str) -> Result<ExitCode, String> {
    let run = collect_audit(root, version)?;
    let project = project_name(root);
    let had_errors = run.runs.iter().any(Run::has_error);
    let bundle = bundle::build(&project, &run.tree, &run.runs, run.result, run.committed);
    let out = data
        .map(Path::to_path_buf)
        .unwrap_or_else(|| root.join(BUNDLE_DEFAULT));
    if let Some(parent) = out.parent()
        && !parent.as_os_str().is_empty()
    {
        std::fs::create_dir_all(parent)
            .map_err(|error| format!("creating {}: {error}", parent.display()))?;
    }
    let text = serde_json::to_string_pretty(&bundle).map_err(|error| error.to_string())?;
    std::fs::write(&out, text).map_err(|error| format!("writing {}: {error}", out.display()))?;
    println!("{TOOL}: map bundle written to {}", out.display());
    Ok(if had_errors {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    })
}

fn elapsed(clock: Instant) -> u64 {
    u64::try_from(clock.elapsed().as_millis()).unwrap_or(u64::MAX)
}

fn contract_extract(root: &Path, service: Option<&str>) -> Result<ExitCode, String> {
    let config = read_config(root)?;
    let tree = tree::load(root, &config)?;
    if !tree.errors.is_empty() {
        for error in &tree.errors {
            eprintln!("{TOOL}: {error}");
        }
        return Ok(ExitCode::from(2));
    }
    let out = bundle::contract_observations(&tree, service);
    let text = serde_json::to_string_pretty(&out).map_err(|error| error.to_string())?;
    println!("{text}");
    Ok(ExitCode::SUCCESS)
}

fn print_inventory(root: &Path, tree: &tree::Tree, runs: &[Run<Truss>]) {
    let excluded: Vec<_> = runs.iter().filter(|r| r.excluded.is_some()).collect();
    let audited: Vec<_> = runs.iter().filter(|r| r.excluded.is_none()).collect();
    let outcomes: Vec<_> = audited
        .iter()
        .map(|r| run::outcome(r, |finding| Some(finding.module.as_deref().unwrap_or("."))))
        .collect();
    let count = |status| outcomes.iter().filter(|o| o.status == status).count();
    println!("truss audit: {}", root.display());
    println!("  registry  built-in catalog, {} trusses", Truss::ALL.len());
    println!(
        "  sources   {} JavaScript and TypeScript files",
        tree.files.len()
    );
    println!(
        "  result    {} audited: {} with findings, {} clean, {} not run; {} not applicable",
        audited.len(),
        count(Status::Violation),
        count(Status::Pass),
        count(Status::NotRun),
        excluded.len()
    );
    let mut found: Vec<_> = audited
        .iter()
        .zip(&outcomes)
        .filter(|(_, o)| o.status == Status::Violation)
        .collect();
    found.sort_by_key(|(_, o)| std::cmp::Reverse(o.existing_count));
    if !found.is_empty() {
        println!("\nFINDINGS");
        for (row, outcome) in found {
            let mode = if matches!(
                &row.allowance,
                Some(Allowance {
                    baseline: Ok(_),
                    ..
                })
            ) {
                "ratchet"
            } else {
                "observe"
            };
            println!(
                "  {:<5} {:<46} {mode:<8} {}",
                outcome.existing_count,
                row.truss.code(),
                row.truss.title()
            );
            let mut top: Vec<(&str, usize)> = outcome
                .sites
                .iter()
                .map(|s| (s.label.as_str(), s.count))
                .collect();
            top.sort_by(|a, b| b.1.cmp(&a.1).then(a.0.cmp(b.0)));
            let shown: Vec<String> = top
                .iter()
                .take(5)
                .map(|(l, c)| format!("{l} {c}"))
                .collect();
            let more = top.len().saturating_sub(5);
            println!(
                "        where: {}{}",
                shown.join(", "),
                if more > 0 {
                    format!(", and {more} more")
                } else {
                    String::new()
                }
            );
            if let Some(first) = row.findings.first() {
                println!("        e.g.:  {}", first.text);
            }
            println!("        fix:   {}", row.truss.fix());
        }
    }
    let clean_rows: Vec<_> = audited
        .iter()
        .zip(&outcomes)
        .filter(|(_, o)| o.status == Status::Pass)
        .collect();
    if !clean_rows.is_empty() {
        println!("\nCLEAN");
        for (row, _) in clean_rows {
            println!("  {}", row.truss.code());
        }
    }
    let failed: Vec<_> = audited
        .iter()
        .zip(&outcomes)
        .filter(|(_, o)| o.status == Status::NotRun)
        .collect();
    if !failed.is_empty() {
        println!("\nNOT RUN");
        for (row, outcome) in failed {
            println!("  {} {}", row.truss.code(), outcome.detail);
        }
    }
    if !excluded.is_empty() {
        println!("\nNOT APPLICABLE");
        for row in excluded {
            println!(
                "  {:<46} {}",
                row.truss.code(),
                row.excluded.as_deref().unwrap_or_default()
            );
        }
    }
    let families: BTreeSet<&str> = Truss::ALL.iter().map(|t| t.family()).collect();
    println!(
        "\nnext: --json prints the truss-result/v1 artifact; families: {}",
        families.into_iter().collect::<Vec<_>>().join(", ")
    );
}
