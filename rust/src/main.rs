mod arch;
mod bundle;
mod cargo;
mod catalog;
mod checks;
mod facts;
mod workspace;

pub(crate) use overtruss_core::{baseline, cli, map, result, run};

use baseline::{Allowance, Baseline};
use cargo::Metadata;
use catalog::{Evidence, Finding, Run, Truss};
use facts::Facts;
use result::{Metrics, Point, Worker};

use std::env;
use std::ffi::OsString;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::thread;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

const USAGE: &str = "overtruss-rust version | list | llms
overtruss-rust check CODE [CODE...] | --all [--point POINT] [--strict] [--manifest-path Cargo.toml]
overtruss-rust baseline CODE [--grow-reason TEXT] [--manifest-path Cargo.toml]
overtruss-rust audit [--json] [--manifest-path Cargo.toml]
overtruss-rust map [--data FILE] [--manifest-path Cargo.toml]
overtruss-rust graph [--manifest-path Cargo.toml]
Every command that loads a workspace takes --jobs N (default 2): resolve names ahead on N threads.";

/// Two threads measured fastest on this workspace; more lost time to contention.
const DEFAULT_JOBS: usize = 2;

/// Where `map` writes its bundle, relative to the workspace root.
const BUNDLE_DEFAULT: &str = ".overtruss/map.json";

struct Options {
    words: Vec<OsString>,
    manifest: PathBuf,
    data: Option<PathBuf>,
    json: bool,
    all: bool,
    point: Option<String>,
    strict: bool,
    /// Why a baseline may grow, and who decided it.
    grow_reason: Option<String>,
    /// Threads that resolve names ahead of the checks; one resolves on demand.
    jobs: usize,
}

impl Options {
    fn parse(args: &[OsString]) -> Result<Self, String> {
        let mut options = Self {
            words: Vec::new(),
            manifest: PathBuf::from("Cargo.toml"),
            data: None,
            json: false,
            all: false,
            point: None,
            strict: false,
            grow_reason: None,
            jobs: DEFAULT_JOBS,
        };
        let mut args = args.iter();
        while let Some(arg) = args.next() {
            let mut value = || args.next().ok_or(USAGE);
            if arg == "--manifest-path" {
                options.manifest = PathBuf::from(value()?);
            } else if arg == "--data" {
                options.data = Some(PathBuf::from(value()?));
            } else if arg == "--jobs" {
                let jobs = value()?.to_str().and_then(|jobs| jobs.parse().ok());
                options.jobs = jobs.filter(|jobs| *jobs > 0).ok_or(USAGE)?;
            } else if arg == "--grow-reason" {
                let reason = value()?.to_str().ok_or("--grow-reason must be UTF-8")?;
                options.grow_reason = Some(reason.to_owned());
            } else if arg == "--point" {
                let point = value()?.to_str().ok_or("--point must be UTF-8")?;
                options.point = Some(point.to_owned());
            } else if arg == "--strict" || arg == "-strict" {
                options.strict = true;
            } else if arg == "--json" {
                options.json = true;
            } else if arg == "--all" {
                options.all = true;
            } else {
                options.words.push(arg.clone());
            }
        }
        Ok(options)
    }
}

/// The evidence a run reads, gathered by workers that do not wait for each
/// other. Each new kind of evidence is one more worker forked here.
struct Gathered {
    metadata: Metadata,
    /// Absent when no requested truss reads program facts.
    facts: Option<Result<Facts, String>>,
    started: (SystemTime, Instant),
    manifest_ms: u64,
    program_ms: u64,
}

fn timed<T>(work: impl FnOnce() -> T) -> (T, u64) {
    let started = Instant::now();
    let value = work();
    (value, started.elapsed().as_millis() as u64)
}

