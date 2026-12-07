//! The web checker CLI. The checks share the domain model with the other
//! producers through the core crate: their findings are core findings, their
//! baselines are core ratchets, and their audits assemble the same
//! `truss-result/v1` artifact.

mod audit;
mod catalog;
mod config;
mod css;
mod js;
mod names;
mod tokens;

use catalog::Truss;
use config::{CONFIG_NAME, Config};
use overtruss_core::baseline::{self, Allowance, Baseline};
use overtruss_core::result::Metrics;
use std::env;
use std::ffi::{OsStr, OsString};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

const USAGE: &str = "overtruss-web version | list
overtruss-web check CODE ROOT | audit [--json] ROOT";

fn main() -> ExitCode {
    match run(&env::args_os().skip(1).collect::<Vec<_>>()) {
        Ok(code) => code,
        Err(error) => {
            eprintln!("overtruss-web: {error}");
            ExitCode::from(2)
        }
    }
}

fn run(args: &[OsString]) -> Result<ExitCode, String> {
    let version = concat!("v", env!("CARGO_PKG_VERSION"));
    let words: Vec<_> = args.iter().map(|word| word.to_str()).collect();
    match words.as_slice() {
        [Some("version" | "--version")] => println!("overtruss-web {version}"),
        [Some("--help" | "-h")] => println!("{USAGE}"),
        [Some("list")] => {
            for truss in Truss::ALL {
                println!("{}  {}", truss.code(), truss.title());
            }
        }
        [Some("check"), Some(_), Some(_)] => {
            return check(&args[1], Path::new(&args[2]));
        }
        [Some("check"), ..] => return Err(USAGE.into()),
        [Some("audit"), ..] => {
            let mut json = false;
            let mut root = None;
            for arg in args.iter().skip(1) {
                if arg == "--json" {
                    json = true;
                } else if root.is_none() && arg.to_str().is_some_and(|word| !word.starts_with('-'))
                {
                    root = Some(PathBuf::from(arg));
                } else {
                    return Err(USAGE.into());
                }
            }
            let root = root.ok_or(USAGE)?;
            return audit(&root, json, version);
        }
        _ => return Err(USAGE.into()),
    }
    Ok(ExitCode::SUCCESS)
}

/// Runs one truss over the audit root and holds it to its baseline when the
/// root records one. Exit 0 is clean, 1 is findings, 2 is an input or
/// config error: a source file that does not parse, or a malformed
/// baseline. A file that fails to parse leaves the token check unable to
/// answer, so its run reports the file on stderr, keeps the findings of
/// the files that parsed, and exits 2.
fn check(code: &OsString, root: &Path) -> Result<ExitCode, String> {
    let truss =
        Truss::parse(code).ok_or_else(|| format!("unknown truss: {}", code.to_string_lossy()))?;
    let config = read_config(root)?;
    if !truss.takes_baseline() {
        // A structural check takes no baseline; a recorded one is invalid
        // input, not a ratchet the check is held to.
        read_baseline(root, truss.code())?;
        let scanned = tokens::scan(&sheets(root)?, &scripts(root)?, &config);
        for finding in &scanned.findings {
            println!("{} {finding}", truss.code());
        }
        for error in &scanned.errors {
            eprintln!("overtruss-web: {error}");
        }
        return Ok(if !scanned.errors.is_empty() {
            ExitCode::from(2)
        } else if scanned.findings.is_empty() {
            ExitCode::SUCCESS
        } else {
            ExitCode::from(1)
        });
    }
    let sheets = sheets(root)?;
    let findings = scan(&sheets, &config)?;
    let findings: Vec<_> = findings
        .into_iter()
        .filter(|slot| slot.truss == truss)
        .map(|slot| slot.finding)
        .collect();
    let mut notes = Vec::new();
    let rows = match read_baseline(root, truss.code())? {
        None => findings.iter().map(|f| f.text.clone()).collect(),
        Some(recorded) => {
            let verdict = recorded.judge(&findings, &baseline::path(truss.code()));
            notes.extend(verdict.stale.into_iter().map(|stale| {
                format!(
                    "overtruss-web: {} baseline is stale at {stale}; record the lower count to raise it",
                    truss.code()
                )
            }));
            verdict.rows
        }
    };
    for note in notes {
        eprintln!("{note}");
    }
    for row in &rows {
        println!("{} {row}", truss.code());
    }
    Ok(if rows.is_empty() {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    })
}

