//! The web checker CLI. The checks share the domain model with the other
//! producers through the core crate: their findings are core findings, their
//! baselines are core ratchets, and their audits assemble the same
//! `truss-result/v1` artifact.

mod a11y;
mod accname;
mod aria;
mod audit;
mod bundle;
mod catalog;
mod config;
mod contrast;
mod css;
mod css_a11y;
mod embed;
mod html;
mod js;
mod names;
mod rules;
mod tokens;

use catalog::Truss;
use config::{CONFIG_NAME, Config};
use overtruss_core::baseline::{self, Allowance, Baseline};
use overtruss_core::cli;
use overtruss_core::result::Metrics;
use std::cell::OnceCell;
use std::collections::BTreeMap;
use std::env;
use std::ffi::{OsStr, OsString};
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};
use std::time::{Instant, SystemTime, UNIX_EPOCH};

const USAGE: &str = "overtruss-web version | list | llms
overtruss-web check CODE ROOT | check --all ROOT | audit [--json] ROOT
overtruss-web map [--data FILE] ROOT
overtruss-web baseline CODE ROOT [--grow-reason TEXT]";

/// Where `map` writes its bundle, relative to the audit root.
const BUNDLE_DEFAULT: &str = ".overtruss/map.json";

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
        [Some("llms")] => print!("{}", include_str!("../../../truss/llms.txt")),
        [Some("list")] => print!("{}", cli::format_list(&Truss::ALL)),
        [Some("check"), Some("--all"), Some(_)] => {
            return check_all(Path::new(&args[2]));
        }
        [Some("check"), Some(_), Some(_)] => {
            return check(&args[1], Path::new(&args[2]));
        }
        [Some("check"), ..] => return Err(USAGE.into()),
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
        [Some("map"), rest @ ..] => {
            let mut data: Option<&str> = None;
            let mut root = None;
            let mut words = rest.iter().filter_map(|word| word.as_deref());
            while let Some(arg) = words.next() {
                if arg == "--data" {
                    data = Some(words.next().ok_or(USAGE)?);
                } else if root.is_none() && !arg.starts_with('-') {
                    root = Some(PathBuf::from(arg));
                } else {
                    return Err(USAGE.into());
                }
            }
            let root = root.ok_or(USAGE)?;
            return map(&root, data, version);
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
        let tree = sources(root, &config)?;
        let verdict = Scans::new(&tree, &config).structural(truss);
        if let Some(needs) = &verdict.needs {
            return Err(format!("{} not run: needs {needs}", truss.code()));
        }
        for finding in &verdict.findings {
            println!("{} {finding}", truss.code());
        }
        for error in &verdict.errors {
            eprintln!("overtruss-web: {error}");
        }
        return Ok(if !verdict.errors.is_empty() {
            ExitCode::from(2)
        } else if verdict.findings.is_empty() {
            ExitCode::SUCCESS
        } else {
            ExitCode::from(1)
        });
    }
    let tree = sources(root, &config)?;
    let findings = scan(&tree.sheets, &config)?;
    if !tree.errors.is_empty() {
        // A block left open at the end of its file is invalid input, like
        // a stylesheet that does not parse.
        return Err(tree.errors.join("; "));
    }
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

/// Runs every applicable web truss over one walk of the audit root. Checks
/// whose configuration section is absent are skipped.
fn check_all(root: &Path) -> Result<ExitCode, String> {
    let config = read_config(root)?;
    let tree = sources(root, &config)?;
    if !tree.errors.is_empty() {
        return Err(tree.errors.join("; "));
    }
    let design = scan(&tree.sheets, &config)?;
    let scans = Scans::new(&tree, &config);
    let mut had_findings = false;
    let mut had_errors = false;
    for truss in Truss::ALL {
        if !truss.takes_baseline() {
            read_baseline(root, truss.code())?;
            let verdict = scans.structural(truss);
            if verdict.needs.is_some() {
                continue;
            }
            if !verdict.findings.is_empty() {
                had_findings = true;
                for finding in &verdict.findings {
                    println!("{} {finding}", truss.code());
                }
            }
            if !verdict.errors.is_empty() {
                had_errors = true;
                for error in &verdict.errors {
                    eprintln!("overtruss-web: {error}");
                }
            }
            continue;
        }
        let findings: Vec<_> = design
            .iter()
            .filter(|slot| slot.truss == truss)
            .map(|slot| slot.finding.clone())
            .collect();
        let rows = match read_baseline(root, truss.code())? {
            None => findings.iter().map(|f| f.text.clone()).collect(),
            Some(recorded) => {
                let verdict = recorded.judge(&findings, &baseline::path(truss.code()));
                for stale in verdict.stale {
                    eprintln!(
                        "overtruss-web: {} baseline is stale at {stale}; record the lower count to raise it",
                        truss.code()
                    );
                }
                verdict.rows
            }
        };
        if !rows.is_empty() {
            had_findings = true;
            for row in &rows {
                println!("{} {row}", truss.code());
            }
        }
    }
    Ok(if had_errors {
        ExitCode::from(2)
    } else if had_findings {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    })
}

