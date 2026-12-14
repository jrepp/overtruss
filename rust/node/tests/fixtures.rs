//! Replays the fixture pairs through the built executable, the way the
//! other producers' acceptance lanes do: the negative root reports exactly
//! its recorded diagnostics, the positive one reports nothing, the matrix
//! covers every truss `list` prints, and a baseline holds a ratchet.

use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, Output};

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-node");

fn manifest_dir() -> &'static Path {
    Path::new(env!("CARGO_MANIFEST_DIR"))
}

fn fixture_root(code: &str, side: &str) -> PathBuf {
    manifest_dir().join("tests/fixtures").join(code).join(side)
}

fn run(args: &[&str], root: &Path) -> Output {
    Command::new(BIN).args(args).arg(root).output().unwrap()
}

fn codes() -> Vec<String> {
    let output = Command::new(BIN).arg("list").output().unwrap();
    String::from_utf8(output.stdout)
        .unwrap()
        .lines()
        .filter_map(|line| line.split_whitespace().next().map(str::to_owned))
        .collect()
}

#[test]
fn the_matrix_covers_every_truss_with_its_measurement() {
    let index = fs::read_to_string(manifest_dir().join("acceptance.yml")).unwrap();
    for code in codes() {
        let case = index
            .split("  - truss: ")
            .find(|case| case.lines().next() == Some(code.as_str()))
            .unwrap_or_else(|| panic!("{code} has no acceptance case"));
        let recorded = fs::read_to_string(fixture_root(&code, "bad").join("findings.txt")).unwrap();
        let measurement = format!("measurement: {}", recorded.lines().count());
        assert!(
            case.contains(&measurement),
            "{code}: expected {measurement}"
        );
    }
}

#[test]
fn a_bad_root_reports_its_recorded_findings() {
    for code in codes() {
        let root = fixture_root(&code, "bad");
        let output = run(&["check", &code], &root);
        assert_eq!(
            output.status.code(),
            Some(1),
            "{code}: {}",
            String::from_utf8_lossy(&output.stderr)
        );
        let recorded = fs::read_to_string(root.join("findings.txt")).unwrap();
        assert_eq!(
            String::from_utf8(output.stdout).unwrap(),
            recorded,
            "{code}"
        );
    }
}

#[test]
fn a_clean_root_reports_nothing() {
    for code in codes() {
        let output = run(&["check", &code], &fixture_root(&code, "clean"));
        assert_eq!(
            (
                output.status.code(),
                String::from_utf8(output.stdout).unwrap().as_str()
            ),
            (Some(0), ""),
            "{code}: {}",
            String::from_utf8_lossy(&output.stderr)
        );
    }
}

#[test]
fn a_truss_without_its_declaration_cannot_check() {
    let root = fixture_root("javascript.errors.empty-catch", "bad");
    let output = run(
        &["check", "javascript.configuration.read-at-entrypoints"],
        &root,
    );
    assert_eq!(output.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&output.stderr).contains("no entrypoints are declared"));
}

#[test]
fn an_audit_emits_the_shared_result() {
    let root = fixture_root("javascript.errors.empty-catch", "bad");
    let output = run(&["audit", "--json"], &root);
    assert_eq!(output.status.code(), Some(0));
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    assert_eq!(result["schema"], "truss-result/v1");
    assert_eq!(result["producer"]["tool"], "overtruss-node");
    let outcome = result["outcomes"]
        .as_array()
        .unwrap()
        .iter()
        .find(|o| o["truss_code"] == "javascript.errors.empty-catch")
        .unwrap();
    assert_eq!(outcome["existing_count"], 2);
    let excluded: Vec<_> = result["excluded"]
        .as_array()
        .unwrap()
        .iter()
        .map(|e| e["truss_code"].as_str().unwrap())
        .collect();
    assert_eq!(
        excluded,
        [
            "javascript.architecture.layered-imports",
            "javascript.configuration.read-at-entrypoints"
        ]
    );
}

#[test]
fn a_baseline_holds_the_count_and_refuses_growth() {
    let work = std::env::temp_dir().join(format!("overtruss-node-baseline-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    fs::create_dir_all(work.join("src")).unwrap();
    fs::write(work.join("src/a.js"), "try {} catch {}\n").unwrap();
    let code = "javascript.errors.empty-catch";
    assert_eq!(run(&["baseline", code], &work).status.code(), Some(0));
    assert_eq!(run(&["check", code], &work).status.code(), Some(0));
    fs::write(work.join("src/a.js"), "try {} catch {}\ntry {} catch {}\n").unwrap();
    let grown = run(&["check", code], &work);
    assert_eq!(grown.status.code(), Some(1));
    assert!(String::from_utf8_lossy(&grown.stdout).contains("src: 2 measured, 1 allowed"));
    assert_eq!(run(&["baseline", code], &work).status.code(), Some(2));
    fs::remove_dir_all(&work).unwrap();
}