/// A whole-root audit: every implemented check over one collection of
/// stylesheets and scripts. Debt is the expected content of an inventory,
/// so the audit exits 1 only when a check could not run.
fn audit(root: &Path, json: bool, version: &str) -> Result<ExitCode, String> {
    let started = Instant::now();
    let since_epoch = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    // A config the audit cannot read is a check that cannot run: each
    // outcome is `not run` with the reason, and the audit exits 1.
    let loaded = read_config(root);
    let config_error = loaded.as_ref().err().cloned();
    let config = loaded.unwrap_or_default();
    let sheets = if config_error.is_some() {
        Ok(Vec::new())
    } else {
        sheets(root)
    };
    let scripts = if config_error.is_some() {
        Ok(Vec::new())
    } else {
        scripts(root)
    };
    let mut runs = Vec::new();
    for truss in Truss::ALL {
        let (findings, error) = match (&config_error, &sheets, &scripts) {
            (Some(reason), ..) => (Vec::new(), Some(reason.clone())),
            (_, Err(reason), _) | (_, _, Err(reason)) => (Vec::new(), Some(reason.clone())),
            (_, Ok(sheets), Ok(scripts)) => match truss {
                Truss::TokensDefined => {
                    let scanned = tokens::scan(sheets, scripts, &config);
                    let error = match scanned.errors.as_slice() {
                        [] => None,
                        errors => Some(errors.join("; ")),
                    };
                    (scanned.findings, error)
                }
                _ => match scan(sheets, &config) {
                    Ok(all) => {
                        let owned: Vec<_> = all
                            .into_iter()
                            .filter(|slot| slot.truss == truss)
                            .map(|slot| slot.finding)
                            .collect();
                        (owned, None)
                    }
                    // A stylesheet that does not parse leaves the check
                    // unable to answer for the root.
                    Err(reason) => (Vec::new(), Some(reason)),
                },
            },
        };
        runs.push(audit::Run {
            truss,
            findings,
            error,
            allowance: allowance(root, truss.code()),
        });
    }
    let metrics = Metrics {
        started_at: overtruss_core::result::timestamp(since_epoch.as_secs()),
        total_ms: started.elapsed().as_millis() as u64,
        workers: vec![overtruss_core::result::Worker {
            kind: "css".to_owned(),
            ms: started.elapsed().as_millis() as u64,
            trusses: Truss::ALL.len(),
        }],
    };
    if json {
        println!("{}", encode(&audit::result(&runs, version, &metrics))?);
    } else {
        print!("{}", audit::inventory(&root.to_string_lossy(), &runs));
    }
    let could_run = runs.iter().all(|run| run.error.is_none());
    Ok(if could_run {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    })
}

/// Scans every sheet once, against the config.
fn scan(sheets: &[(String, String)], config: &Config) -> Result<Vec<css::SlotFinding>, String> {
    let mut findings = Vec::new();
    for (file, source) in sheets {
        findings.extend(css::scan(source, file, config)?);
    }
    Ok(findings)
}

/// Reads the declared design values from the config file at the audit root.
/// Without it there is nothing to hold the styles to, so it is required.
fn read_config(root: &Path) -> Result<Config, String> {
    let file = root.join(CONFIG_NAME);
    let text = match std::fs::read_to_string(&file) {
        Ok(text) => text,
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => {
            return Err(format!(
                "{CONFIG_NAME} not found at {}; the checks read the declared type scale and weight set from it",
                file.display()
            ));
        }
        Err(error) => return Err(format!("reading {}: {error}", file.display())),
    };
    Config::parse(&text)
}