/// Forks one worker per kind of evidence and joins them. Opening the program
/// database and asking Cargo for metadata share nothing, so they overlap; the
/// facts are read once both are in hand. `preflight` judges the metadata as
/// soon as it arrives: when it refuses, the run fails at once and does not
/// wait for the program to load.
fn gather(
    manifest: &Path,
    program: bool,
    jobs: usize,
    preflight: impl FnOnce(&Metadata) -> Result<(), String>,
) -> Result<Gathered, String> {
    let started = (SystemTime::now(), Instant::now());
    // The loading worker is not scoped: a refused preflight returns while it
    // runs, and the process ends with it.
    let opening = program.then(|| {
        let manifest = manifest.to_path_buf();
        thread::spawn(move || timed(|| facts::open(&manifest, jobs)))
    });
    let (metadata, manifest_ms) = timed(|| cargo::metadata(manifest));
    let metadata = metadata?;
    preflight(&metadata)?;
    let opened = opening.map(|worker| {
        worker
            .join()
            .unwrap_or_else(|panic| std::panic::resume_unwind(panic))
    });
    let mut program_ms = 0;
    let facts = opened.map(|(workspace, open_ms)| {
        let (facts, extract_ms) = timed(|| workspace?.facts(&metadata));
        program_ms = open_ms + extract_ms;
        facts
    });
    Ok(Gathered {
        metadata,
        facts,
        started,
        manifest_ms,
        program_ms,
    })
}

impl Gathered {
    fn metrics(&self, trusses: &[Truss]) -> Metrics {
        let reading = |evidence| {
            trusses
                .iter()
                .filter(|truss| truss.evidence() == evidence)
                .count()
        };
        let since_epoch = self
            .started
            .0
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default();
        Metrics {
            started_at: result::timestamp(since_epoch.as_secs()),
            total_ms: self.started.1.elapsed().as_millis() as u64,
            workers: vec![
                Worker {
                    kind: Evidence::Manifest.worker().to_owned(),
                    ms: self.manifest_ms,
                    trusses: reading(Evidence::Manifest),
                },
                Worker {
                    kind: Evidence::Program.worker().to_owned(),
                    ms: self.program_ms,
                    trusses: reading(Evidence::Program),
                },
            ],
        }
    }
}

impl Gathered {
    /// Runs one truss over the gathered evidence.
    fn findings(&self, truss: Truss) -> Result<Vec<Finding>, String> {
        match (truss.evidence(), &self.facts) {
            (Evidence::Manifest, _) => workspace::findings(truss, &self.metadata),
            (Evidence::Program, Some(Ok(facts))) => {
                checks::findings(truss, facts, &self.metadata.workspace_metadata)
            }
            (Evidence::Program, Some(Err(reason))) => Err(reason.clone()),
            (Evidence::Program, None) => Err("program facts were not gathered".into()),
        }
    }
}

/// Reads a truss's baseline under the workspace root. An absent file is no
/// baseline; an unreadable or malformed one is an error.
fn read_baseline(root: &Path, truss: Truss) -> Result<Option<Baseline>, String> {
    let relative = baseline::path(truss.code());
    let text = match std::fs::read_to_string(root.join(&relative)) {
        Ok(text) => text,
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => return Ok(None),
        Err(error) => return Err(format!("baseline {relative}: {error}")),
    };
    Baseline::parse(&text)
        .map(Some)
        .map_err(|error| format!("baseline {relative}: {error}"))
}

/// The baseline an audit reports beside a truss, when its file exists.
fn allowance(root: &Path, truss: Truss) -> Option<Allowance> {
    let path = baseline::path(truss.code());
    let baseline = match read_baseline(root, truss) {
        Ok(None) => return None,
        Ok(Some(baseline)) => Ok(baseline),
        Err(error) => Err(error),
    };
    Some(Allowance { path, baseline })
}

/// The current time as an RFC 3339 UTC timestamp.
fn now() -> String {
    let since_epoch = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    result::timestamp(since_epoch.as_secs())
}

/// Records a truss's current counts as its baseline. A count may only fall
/// unless `grow_reason` explains the rise; a refusal writes nothing.
fn record_baseline(
    code: &OsString,
    manifest: &Path,
    jobs: usize,
    grow_reason: Option<&str>,
) -> Result<ExitCode, String> {
    let truss =
        Truss::parse(code).ok_or_else(|| format!("unknown truss: {}", code.to_string_lossy()))?;
    let program = truss.evidence() == Evidence::Program;
    let gathered = gather(manifest, program, jobs, |metadata| {
        checks::validate(&[truss], &metadata.workspace_metadata)
    })?;
    let findings = gathered.findings(truss)?;
    let root = &gathered.metadata.workspace_root;
    let previous = read_baseline(root, truss)?;
    let counts = baseline::counts(&findings);
    let text = baseline::record(
        "overtruss-rust",
        &baseline::words(truss),
        &counts,
        previous.as_ref(),
        grow_reason,
        &now(),
    )?;
    let relative = baseline::path(truss.code());
    let file = root.join(&relative);
    if let Some(directory) = file.parent() {
        std::fs::create_dir_all(directory)
            .map_err(|error| format!("creating {}: {error}", directory.display()))?;
    }
    std::fs::write(&file, text).map_err(|error| format!("writing {}: {error}", file.display()))?;
    println!(
        "overtruss-rust: recorded baseline for {} at {} -> {relative}",
        truss.code(),
        counts.values().sum::<usize>()
    );
    Ok(ExitCode::SUCCESS)
}

