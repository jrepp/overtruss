//! CLI contract smoke tests for `overtruss-python`, matching sibling native
//! producers (`overtruss-web`, `overtruss-rust`, `overtruss-node`).

use std::fs;
use std::path::PathBuf;
use std::process::Command;

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-python");

fn scratch_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir()
        .join(format!("overtruss-python-smoke-{}", std::process::id()))
        .join(name);
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn version_reports_the_cargo_package_version() {
    let output = Command::new(BIN).arg("version").output().unwrap();
    assert!(output.status.success());
    assert_eq!(
        String::from_utf8(output.stdout).unwrap(),
        format!("overtruss-python v{}\n", env!("CARGO_PKG_VERSION"))
    );
}

#[test]
fn list_prints_the_implemented_checks() {
    let output = Command::new(BIN).arg("list").output().unwrap();
    assert_eq!(output.status.code(), Some(0));
    let stdout = String::from_utf8(output.stdout).unwrap();
    let lines: Vec<_> = stdout.lines().collect();
    assert_eq!(
        lines,
        [
            "python.architecture.acyclic-modules  Modules do not import each other in a cycle",
            "python.architecture.file-size-limit  Source files stay under the line limit",
            "python.architecture.layered-imports  Modules respect declared import boundaries",
            "python.architecture.restricted-named-imports  Restricted module symbols are imported only by their adapter",
            "python.complexity.parameter-limit  Functions and methods take a bounded number of parameters",
            "python.concurrency.owned-tasks  Spawned background tasks keep an owner for their handle",
            "python.configuration.read-at-entrypoints  Environment is read at declared entrypoints",
            "python.contract.validated-boundary-payload  Decoded HTTP JSON payloads are validated at the boundary",
            "python.determinism.injected-clock  Production code receives time rather than reading the clock",
            "python.errors.empty-catch  Caught exceptions are handled or recorded",
            "python.workspace.dependencies-have-version-constraints  Declared pyproject.toml dependencies state a version constraint",
        ]
    );
}

#[test]
fn llms_matches_the_shared_bootstrap_guide() {
    let output = Command::new(BIN).arg("llms").output().unwrap();
    assert_eq!(output.status.code(), Some(0));
    assert_eq!(
        String::from_utf8(output.stdout).unwrap(),
        include_str!("../../../truss/llms.txt")
    );
}

#[test]
fn invalid_invocations_exit_2() {
    for args in [
        vec!["check", "python.architecture.unknown-check", "nowhere"],
        vec!["check", "python.errors.empty-catch"],
        vec!["check", "python.errors.empty-catch", "a", "b"],
        vec!["audit"],
        vec!["audit", "--json"],
        vec!["audit", "--unknown", "."],
        vec!["map"],
        vec!["map", "--data"],
        vec!["map", "a", "b"],
        vec!["baseline", "python.errors.empty-catch"],
        vec![
            "baseline",
            "python.errors.empty-catch",
            ".",
            "--grow-reason",
        ],
    ] {
        let output = Command::new(BIN).args(&args).output().unwrap();
        assert_eq!(output.status.code(), Some(2), "{args:?}");
        assert!(
            !output.stderr.is_empty(),
            "{args:?} printed no error on stderr"
        );
    }
}

#[test]
fn a_malformed_baseline_exits_2() {
    let root = scratch_dir("malformed-baseline");
    fs::create_dir_all(root.join("src")).unwrap();
    fs::create_dir_all(root.join("truss/baselines")).unwrap();
    fs::write(root.join("src/app.py"), "def run() -> int:\n    return 1\n").unwrap();
    fs::write(
        root.join("truss/baselines/python.errors.empty-catch.txt"),
        "not a valid baseline row\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "python.errors.empty-catch"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&output.stderr).contains("baseline"));
    fs::remove_dir_all(&root).unwrap();
}

#[test]
fn an_unparsable_source_marks_audit_outcomes_not_run_and_exits_1() {
    let root = scratch_dir("unparsable-source");
    fs::create_dir_all(root.join("src")).unwrap();
    fs::write(root.join("src/broken.py"), "def broken(:\n    pass\n").unwrap();

    let check_out = Command::new(BIN)
        .args(["check", "python.errors.empty-catch"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(check_out.status.code(), Some(2));

    let audit_out = Command::new(BIN)
        .args(["audit", "--json"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(audit_out.status.code(), Some(1));
    let result: serde_json::Value = serde_json::from_slice(&audit_out.stdout).unwrap();
    assert_eq!(result["schema"], "truss-result/v1");
    assert_eq!(result["kind"], "audit");
    assert_eq!(result["producer"]["tool"], "overtruss-python");
    let outcomes = result["outcomes"].as_array().unwrap();
    assert_eq!(outcomes.len(), 7);
    for outcome in outcomes {
        assert_eq!(outcome["status"], "not_run");
        assert!(
            outcome["detail"]
                .as_str()
                .unwrap()
                .contains("src/broken.py"),
            "{}",
            outcome["detail"]
        );
    }
    fs::remove_dir_all(&root).unwrap();
}
