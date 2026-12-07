use std::process::Command;

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-web");

#[test]
fn version_reports_the_cargo_package_version() {
    let output = Command::new(BIN).arg("version").output().unwrap();
    assert!(output.status.success());
    assert_eq!(
        String::from_utf8(output.stdout).unwrap(),
        format!("overtruss-web v{}\n", env!("CARGO_PKG_VERSION"))
    );
}

/// The catalog lists the implemented checks only; none are implemented, so
/// `list` succeeds and prints nothing.
#[test]
fn list_shows_the_implemented_checks_only() {
    let output = Command::new(BIN).arg("list").output().unwrap();
    assert_eq!(output.status.code(), Some(0));
    assert_eq!(output.stdout, b"");
}

/// `check` refuses rather than report a catalog it cannot run as clean.
#[test]
fn a_check_refuses_until_a_check_is_implemented() {
    let output = Command::new(BIN)
        .args(["check", "css.design.tokens-defined"])
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    assert_eq!(output.stdout, b"");
    assert!(
        String::from_utf8_lossy(&output.stderr).contains("no implemented checks"),
        "{}",
        String::from_utf8_lossy(&output.stderr)
    );
}

/// `audit --json` still writes the empty `truss-result/v1` artifact the
/// gate and the report consume, and refuses with exit 2.
#[test]
fn an_audit_prints_an_empty_result_and_refuses() {
    let output = Command::new(BIN)
        .args(["audit", "--json"])
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    assert_eq!(result["schema"], "truss-result/v1");
    assert_eq!(result["kind"], "audit");
    assert_eq!(result["producer"]["tool"], "overtruss-web");
    assert_eq!(result["outcomes"].as_array().unwrap().len(), 0);
    assert!(
        String::from_utf8_lossy(&output.stderr).contains("no implemented checks"),
        "{}",
        String::from_utf8_lossy(&output.stderr)
    );
}