/// A whole-workspace audit: every truss, over evidence gathered once.
struct Audit {
    project: String,
    root: PathBuf,
    facts: Option<Facts>,
    runs: Vec<Run>,
    metrics: Metrics,
}

/// An audit inventories every truss that applies to the workspace. One that
/// does not, such as a layer check where no layers are declared, is listed as
/// excluded with its reason; a declaration that is present but invalid is a
/// check that could not run.
fn audit(manifest: &Path, jobs: usize) -> Result<Audit, String> {
    let gathered = gather(manifest, true, jobs, |_| Ok(()))?;
    let root = &gathered.metadata.workspace_root;
    let declared = &gathered.metadata.workspace_metadata;
    let runs: Vec<_> = Truss::ALL
        .into_iter()
        .map(|truss| match checks::exclusion(truss, declared) {
            Some(reason) => Run::excluded(truss, reason),
            None => Run::from_result(truss, gathered.findings(truss), allowance(root, truss)),
        })
        .collect();
    let applied: Vec<_> = runs
        .iter()
        .filter(|run| run.excluded.is_none())
        .map(|run| run.truss)
        .collect();
    let metrics = gathered.metrics(&applied);
    let root = gathered.metadata.workspace_root;
    let project = root.file_name().unwrap_or_default().to_string_lossy();
    Ok(Audit {
        project: project.into_owned(),
        root,
        facts: gathered.facts.and_then(Result::ok),
        runs,
        metrics,
    })
}