/// Reads a truss's baseline under the audit root. An absent file is no
/// baseline; an unreadable or malformed one is an error. A structural
/// check takes no baseline, so a recorded one is invalid input.
fn read_baseline(root: &Path, code: &str) -> Result<Option<Baseline>, String> {
    let relative = baseline::path(code);
    let text = match std::fs::read_to_string(root.join(&relative)) {
        Ok(text) => text,
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => return Ok(None),
        Err(error) => return Err(format!("baseline {relative}: {error}")),
    };
    let takes = Truss::parse(OsStr::new(code)).is_some_and(|truss| truss.takes_baseline());
    if !takes {
        return Err(format!(
            "baseline {relative}: {code} is structural and counts every finding, so it takes no baseline"
        ));
    }
    Baseline::parse(&text)
        .map(Some)
        .map_err(|error| format!("baseline {relative}: {error}"))
}

/// The baseline an audit reports beside a truss, when the truss takes one
/// and its file exists.
fn allowance(root: &Path, code: &str) -> Option<Allowance> {
    if !Truss::parse(OsStr::new(code)).is_some_and(|truss| truss.takes_baseline()) {
        return None;
    }
    let path = baseline::path(code);
    let baseline = match read_baseline(root, code) {
        Ok(None) => return None,
        Ok(Some(baseline)) => Ok(baseline),
        Err(error) => Err(error),
    };
    Some(Allowance { path, baseline })
}

/// Every stylesheet under the audit root, as its root-relative,
/// forward-slash path and its text, in path order. Hidden directories and
/// `node_modules` are not project sources and are skipped.
fn sheets(root: &Path) -> Result<Vec<(String, String)>, String> {
    sources(root, &["css"])
}

/// Every TypeScript or JavaScript source under the audit root: `.ts`,
/// `.tsx`, `.js` and `.jsx`, in path order.
fn scripts(root: &Path) -> Result<Vec<(String, String)>, String> {
    sources(root, &["ts", "tsx", "js", "jsx"])
}

fn sources(root: &Path, extensions: &[&str]) -> Result<Vec<(String, String)>, String> {
    let mut out = Vec::new();
    collect(root, root, extensions, &mut out)?;
    out.sort();
    Ok(out)
}

fn collect(
    base: &Path,
    dir: &Path,
    extensions: &[&str],
    out: &mut Vec<(String, String)>,
) -> Result<(), String> {
    let entries =
        std::fs::read_dir(dir).map_err(|error| format!("reading {}: {error}", dir.display()))?;
    for entry in entries {
        let entry = entry.map_err(|error| format!("reading {}: {error}", dir.display()))?;
        let name = entry.file_name();
        let name = name.to_string_lossy();
        let path = entry.path();
        if path.is_dir() {
            if name.starts_with('.') || name == "node_modules" {
                continue;
            }
            collect(base, &path, extensions, out)?;
        } else if path
            .extension()
            .is_some_and(|ext| extensions.contains(&ext.to_string_lossy().as_ref()))
        {
            let relative = path
                .strip_prefix(base)
                .map_err(|error| format!("reading {}: {error}", path.display()))?;
            let relative = relative
                .components()
                .map(|component| component.as_os_str().to_string_lossy())
                .collect::<Vec<_>>()
                .join("/");
            let source = std::fs::read_to_string(&path)
                .map_err(|error| format!("reading {}: {error}", path.display()))?;
            out.push((relative, source));
        }
    }
    Ok(())
}

fn encode(value: &impl serde::Serialize) -> Result<String, String> {
    serde_json::to_string_pretty(value).map_err(|error| format!("encoding JSON: {error}"))
}
