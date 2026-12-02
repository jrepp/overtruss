use std::collections::BTreeSet;
use std::fs;
use std::path::Path;
use std::process::Command;

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-rust");

#[test]
fn every_native_truss_runs_against_both_workspaces() {
    let catalog = Command::new(BIN).arg("list").output().unwrap();
    assert!(catalog.status.success());
    let listing = String::from_utf8(catalog.stdout).unwrap();
    let codes: BTreeSet<_> = listing
        .lines()
        .map(|line| line.split_whitespace().next().unwrap())
        .collect();
    let root = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures");
    let fixtures: BTreeSet<_> = fs::read_dir(&root)
        .unwrap()
        .map(|entry| entry.unwrap().file_name().into_string().unwrap())
        .collect();
    assert!(!codes.is_empty());
    assert_eq!(codes, fixtures.iter().map(String::as_str).collect());
    let wanted = std::env::var("OVERTRUSS_REGRESSION_CODE").unwrap_or_default();
    assert!(
        wanted.is_empty() || codes.contains(wanted.as_str()),
        "unknown Rust truss {wanted}"
    );
    for code in codes {
        if !wanted.is_empty() && code != wanted {
            continue;
        }
        let dir = root.join(code);
        check_pair(code, &dir);
        let regressions = dir.join("regressions");
        if regressions.exists() {
            for entry in fs::read_dir(regressions).unwrap() {
                let entry = entry.unwrap();
                assert!(entry.file_type().unwrap().is_dir());
                check_pair(code, &entry.path());
            }
        }
    }
}

fn check_pair(code: &str, root: &Path) {
    for (case, expected) in [("good", 0), ("bad", 1)] {
        let dir = root.join(case);
        let result = Command::new(BIN)
            .args(["check", code, "--manifest-path"])
            .arg(dir.join("Cargo.toml"))
            .output()
            .unwrap();
        assert_eq!(
            result.status.code(),
            Some(expected),
            "{code} at {}: {}",
            dir.display(),
            String::from_utf8_lossy(&result.stderr)
        );
        let expected_output = if expected == 1 {
            let recorded = fs::read_to_string(dir.join("findings.txt")).unwrap();
            assert!(
                !recorded.trim().is_empty(),
                "empty findings at {}",
                dir.display()
            );
            recorded
        } else {
            String::new()
        };
        assert_eq!(
            String::from_utf8(result.stdout).unwrap(),
            expected_output,
            "{code} at {}",
            dir.display()
        );
    }
}

#[test]
fn invalid_input_is_distinct_from_a_finding() {
    let result = Command::new(BIN)
        .args([
            "check",
            "rust.workspace.path-dependencies-are-members",
            "--manifest-path",
            "absent.toml",
        ])
        .output()
        .unwrap();
    assert_eq!(result.status.code(), Some(2));
    assert!(!result.stderr.is_empty());
}

#[test]
fn numbered_code_emits_canonical_findings() {
    let dir = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/fixtures/rust.workspace.path-dependencies-are-members/bad");
    let result = Command::new(BIN)
        .args(["check", "TR-RUST-ARC-015"])
        .current_dir(&dir)
        .output()
        .unwrap();
    assert_eq!(result.status.code(), Some(1));
    assert_eq!(result.stdout, fs::read(dir.join("findings.txt")).unwrap());
}
