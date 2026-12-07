//! The web checker CLI. The checks for CSS, TypeScript and JavaScript are
//! not implemented yet; until one lands, `list` prints nothing and `check`
//! and `audit` refuse rather than report an empty catalog as clean.

use overtruss_core::result::{Kind, Metrics, Point, Producer, Scope, TrussResult, timestamp};
use std::env;
use std::ffi::OsString;
use std::process::ExitCode;
use std::time::{SystemTime, UNIX_EPOCH};

const USAGE: &str = "overtruss-web version | list
overtruss-web check CODE [CODE...] | audit [--json]";

/// Why `check` and `audit` cannot run: the catalog lists implemented checks
/// only, and none are implemented for the web languages yet.
const NO_CHECKS: &str =
    "no implemented checks; `list` shows the implemented ones and the web catalog is empty";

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
        // The contract is that `list` shows the implemented checks; none are.
        [Some("list")] => {}
        [Some("check"), ..] => return Err(NO_CHECKS.into()),
        [Some("audit"), ..] => {
            let result = empty_result(version)?;
            if args.iter().any(|arg| arg == "--json") {
                println!("{}", encode(&result)?);
            }
            return Err(NO_CHECKS.into());
        }
        _ => return Err(USAGE.into()),
    }
    Ok(ExitCode::SUCCESS)
}

/// The `truss-result/v1` an audit of the empty web catalog produces. It is
/// valid artifact input for the gate and the report, and carries no outcome.
fn empty_result(version: &str) -> Result<TrussResult, String> {
    let seconds = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs();
    Ok(TrussResult {
        schema: TrussResult::SCHEMA.to_owned(),
        point: Point::Nightly,
        kind: Kind::Audit,
        scope: Scope { whole: true },
        producer: Producer {
            tool: "overtruss-web".to_owned(),
            version: version.to_owned(),
        },
        outcomes: Vec::new(),
        excluded: Vec::new(),
        metrics: Metrics {
            started_at: timestamp(seconds),
            total_ms: 0,
            workers: Vec::new(),
        },
    })
}

fn encode(value: &TrussResult) -> Result<String, String> {
    serde_json::to_string_pretty(value).map_err(|error| format!("encoding JSON: {error}"))
}
