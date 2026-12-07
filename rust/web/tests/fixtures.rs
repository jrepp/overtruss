//! Replays the fixture pairs through the released executable, the way the
//! other producers' acceptance lanes do: the negative root reports exactly
//! its recorded diagnostics, the positive one reports nothing, and the
//! audit assembles the shared artifact over the same findings.

use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-web");
const FIXTURES: &str = "tests/fixtures";

fn fixture_root(code: &str, side: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join(FIXTURES)
        .join(code)
        .join(side)
}

fn check(code: &str, root: &Path) -> (Option<i32>, String, String) {
    let output = Command::new(BIN)
        .args(["check", code])
        .arg(root)
        .output()
        .unwrap();
    assert!(
        matches!(output.status.code(), Some(0 | 1)),
        "{code} at {}: {}",
        root.display(),
        String::from_utf8_lossy(&output.stderr)
    );
    (
        output.status.code(),
        String::from_utf8(output.stdout).unwrap(),
        String::from_utf8_lossy(&output.stderr).into_owned(),
    )
}

/// The negative root reports exactly its recorded diagnostics.
#[test]
fn a_bad_root_reports_its_recorded_findings() {
    for code in ["css.design.type-scale", "css.design.type-weight-set"] {
        let root = fixture_root(code, "bad");
        let (status, findings, _) = check(code, &root);
        assert_eq!(status, Some(1), "{code}");
        let recorded = fs::read_to_string(root.join("findings.txt")).unwrap();
        assert_eq!(findings, recorded, "{code}");
    }
}

/// The positive root is clean.
#[test]
fn a_clean_root_reports_nothing() {
    for code in ["css.design.type-scale", "css.design.type-weight-set"] {
        let (status, findings, _) = check(code, &fixture_root(code, "clean"));
        assert_eq!((status, findings.as_str()), (Some(0), ""), "{code}");
    }
}

/// The audit inventories both trusses over one root and emits the artifact
/// `overtruss report` and the map bundles consume.
#[test]
fn an_audit_emits_the_shared_result() {
    let root = fixture_root("css.design.type-weight-set", "bad");
    let output = Command::new(BIN)
        .args(["audit", "--json"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(0));
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    assert_eq!(result["schema"], "truss-result/v1");
    assert_eq!(result["producer"]["tool"], "overtruss-web");
    assert_eq!(result["scope"]["whole"], true);
    let outcomes = result["outcomes"].as_array().unwrap();
    assert_eq!(outcomes.len(), 2);
    assert_eq!(outcomes[0]["truss_code"], "css.design.type-scale");
    assert_eq!(outcomes[0]["status"], "pass");
    assert_eq!(outcomes[0]["existing_count"], 0);
    assert_eq!(outcomes[1]["truss_code"], "css.design.type-weight-set");
    assert_eq!(outcomes[1]["status"], "violation");
    assert_eq!(outcomes[1]["existing_count"], 5);
    let site = &outcomes[1]["sites"][0];
    assert_eq!(site["label"], ".");
    assert_eq!(site["count"], 5);
    assert_eq!(site["files"][0], "site.css");
    assert!(result["metrics"]["workers"][0]["kind"] == "css");
}

/// The text inventory names the truss, its sites and an example finding.
#[test]
fn the_audit_text_names_the_findings() {
    let root = fixture_root("css.design.type-weight-set", "bad");
    let output = Command::new(BIN)
        .args(["audit"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(0));
    let text = String::from_utf8(output.stdout).unwrap();
    assert!(text.contains("truss audit:"), "{text}");
    assert!(
        text.contains("1 with findings, 1 clean, 0 not run"),
        "{text}"
    );
    assert!(text.contains("where: . 5"), "{text}");
    assert!(
        text.contains("e.g.:  font-weight 550 is not in the declared weight set"),
        "{text}"
    );
}

/// A malformed baseline is an input error, distinct from a finding.
#[test]
fn a_malformed_baseline_exits_2() {
    let root = copy_root("css.design.type-weight-set", "bad", "malformed-baseline");
    fs::create_dir_all(root.join("truss/baselines")).unwrap();
    fs::write(
        root.join("truss/baselines/css.design.type-weight-set.txt"),
        "not a baseline row\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "css.design.type-weight-set"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("malformed row"), "{stderr}");
}

/// A baseline holding the exact measured counts passes; a key measured
/// above its row fails with the key named; a key below its row is stale on
/// stderr and still passes.
#[test]
fn the_ratchet_holds_the_counts_to_their_rows() {
    let root = copy_root("css.design.type-weight-set", "bad", "baseline-at-allowance");
    fs::create_dir_all(root.join("truss/baselines")).unwrap();
    let baseline = root.join("truss/baselines/css.design.type-weight-set.txt");
    fs::write(
        &baseline,
        "# css.design.type-weight-set\n\
         1 site.css font-weight:550\n\
         1 site.css font-weight:650\n\
         1 site.css font-weight:900\n\
         1 site.css font-weight:300\n\
         1 site.css font-weight:bolder\n",
    )
    .unwrap();
    let (status, findings, _) = check("css.design.type-weight-set", &root);
    assert_eq!((status, findings.as_str()), (Some(0), ""));

    // One key loses its allowance — recorded debt a baseline does not name
    // is growth: the check fails and names the key and its row.
    fs::write(&baseline, "1 site.css font-weight:650\n").unwrap();
    let (status, findings, _) = check("css.design.type-weight-set", &root);
    assert_eq!(status, Some(1));
    assert!(
        findings.contains(
            "site.css font-weight:550: 1 measured, 0 allowed by truss/baselines/css.design.type-weight-set.txt"
        ),
        "{findings}"
    );

    // A shrunken key is stale: noted on stderr, still exit 0. The other
    // keys stay at their exact allowances.
    fs::write(
        &baseline,
        "1 site.css font-weight:550\n\
         1 site.css font-weight:650\n\
         9 site.css font-weight:900\n\
         1 site.css font-weight:300\n\
         1 site.css font-weight:bolder\n",
    )
    .unwrap();
    let (status, findings, stale) = check("css.design.type-weight-set", &root);
    assert_eq!((status, findings.as_str()), (Some(0), ""));
    assert!(
        stale.contains("baseline is stale at site.css font-weight:900: now 1, baseline says 9"),
        "{stale}"
    );
}

/// The config is parsed at the boundary: a scale written in an unknown unit
/// is invalid input, exit 2, not a finding or a panic.
#[test]
fn an_invalid_config_exits_2() {
    let root = copy_root("css.design.type-scale", "bad", "invalid-config");
    let config = root.join("overtruss-web.json");
    fs::write(
        &config,
        r#"{"font-sizes": ["16pt"], "font-weights": [400]}"#,
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "css.design.type-scale"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("font-sizes[0]"), "{stderr}");
}

/// Copies a fixture root into a scratch directory, so the ratchet tests can
/// write baselines without touching the checked-in fixtures.
fn copy_root(code: &str, side: &str, name: &str) -> PathBuf {
    let target = std::env::temp_dir().join(format!(
        "overtruss-web-fixture-{}-{name}",
        std::process::id()
    ));
    let _ = fs::remove_dir_all(&target);
    copy_dir(&fixture_root(code, side), &target);
    target
}

fn copy_dir(from: &Path, to: &Path) {
    fs::create_dir_all(to).unwrap();
    for entry in fs::read_dir(from).unwrap() {
        let entry = entry.unwrap();
        let path = to.join(entry.file_name());
        if entry.file_type().unwrap().is_dir() {
            copy_dir(&entry.path(), &path);
        } else {
            fs::copy(entry.path(), path).unwrap();
        }
    }
}
