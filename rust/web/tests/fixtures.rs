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
    for code in [
        "css.design.type-scale",
        "css.design.type-weight-set",
        "css.design.tokens-defined",
        "css.design.spacing-scale",
        "css.design.color-palette",
        "css.design.border-radius",
        "css.design.grid-ratio",
        "html.a11y.document-language",
        "html.a11y.document-title",
        "html.a11y.landmarks",
        "html.a11y.heading-order",
        "html.a11y.accessible-name",
        "html.a11y.label-in-name",
        "html.a11y.image-alternative",
        "html.a11y.aria-references",
        "html.a11y.aria-roles",
        "html.a11y.focusable-hidden",
        "html.a11y.tabindex",
        "html.a11y.nested-interactive",
        "html.a11y.table-headers",
        "css.a11y.focus-visible",
        "css.a11y.reduced-motion",
        "css.a11y.contrast",
    ] {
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
    for code in [
        "css.design.type-scale",
        "css.design.type-weight-set",
        "css.design.tokens-defined",
        "css.design.spacing-scale",
        "css.design.color-palette",
        "css.design.border-radius",
        "css.design.grid-ratio",
        "html.a11y.document-language",
        "html.a11y.document-title",
        "html.a11y.landmarks",
        "html.a11y.heading-order",
        "html.a11y.accessible-name",
        "html.a11y.label-in-name",
        "html.a11y.image-alternative",
        "html.a11y.aria-references",
        "html.a11y.aria-roles",
        "html.a11y.focusable-hidden",
        "html.a11y.tabindex",
        "html.a11y.nested-interactive",
        "html.a11y.table-headers",
        "css.a11y.focus-visible",
        "css.a11y.reduced-motion",
        "css.a11y.contrast",
    ] {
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
    assert_eq!(outcomes.len(), 23);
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
    // The root references two tokens it never defines, one through a
    // fallback; both are findings.
    assert_eq!(outcomes[2]["truss_code"], "css.design.tokens-defined");
    assert_eq!(outcomes[2]["status"], "violation");
    assert_eq!(outcomes[2]["existing_count"], 2);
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
        text.contains("23 audited: 2 with findings, 7 clean, 14 not run"),
        "{text}"
    );
    assert!(text.contains("where: . 5"), "{text}");
    assert!(
        text.contains("e.g.:  font-weight 550 is not in the declared weight set"),
        "{text}"
    );
    assert!(text.contains("css.design.tokens-defined"), "{text}");
    assert!(
        text.contains("Custom-property references resolve to defined tokens"),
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

/// A file that fails to parse leaves the token check unable to answer: the
/// run names the file on stderr and exits 2, while the findings of the
/// files that parsed stay on stdout. The audit reports the same partial
/// shape in the shared artifact: the outcome is `not run` with the file
/// named, and its retained findings are counted.
#[test]
fn an_unparsable_file_makes_the_token_outcome_partial() {
    let root = copy_root("css.design.tokens-defined", "bad", "unparsable-script");
    fs::write(root.join("src/broken.ts"), "const broken = (").unwrap();
    let output = Command::new(BIN)
        .args(["check", "css.design.tokens-defined"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stdout = String::from_utf8(output.stdout).unwrap();
    let recorded = fs::read_to_string(root.join("findings.txt")).unwrap();
    assert_eq!(stdout, recorded, "the parsed files' findings stay visible");
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("src/broken.ts"), "{stderr}");

    let output = Command::new(BIN)
        .args(["audit", "--json"])
        .arg(&root)
        .output()
        .unwrap();
    // The audit exits 1: a check could not run over the whole root.
    assert_eq!(output.status.code(), Some(1));
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    let outcomes = result["outcomes"].as_array().unwrap();
    assert_eq!(outcomes.len(), 23);
    let tokens = &outcomes[2];
    assert_eq!(tokens["truss_code"], "css.design.tokens-defined");
    assert_eq!(tokens["status"], "not_run");
    assert_eq!(tokens["existing_count"], 5);
    assert!(
        tokens["detail"].as_str().unwrap().contains("src/broken.ts"),
        "{}",
        tokens["detail"]
    );
    assert_eq!(tokens["sites"][0]["count"], 2);
    assert_eq!(tokens["sites"][1]["count"], 3);
    // A structural check takes no baseline: a recorded one is invalid
    // input, never a ratchet the check is held to. The unparsable file is
    // removed first so the run itself can run.
    fs::remove_file(root.join("src/broken.ts")).unwrap();
    fs::create_dir_all(root.join("truss/baselines")).unwrap();
    fs::write(
        root.join("truss/baselines/css.design.tokens-defined.txt"),
        "1 site.css var(--space-base)\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "css.design.tokens-defined"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("takes no baseline"), "{stderr}");
}

/// A block left open at the end of a component file is invalid input, the
/// same partial shape an unparsable file reports: the token check keeps
/// the parsed findings on stdout, names the host file on stderr and exits
/// 2; the font checks exit 2 without findings; the audit reports every
/// outcome `not run` with the block named.
#[test]
fn an_unclosed_block_is_an_input_error() {
    let root = copy_root("css.design.tokens-defined", "bad", "unclosed-style");
    fs::write(
        root.join("src/Card.astro"),
        "<section>\n  <style>\n    .badge {\n      color: var(--color-canvas);\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "css.design.tokens-defined"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(
        stderr.contains("src/Card.astro: unclosed <style> block"),
        "{stderr}"
    );
    let stdout = String::from_utf8(output.stdout).unwrap();
    assert!(stdout.contains("site.css var(--space-base)"), "{stdout}");

    let root = copy_root("css.design.type-scale", "bad", "unclosed-style");
    fs::write(
        root.join("src/Card.astro"),
        "<style>\n.hero {\n  font-size: 19px;\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "css.design.type-scale"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(
        stderr.contains("src/Card.astro: unclosed <style> block"),
        "{stderr}"
    );
    assert!(output.stdout.is_empty(), "the ratchet prints no findings");

    let output = Command::new(BIN)
        .args(["audit", "--json"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(1));
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    let outcomes = result["outcomes"].as_array().unwrap();
    assert_eq!(outcomes.len(), 23);
    // Every check that reads stylesheets reports the open block; the checks
    // that need configuration the root does not give say so instead.
    for outcome in outcomes {
        assert_eq!(outcome["status"], "not_run", "{}", outcome["truss_code"]);
        let code = outcome["truss_code"].as_str().unwrap();
        let detail = outcome["detail"].as_str().unwrap();
        if code.starts_with("html.") || code == "css.a11y.contrast" {
            assert!(detail.starts_with("needs "), "{code}: {detail}");
        } else {
            assert!(
                detail.contains("unclosed <style> block"),
                "{code}: {detail}"
            );
        }
    }
}

/// Without `a11y-documents` the document checks have nothing to read: `check`
/// exits 2 naming the key, and the audit reports each as not run with the
/// key named, yet still succeeds, because the project did not ask for them.
#[test]
fn the_document_checks_need_a11y_documents() {
    let root = copy_root("css.design.type-scale", "bad", "no-documents");
    let output = Command::new(BIN)
        .args(["check", "html.a11y.landmarks"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("needs a11y-documents"), "{stderr}");
    let output = Command::new(BIN)
        .args(["check", "css.a11y.contrast"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    assert!(
        String::from_utf8_lossy(&output.stderr)
            .contains("needs contrast-pairs and contrast-themes")
    );

    let output = Command::new(BIN)
        .args(["audit", "--json"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(0));
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    let outcomes = result["outcomes"].as_array().unwrap();
    let not_run: Vec<_> = outcomes
        .iter()
        .filter(|outcome| outcome["status"] == "not_run")
        .collect();
    assert_eq!(
        not_run.len(),
        14,
        "13 document checks and the contrast check"
    );
    assert!(
        not_run
            .iter()
            .all(|outcome| outcome["detail"].as_str().unwrap().starts_with("needs "))
    );
}

/// A code sample that *shows* template syntax is final content: documentation
/// about a template language must not read as an unrendered page.
#[test]
fn template_syntax_inside_a_code_sample_is_final_markup() {
    let root = copy_root("html.a11y.landmarks", "clean", "code-sample-marker");
    fs::write(
        root.join("pages/sample.html"),
        "<!doctype html>\n<html lang=\"en\">\n<title>T</title>\n<main>\n<h1>Path templates</h1>\n<p>Variables render into <code>path_template</code>:</p>\n<pre><code>path_template:\n  \"leaser/{{prop.bu}}/{{req.kind}}s\"\n</code></pre>\n</main>\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "html.a11y.landmarks"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(
        output.status.code(),
        Some(0),
        "{}",
        String::from_utf8_lossy(&output.stderr)
    );
}

/// A document that still holds a template marker is not final markup: it is
/// invalid input, exit 2, never a silent skip or a finding.
#[test]
fn an_unrendered_template_marker_is_invalid_input() {
    let root = copy_root("html.a11y.landmarks", "clean", "template-marker");
    fs::write(
        root.join("pages/template.html"),
        "<!doctype html>\n<html lang=\"en\">\n<title>T</title>\n<main>\n<h1>{{ title }}</h1>\n</main>\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "html.a11y.landmarks"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(
        stderr.contains("pages/template.html:5: unrendered template marker `{{`"),
        "{stderr}"
    );
    let output = Command::new(BIN)
        .args(["audit", "--json"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(1), "a check could not run");
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    let landmarks = result["outcomes"]
        .as_array()
        .unwrap()
        .iter()
        .find(|outcome| outcome["truss_code"] == "html.a11y.landmarks")
        .unwrap();
    assert_eq!(landmarks["status"], "not_run");
    assert!(
        landmarks["detail"]
            .as_str()
            .unwrap()
            .contains("template marker")
    );
}

/// An accessibility check is structural: a recorded baseline is invalid
/// input, and the contrast config is validated at the boundary.
#[test]
fn accessibility_trusses_take_no_baseline_and_validate_their_config() {
    let root = copy_root("html.a11y.tabindex", "bad", "a11y-baseline");
    fs::create_dir_all(root.join("truss/baselines")).unwrap();
    fs::write(
        root.join("truss/baselines/html.a11y.tabindex.txt"),
        "1 pages/order.html x\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "html.a11y.tabindex"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&output.stderr).contains("takes no baseline"));
    let output = Command::new(BIN)
        .args(["baseline", "html.a11y.tabindex"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));

    let root = copy_root("css.a11y.contrast", "bad", "contrast-config");
    fs::write(
        root.join("overtruss-web.json"),
        r#"{"font-sizes": [], "font-weights": [], "contrast-pairs": [{"foreground": "--text", "background": "--surface", "kind": "large"}], "contrast-themes": [":root"]}"#,
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "css.a11y.contrast"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&output.stderr).contains("contrast-pairs[0].kind"));
}

/// A color the stylesheets do not resolve to a static value is invalid
/// input, never a pass.
#[test]
fn an_unresolvable_contrast_color_is_invalid_input() {
    let root = copy_root("css.a11y.contrast", "clean", "contrast-unresolved");
    fs::write(
        root.join("theme.css"),
        ":root { --surface: #fff; --text: currentcolor; }\n[data-theme=dark] { --surface: #000; --text: #fff; }\n",
    )
    .unwrap();
    let output = Command::new(BIN)
        .args(["check", "css.a11y.contrast"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("not a static sRGB color"), "{stderr}");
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