/// Debt is the expected content of an inventory; an audit fails only when a
/// check could not run.
fn audit_exit(runs: &[Run]) -> ExitCode {
    if runs.iter().any(Run::has_error) {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}

fn encode(value: &impl serde::Serialize) -> Result<String, String> {
    serde_json::to_string_pretty(value).map_err(|error| format!("encoding JSON: {error}"))
}

/// Runs each named truss over one load of the workspace; evidence a truss
/// does not read is never loaded. Nothing prints unless every truss ran.
/// Every declaration in the root manifest is validated before the program
/// loads. With `--all`, a truss that does not apply, such as a layer check
/// where no layers are declared, is left out with a note; named explicitly,
/// it is invalid input.
fn check(
    codes: &[OsString],
    all: bool,
    point_flag: Option<&str>,
    strict: bool,
    manifest: &Path,
    jobs: usize,
) -> Result<ExitCode, String> {
    let env_point = env::var(Point::ENV).ok();
    let point = Point::resolve(point_flag, env_point.as_deref())?;
    let trusses: Vec<Truss> = if all {
        if !codes.is_empty() {
            return Err(USAGE.into());
        }
        Truss::ALL.to_vec()
    } else if codes.is_empty() {
        return Err(USAGE.into());
    } else {
        codes
            .iter()
            .map(|code| {
                Truss::parse(code)
                    .ok_or_else(|| format!("unknown truss: {}", code.to_string_lossy()))
            })
            .collect::<Result<_, _>>()?
    };
    let program = trusses
        .iter()
        .any(|truss| truss.evidence() == Evidence::Program);
    let mut notes = Vec::new();
    let mut applied = Vec::new();
    let gathered = gather(manifest, program, jobs, |metadata| {
        let declared = &metadata.workspace_metadata;
        for truss in &trusses {
            match checks::exclusion(*truss, declared).filter(|_| all) {
                Some(reason) => {
                    notes.push(format!(
                        "overtruss-rust: {} excluded: {reason}",
                        truss.code()
                    ));
                }
                None => applied.push(*truss),
            }
        }
        checks::validate(&applied, declared)
    })?;
    let root = &gathered.metadata.workspace_root;
    let mut reported = Vec::new();
    for truss in applied {
        let findings = gathered.findings(truss)?;
        let rows = match read_baseline(root, truss)? {
            None => findings
                .iter()
                .map(|finding| finding.text.clone())
                .collect(),
            Some(recorded) => {
                let verdict = recorded.judge(&findings, &baseline::path(truss.code()));
                notes.extend(verdict.stale.into_iter().map(|stale| {
                    format!(
                        "overtruss-rust: {} baseline is stale at {stale}; run `overtruss-rust baseline {}` to lower it",
                        truss.code(),
                        truss.code()
                    )
                }));
                verdict.rows
            }
        };
        reported.push((truss, rows));
    }
    for note in notes {
        eprintln!("{note}");
    }
    let mut clean = true;
    for (truss, rows) in &reported {
        for row in rows {
            println!("{} {row}", truss.code());
            clean = false;
        }
    }
    if clean {
        return Ok(ExitCode::SUCCESS);
    }
    if point.is_enforcing() || strict {
        return Ok(ExitCode::from(1));
    }
    eprintln!(
        "overtruss-rust: advisory at {} (--strict to enforce)",
        point.name()
    );
    Ok(ExitCode::SUCCESS)
}

fn run(args: &[OsString]) -> Result<ExitCode, String> {
    let options = Options::parse(args)?;
    let version = concat!("v", env!("CARGO_PKG_VERSION"));
    let words: Vec<_> = options.words.iter().map(|word| word.to_str()).collect();
    if !matches!(words.first().copied(), Some(Some("check")))
        && (options.point.is_some() || options.strict)
    {
        return Err(USAGE.into());
    }
    match words.as_slice() {
        [Some("version" | "--version")] => println!("overtruss-rust {version}"),
        [Some("--help" | "-h")] => println!("{USAGE}"),
        [Some("llms")] => print!("{}", include_str!("../../truss/llms.txt")),
        [Some("list")] => print!("{}", cli::format_list(&Truss::ALL)),
        [Some("graph")] => {
            let gathered = gather(&options.manifest, true, options.jobs, |_| Ok(()))?;
            let facts = gathered.facts.ok_or(USAGE)??;
            println!("{}", encode(&facts)?);
        }
        [Some("baseline"), Some(_)] => {
            return record_baseline(
                &options.words[1],
                &options.manifest,
                options.jobs,
                options.grow_reason.as_deref(),
            );
        }
        [Some("check"), ..] => {
            return check(
                &options.words[1..],
                options.all,
                options.point.as_deref(),
                options.strict,
                &options.manifest,
                options.jobs,
            );
        }
        [Some("audit")] => {
            let audit = audit(&options.manifest, options.jobs)?;
            let facts = audit.facts.as_ref();
            if options.json {
                println!(
                    "{}",
                    encode(&bundle::result(&audit.runs, facts, version, &audit.metrics))?
                );
            } else {
                let root = audit.root.to_string_lossy();
                print!("{}", bundle::inventory(&root, &audit.runs, facts));
            }
            return Ok(audit_exit(&audit.runs));
        }
        [Some("map")] => {
            let audit = audit(&options.manifest, options.jobs)?;
            let bundle = bundle::bundle(
                &audit.project,
                &audit.runs,
                audit.facts.as_ref(),
                version,
                &audit.metrics,
            );
            let file = options
                .data
                .unwrap_or_else(|| audit.root.join(BUNDLE_DEFAULT));
            if let Some(directory) = file.parent().filter(|path| !path.as_os_str().is_empty()) {
                std::fs::create_dir_all(directory)
                    .map_err(|error| format!("creating {}: {error}", directory.display()))?;
            }
            std::fs::write(&file, encode(&bundle)? + "\n")
                .map_err(|error| format!("writing {}: {error}", file.display()))?;
            let found = audit.runs.iter().filter(|run| !run.findings.is_empty());
            println!(
                "overtruss-rust: {} trusses, {} with findings; map bundle written to {}",
                audit.runs.len(),
                found.count(),
                file.display()
            );
            return Ok(audit_exit(&audit.runs));
        }
        _ => return Err(USAGE.into()),
    }
    Ok(ExitCode::SUCCESS)
}

fn main() -> ExitCode {
    match run(&env::args_os().skip(1).collect::<Vec<_>>()) {
        Ok(code) => code,
        Err(error) => {
            eprintln!("overtruss-rust: {error}");
            ExitCode::from(2)
        }
    }
}
