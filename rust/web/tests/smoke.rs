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

/// `list` prints the implemented checks, one per line, in the producers'
/// shared format: the code, two spaces, the title.
#[test]
fn list_prints_the_implemented_checks() {
    let output = Command::new(BIN).arg("list").output().unwrap();
    assert_eq!(output.status.code(), Some(0));
    let stdout = String::from_utf8(output.stdout).unwrap();
    let lines: Vec<_> = stdout.lines().collect();
    assert_eq!(
        lines,
        [
            "css.design.type-scale  Font sizes stay within the declared type scale",
            "css.design.type-weight-set  Font weights stay within the declared weight set",
            "css.design.tokens-defined  Custom-property references resolve to defined tokens",
            "css.design.spacing-scale  Spacing stays on the declared base unit grid",
            "css.design.color-palette  Colors use declared tokens or palette values",
            "css.design.border-radius  Border radii stay within the declared radius scale",
            "css.design.grid-ratio  Grid track ratios stay within the declared ratio set",
            "html.a11y.document-language  Documents declare their language",
            "html.a11y.document-title  Documents have a title",
            "html.a11y.landmarks  Documents have one main landmark and a working skip link",
            "html.a11y.heading-order  Headings form an outline with one h1 and no skipped level",
            "html.a11y.accessible-name  Interactive elements have an accessible name",
            "html.a11y.label-in-name  The accessible name contains the visible label",
            "html.a11y.image-alternative  Images and graphics have a text alternative",
            "html.a11y.aria-references  ARIA and label references resolve to unique ids",
            "html.a11y.aria-roles  ARIA roles are valid and carry their required states",
            "html.a11y.focusable-hidden  Nothing focusable hides inside aria-hidden",
            "html.a11y.tabindex  No positive tabindex",
            "html.a11y.nested-interactive  Interactive elements do not nest",
            "html.a11y.table-headers  Data tables have header cells with a scope",
            "css.a11y.focus-visible  Removed focus outlines are replaced",
            "css.a11y.reduced-motion  Motion yields to prefers-reduced-motion",
            "css.a11y.contrast  Declared color pairs meet WCAG contrast in every theme",
        ]
    );
}

/// An unknown code, a missing root or a missing argument is invalid input.
#[test]
fn invalid_invocations_exit_2() {
    for args in [
        vec!["check", "css.design.unknown-check", "nowhere"],
        vec!["check", "css.design.type-scale"],
        vec!["check", "css.design.type-scale", "a", "b"],
        vec!["audit"],
        vec!["audit", "--json"],
        vec!["map"],
        vec!["map", "--data"],
        vec!["map", "a", "b"],
    ] {
        let output = Command::new(BIN).args(&args).output().unwrap();
        let code = output.status.code();
        assert_eq!(code, Some(2), "{args:?}");
        assert!(
            !output.stderr.is_empty(),
            "{args:?} printed no error on stderr"
        );
    }
}

/// A root without the config is an input error for `check`: the checks read
/// the declared scale from it.
#[test]
fn a_check_without_a_config_exits_2() {
    let root = empty_directory("overtruss-web-smoke-no-config");
    let output = Command::new(BIN)
        .args(["check", "css.design.type-scale"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("overtruss-web.json not found"), "{stderr}");
}

/// An audit over a root whose config cannot be read reports both checks as
/// `not run` in the shared artifact, and exits 1: debt is not reported as
/// clean.
#[test]
fn an_audit_without_a_config_reports_its_checks_as_not_run() {
    let root = empty_directory("overtruss-web-smoke-audit-no-config");
    let output = Command::new(BIN)
        .args(["audit", "--json"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(1));
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    assert_eq!(result["schema"], "truss-result/v1");
    assert_eq!(result["kind"], "audit");
    assert_eq!(result["producer"]["tool"], "overtruss-web");
    let outcomes = result["outcomes"].as_array().unwrap();
    assert_eq!(outcomes.len(), 23);
    for outcome in outcomes {
        assert_eq!(outcome["status"], "not_run");
        assert!(
            outcome["detail"]
                .as_str()
                .unwrap()
                .contains("overtruss-web.json not found"),
            "{}",
            outcome["detail"]
        );
    }
}

/// Creates an empty scratch directory under the target directory, so tests
/// write nothing into the checkout.
fn empty_directory(name: &str) -> std::path::PathBuf {
    let dir = std::env::temp_dir()
        .join(format!("overtruss-web-{}-{name}", std::process::id()))
        .join(name);
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    dir
}