/// A whole-root audit: every implemented check over the stylesheets and
/// scripts of the audit root, standalone and embedded alike. Debt is the
/// expected content of an inventory, so the audit exits 1 only when a
/// check could not run.
fn audit(root: &Path, json: bool, version: &str) -> Result<ExitCode, String> {
    let audit = audit_of(root)?;
    if json {
        println!(
            "{}",
            encode(&audit::result(
                &audit.runs,
                &audit.skipped,
                version,
                &audit.metrics
            ))?
        );
    } else {
        print!(
            "{}",
            audit::inventory(&root.to_string_lossy(), &audit.runs, &audit.skipped)
        );
    }
    Ok(audit_exit(&audit.runs))
}

/// The audit's exit: 0 when every check could run, 1 when one could not.
/// Debt is the expected content of an inventory and of a bundle.
fn audit_exit(runs: &[audit::Run]) -> ExitCode {
    // A check that needs configuration the project has not given is not
    // run, but it is not a failure of the audit.
    if runs.iter().all(|run| run.error.is_none()) {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

/// One walk of the audit root: every implemented check's run, the regions
/// extraction skipped, the measured files' physical lines, and the run's
/// metrics. The audit and `map` assemble their artifacts from this one
/// walk, so a bundle always carries the audit's own outcomes.
struct Audit {
    runs: Vec<audit::Run>,
    skipped: Vec<String>,
    /// Physical lines of every file the scanners measured, keyed by the
    /// root-relative path: the standalone stylesheets and scripts, and the
    /// host files whose embedded blocks they read.
    measured: BTreeMap<String, usize>,
    /// Raw source text of every measured file, retained so `map` resolves
    /// relative imports without reading the file system a second time.
    sources: BTreeMap<String, String>,
    metrics: Metrics,
}

fn audit_of(root: &Path) -> Result<Audit, String> {
    let started = Instant::now();
    let since_epoch = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    // A config the audit cannot read is a check that cannot run: each
    // outcome is `not run` with the reason, and the audit exits 1. A root
    // that cannot be walked is the same input error.
    let loaded =
        read_config(root).and_then(|config| sources(root, &config).map(|tree| (config, tree)));
    let skipped = loaded
        .as_ref()
        .map(|(_, tree)| tree.skipped.clone())
        .unwrap_or_default();
    let mut runs = Vec::new();
    let scans = loaded
        .as_ref()
        .ok()
        .map(|(config, tree)| Scans::new(tree, config));
    let design = loaded
        .as_ref()
        .ok()
        .map(|(config, tree)| scan(&tree.sheets, config));
    for truss in Truss::ALL {
        let mut needs_config = None;
        let (findings, error) = match (loaded.as_ref(), scans.as_ref(), design.as_ref()) {
            (Err(reason), _, _) => (Vec::new(), Some(reason.clone())),
            (Ok((_, tree)), Some(scans), Some(design)) => {
                if !truss.takes_baseline() {
                    let verdict = scans.structural(truss);
                    needs_config = verdict.needs;
                    // A block left open at the end of its file, or a file
                    // that does not parse, leaves the check unable to
                    // answer: the parsed findings stay visible.
                    let error = match verdict.errors.as_slice() {
                        [] => None,
                        errors => Some(errors.join("; ")),
                    };
                    (verdict.findings, error)
                } else {
                    match design {
                        Ok(all) => {
                            // A block left open at the end of its file leaves
                            // the check unable to answer for the root, like a
                            // stylesheet that does not parse.
                            let error = match tree.errors.as_slice() {
                                [] => None,
                                errors => Some(errors.join("; ")),
                            };
                            let owned: Vec<_> = all
                                .iter()
                                .filter(|slot| slot.truss == truss)
                                .map(|slot| slot.finding.clone())
                                .collect();
                            (owned, error)
                        }
                        Err(reason) => (Vec::new(), Some(reason.clone())),
                    }
                }
            }
            _ => unreachable!("a loaded tree has its scans"),
        };
        runs.push(audit::Run {
            truss,
            findings,
            error,
            needs_config,
            allowance: allowance(root, truss.code()),
            excluded: None,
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
    let (measured, sources) = match loaded {
        Ok((_, tree)) => (tree.lines, tree.raw),
        Err(_) => (BTreeMap::new(), BTreeMap::new()),
    };
    Ok(Audit {
        runs,
        skipped,
        measured,
        sources,
        metrics,
    })
}

/// Writes the `overtruss/map/v1` bundle of the audit root: the audit's own
/// runs, result, occurrences and catalog — each ratchet with its recorded
/// allowance — and one unit per measured file. The default destination is
/// `.overtruss/map.json` under the root; `--data` names the file instead.
/// Exit 0 when every check could run — debt writes anyway — and 1 when one
/// could not.
fn map(root: &Path, data: Option<&str>, version: &str) -> Result<ExitCode, String> {
    let audit = audit_of(root)?;
    let bundle = bundle::bundle(
        &project_name(root),
        &audit.runs,
        &audit.skipped,
        &audit.measured,
        &audit.sources,
        git_meta(root),
        version,
        &audit.metrics,
    );
    let file = data
        .map(PathBuf::from)
        .unwrap_or_else(|| root.join(BUNDLE_DEFAULT));
    if let Some(directory) = file.parent().filter(|path| !path.as_os_str().is_empty()) {
        std::fs::create_dir_all(directory)
            .map_err(|error| format!("creating {}: {error}", directory.display()))?;
    }
    std::fs::write(&file, encode(&bundle)? + "\n")
        .map_err(|error| format!("writing {}: {error}", file.display()))?;
    let found = audit
        .runs
        .iter()
        .filter(|run| !run.findings.is_empty())
        .count();
    println!(
        "overtruss-web: {} trusses, {} with findings; map bundle written to {}",
        audit.runs.len(),
        found,
        file.display()
    );
    Ok(audit_exit(&audit.runs))
}

/// The bundle's project name: the canonicalized audit root's final path component.
fn project_name(root: &Path) -> String {
    let resolved = std::fs::canonicalize(root).unwrap_or_else(|_| root.to_path_buf());
    resolved
        .file_name()
        .map(|name| name.to_string_lossy().into_owned())
        .filter(|name| !name.is_empty())
        .unwrap_or_else(|| root.display().to_string())
}

fn git_meta(root: &Path) -> Option<bundle::GitMeta> {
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
    Some(bundle::GitMeta {
        head_commit: head,
        committed,
        tree_dirty,
    })
}

/// What one structural truss concluded over the tree: its findings, the
/// input errors that left it unable to answer for part of the tree, and the
/// configuration key it needs when the project gave none.
struct Verdict {
    findings: Vec<overtruss_core::catalog::Finding>,
    errors: Vec<String>,
    needs: Option<String>,
}

/// The scans the structural trusses share, each computed on first use so a
/// single `check` pays only for its own input.
struct Scans<'a> {
    tree: &'a Tree,
    config: &'a Config,
    tokens: OnceCell<tokens::Scanned>,
    documents: OnceCell<a11y::Scanned>,
    styles: OnceCell<Result<Vec<css::SlotFinding>, String>>,
    contrast: OnceCell<Result<Vec<overtruss_core::catalog::Finding>, String>>,
}

impl<'a> Scans<'a> {
    fn new(tree: &'a Tree, config: &'a Config) -> Self {
        Scans {
            tree,
            config,
            tokens: OnceCell::new(),
            documents: OnceCell::new(),
            styles: OnceCell::new(),
            contrast: OnceCell::new(),
        }
    }

    /// Runs one structural truss: the token check or an accessibility check.
    fn structural(&self, truss: Truss) -> Verdict {
        let mut verdict = Verdict {
            findings: Vec::new(),
            errors: Vec::new(),
            needs: None,
        };
        // A block left open at the end of its file is an input error, the
        // same partial shape a file that does not parse reports.
        let open_blocks = || self.tree.errors.iter().cloned();
        match truss {
            Truss::TokensDefined => {
                let scanned = self.tokens.get_or_init(|| {
                    tokens::scan(&self.tree.sheets, &self.tree.scripts, self.config)
                });
                verdict.findings = scanned.findings.clone();
                verdict.errors = scanned
                    .errors
                    .iter()
                    .cloned()
                    .chain(open_blocks())
                    .collect();
            }
            Truss::FocusVisible | Truss::ReducedMotion => {
                match self.styles.get_or_init(|| {
                    let themes = self
                        .config
                        .contrast
                        .as_ref()
                        .map(|contrast| contrast.themes.as_slice())
                        .unwrap_or_default();
                    css_a11y::scan(&self.tree.sheets, themes)
                }) {
                    Ok(all) => {
                        verdict.findings = all
                            .iter()
                            .filter(|slot| slot.truss == truss)
                            .map(|slot| slot.finding.clone())
                            .collect();
                    }
                    Err(reason) => verdict.errors.push(reason.clone()),
                }
                verdict.errors.extend(open_blocks());
            }
            Truss::Contrast => match &self.config.contrast {
                None => {
                    verdict.needs =
                        Some("contrast-pairs and contrast-themes in overtruss-web.json".to_owned());
                }
                Some(contrast) => {
                    match self.contrast.get_or_init(|| {
                        let mut all = Vec::new();
                        for (file, source) in &self.tree.sheets {
                            all.extend(rules::read(source, file)?);
                        }
                        contrast::scan(&all, &contrast.pairs, &contrast.themes)
                    }) {
                        Ok(findings) => verdict.findings = findings.clone(),
                        Err(reason) => verdict.errors.push(reason.clone()),
                    }
                    verdict.errors.extend(open_blocks());
                }
            },
            _ if truss.reads_documents() => {
                if self.config.a11y_documents.is_none() {
                    verdict.needs = Some("a11y-documents in overtruss-web.json".to_owned());
                } else {
                    let scanned = self
                        .documents
                        .get_or_init(|| a11y::scan(&self.tree.documents));
                    verdict.findings = scanned
                        .findings
                        .iter()
                        .filter(|slot| slot.truss == truss)
                        .map(|slot| slot.finding.clone())
                        .collect();
                    verdict.errors = scanned.errors.clone();
                }
            }
            _ => unreachable!("{} is a ratchet", truss.code()),
        }
        verdict
    }
}

/// Scans every sheet once against the config. One pre-pass first collects
/// the tree's custom-property definitions, so a `var()` slot resolves
/// through a definition in any sheet, not only its own.
fn scan(sheets: &[(String, String)], config: &Config) -> Result<Vec<css::SlotFinding>, String> {
    css::scan_tree(sheets, config)
}

/// Records the counted findings of one ratchet as the root's allowance:
/// shrinkage always records, and a rise records only when the operator
/// explains it, the reason landing in the baseline's header for review.
/// A scan that could not read every sheet records nothing: a partial
/// count would silently lower the ratchet.
fn record_baseline(
    code: &OsStr,
    root: &Path,
    grow_reason: Option<&str>,
) -> Result<ExitCode, String> {
    let truss =
        Truss::parse(code).ok_or_else(|| format!("unknown truss: {}", code.to_string_lossy()))?;
    if !truss.takes_baseline() {
        return Err(format!(
            "{} counts every finding and takes no baseline",
            truss.code()
        ));
    }
    let config = read_config(root)?;
    let tree = sources(root, &config)?;
    if !tree.errors.is_empty() {
        return Err(format!(
            "recording refuses a partial scan; these sheets did not parse: {}",
            tree.errors.join("; ")
        ));
    }
    let findings = scan(&tree.sheets, &config)?
        .into_iter()
        .filter(|slot| slot.truss == truss)
        .map(|slot| slot.finding)
        .collect::<Vec<_>>();
    let previous = read_baseline(root, truss.code())?;
    let counts = baseline::counts(&findings);
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    let text = baseline::record(
        "overtruss-web",
        &truss.words(),
        &counts,
        previous.as_ref(),
        grow_reason,
        &overtruss_core::result::timestamp(now.as_secs()),
    )?;
    let relative = baseline::path(truss.code());
    let file = root.join(&relative);
    if let Some(directory) = file.parent() {
        std::fs::create_dir_all(directory)
            .map_err(|error| format!("creating {}: {error}", directory.display()))?;
    }
    std::fs::write(&file, text).map_err(|error| format!("writing {}: {error}", file.display()))?;
    println!(
        "overtruss-web: recorded baseline for {} at {} findings -> {relative}",
        truss.code(),
        counts.values().sum::<usize>()
    );
    Ok(ExitCode::SUCCESS)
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

/// The sources of one audit root: the stylesheets and scripts it holds —
/// standalone files and the `<style>` and `<script>` blocks embedded in
/// its `.astro` components and `.html` documents — their physical line
/// counts, and one input error per embedded block left open at the end of
/// its file.
#[derive(Default)]
struct Tree {
    sheets: Vec<(String, String)>,
    scripts: Vec<(String, String)>,
    /// Physical lines of every file the walk read, keyed by path. A file
    /// lands here only when a scanner reads it: a stylesheet or script
    /// outright, or a host file holding at least one readable block.
    lines: BTreeMap<String, usize>,
    /// Raw source text of every measured file, keyed by path.
    raw: BTreeMap<String, String>,
    errors: Vec<String>,
    /// Notes for the regions extraction did not scan, each already naming
    /// its host file and line.
    skipped: Vec<String>,
    /// Every `.html` file the walk read, before the config says which are
    /// final documents.
    pages: Vec<(String, String)>,
    /// The final rendered documents `a11y-documents` names, in path order.
    documents: Vec<(String, String)>,
}

/// Walks the audit root once and reads every source it holds. Sheets and
/// scripts are in path order; one file's embedded blocks keep document
/// order, which is the order their lines run in. Hidden directories and
/// `node_modules` are not project sources and are skipped.
fn sources(root: &Path, config: &Config) -> Result<Tree, String> {
    let mut tree = Tree::default();
    collect(root, root, &mut tree)?;
    // An excluded path is outside the audit's declared scope: its sheets,
    // scripts and skip notes drop before any check sees them. The sort is
    // stable, so the embedded blocks of one file stay in document order
    // and their findings list in line order.
    tree.sheets.retain(|(file, _)| config.reads(file));
    tree.scripts.retain(|(file, _)| config.reads(file));
    tree.lines.retain(|file, _| config.reads(file));
    tree.raw.retain(|file, _| config.reads(file));
    tree.skipped
        .retain(|note| config.reads(note.split_once(':').map(|(file, _)| file).unwrap_or(note)));
    tree.sheets.sort_by(|a, b| a.0.cmp(&b.0));
    tree.scripts.sort_by(|a, b| a.0.cmp(&b.0));
    let pages = std::mem::take(&mut tree.pages);
    tree.documents = pages
        .into_iter()
        .filter(|(file, _)| config.reads(file) && config.is_document(file))
        .collect();
    tree.documents.sort_by(|a, b| a.0.cmp(&b.0));
    for (file, source) in &tree.documents {
        tree.lines.insert(file.clone(), source.lines().count());
        tree.raw.insert(file.clone(), source.clone());
    }
    Ok(tree)
}

fn collect(base: &Path, dir: &Path, tree: &mut Tree) -> Result<(), String> {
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
            collect(base, &path, tree)?;
            continue;
        }
        let Some(extension) = path.extension().and_then(|ext| ext.to_str()) else {
            continue;
        };
        let relative = path
            .strip_prefix(base)
            .map_err(|error| format!("reading {}: {error}", path.display()))?;
        let relative = relative
            .components()
            .map(|component| component.as_os_str().to_string_lossy())
            .collect::<Vec<_>>()
            .join("/");
        match extension {
            "css" => {
                let source = read(&path)?;
                tree.lines.insert(relative.clone(), source.lines().count());
                tree.raw.insert(relative.clone(), source.clone());
                tree.sheets.push((relative, source));
            }
            "ts" | "tsx" | "js" | "jsx" => {
                let source = read(&path)?;
                tree.lines.insert(relative.clone(), source.lines().count());
                tree.raw.insert(relative.clone(), source.clone());
                tree.scripts.push((relative, source));
            }
            "astro" | "html" => {
                let source = read(&path)?;
                embedded(&relative, &source, tree);
                if extension == "html" {
                    tree.pages.push((relative, source));
                }
            }
            _ => {}
        }
    }
    Ok(())
}

fn read(path: &Path) -> Result<String, String> {
    std::fs::read_to_string(path).map_err(|error| format!("reading {}: {error}", path.display()))
}

/// Splits one component or document file into the blocks the scanners
/// read: every `<style>` block feeds the CSS checks as the host file,
/// every executable `<script>` block feeds the token check, and a block
/// left open at the end of the file is an input error naming it.
fn embedded(file: &str, source: &str, tree: &mut Tree) {
    let extracted = embed::extract(file, source);
    tree.errors.extend(extracted.errors);
    tree.skipped.extend(extracted.skipped);
    // The host file is measured only when a scanner reads one of its
    // blocks; its line count is the file's own, not the blocks'.
    if !extracted.blocks.is_empty() {
        tree.lines.insert(file.to_owned(), source.lines().count());
        tree.raw.insert(file.to_owned(), source.to_owned());
    }
    for block in &extracted.blocks {
        let padded = block.padded();
        match block.kind {
            embed::Kind::Style => tree.sheets.push((file.to_owned(), padded)),
            embed::Kind::Script => tree.scripts.push((file.to_owned(), padded)),
        }
    }
}

fn encode(value: &impl serde::Serialize) -> Result<String, String> {
    serde_json::to_string_pretty(value).map_err(|error| format!("encoding JSON: {error}"))
}
