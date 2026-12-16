//! The `overtruss/map/v1` bundle `overtruss-web map` writes, pinned modulo
//! the timing metrics against a golden — the way the core crate's goldens
//! pin the shared artifact shapes. The schema's full contract is
//! `truss/schema/map-v1.schema.json`; the golden holds this producer's
//! exact vocabulary, totals, catalog, result, occurrences and units.

use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-web");
const GOLDEN: &str = include_str!("goldens/map-v1.json");

/// A two-file site: a stylesheet holding the one finding, a script with
/// none. Recording the ratchet's count holds the type-scale check to its
/// baseline, so the bundle carries one finding and one ratchet.
fn scratch_site(name: &str) -> PathBuf {
    // One directory per test: cargo runs the tests of one binary in parallel
    // threads of one process, and a shared scratch lets one test's map run
    // write into another's assertions.
    let dir = std::env::temp_dir()
        .join(format!("overtruss-web-map-{}", std::process::id()))
        .join(name)
        .join("site");
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(dir.join("src")).unwrap();
    fs::write(
        dir.join("overtruss-web.json"),
        r#"{"font-sizes": ["16px"], "font-weights": [400]}"#,
    )
    .unwrap();
    fs::write(
        dir.join("site.css"),
        ":root {\n  --scale-label: 16px;\n}\n\n.title {\n  font-size: 19px;\n}\n",
    )
    .unwrap();
    fs::write(
        dir.join("src/app.ts"),
        "const title = document.querySelector(\".title\");\n",
    )
    .unwrap();
    dir
}

fn run_map(root: &Path, args: &[&str]) -> (Option<i32>, String, String) {
    let output = Command::new(BIN)
        .arg("map")
        .args(args)
        .arg(root)
        .output()
        .unwrap();
    (
        output.status.code(),
        String::from_utf8(output.stdout).unwrap(),
        String::from_utf8_lossy(&output.stderr).into_owned(),
    )
}

/// `map` writes the shared bundle to the default path under the root: the
/// audit's own result over the one finding and the one ratchet, the
/// catalog with the recorded allowance, one occurrence per finding, and
/// one unit per measured file. Debt is expected, so the one finding does
/// not fail the map.
#[test]
fn map_writes_the_shared_bundle() {
    let root = scratch_site("map_writes_the_shared_bundle");
    let record = Command::new(BIN)
        .args(["baseline", "css.design.type-scale"])
        .arg(&root)
        .output()
        .unwrap();
    assert_eq!(
        record.status.code(),
        Some(0),
        "{}",
        String::from_utf8_lossy(&record.stderr)
    );

    let (status, stdout, stderr) = run_map(&root, &[]);
    assert_eq!(status, Some(0), "{stderr}");
    assert!(stdout.contains("23 trusses, 1 with findings"), "{stdout}");

    let text = fs::read_to_string(root.join(".overtruss/map.json")).unwrap();
    let mut bundle: serde_json::Value = serde_json::from_str(&text).unwrap();
    // The timing metrics vary run to run; every other byte is pinned. Both
    // sides re-serialize through the same canonical form, so only content
    // differs, never key order.
    let metrics = &mut bundle["result"]["metrics"];
    metrics["started_at"] = "1970-01-01T00:00:00Z".into();
    metrics["total_ms"] = 0.into();
    metrics["workers"][0]["ms"] = 0.into();
    // The golden pins a representative producer version; the binary reports
    // the workspace's own, which moves with releases. Compare content, not
    // the release stamp.
    let expected: serde_json::Value = serde_json::from_str(GOLDEN).unwrap();
    bundle["result"]["producer"]["version"] = expected["result"]["producer"]["version"].clone();
    let pinned = serde_json::to_string_pretty(&bundle).unwrap();
    assert_eq!(
        format!("{pinned}\n"),
        format!("{}\n", serde_json::to_string_pretty(&expected).unwrap())
    );
}

/// `--data` names the destination instead of the default path under the
/// root, as given.
#[test]
fn map_data_names_the_destination() {
    let root = scratch_site("map_data_names_the_destination");
    let out = root.parent().unwrap().join("bundle.json");
    let (status, stdout, stderr) = run_map(&root, &["--data", out.to_str().unwrap()]);
    assert_eq!(status, Some(0), "{stderr}");
    assert!(stdout.contains("map bundle written to"), "{stdout}");
    assert!(out.is_file(), "{out:?}");
    assert!(
        !root.join(".overtruss").exists(),
        "the default path stays unwritten"
    );
}

#[test]
fn map_populates_git_metadata_project_name_and_import_edges() {
    let root = scratch_site("map_populates_git_metadata_project_name_and_import_edges");
    fs::write(root.join("tokens.css"), ":root { --ink: #161616; }\n").unwrap();
    fs::write(
        root.join("site.css"),
        "@import \"./tokens.css\";\n.title { font-size: 16px; color: var(--ink); }\n",
    )
    .unwrap();
    fs::write(
        root.join("src/app.ts"),
        "import \"../site.css\";\nexport const ok = true;\n",
    )
    .unwrap();

    // Initialize a git repo so head_commit, tree_dirty, and run.committed are populated.
    for args in [
        &["init", "-q"][..],
        &["config", "user.email", "test@example.com"][..],
        &["config", "user.name", "Test"][..],
        &["add", "."][..],
        &["commit", "-q", "-m", "init"][..],
    ] {
        let st = Command::new("git")
            .args(args)
            .current_dir(&root)
            .status()
            .unwrap();
        assert!(st.success(), "git {args:?} failed");
    }

    // Invoke with `.` as the root to verify project name canonicalization.
    let output = Command::new(BIN)
        .args(["map", "."])
        .current_dir(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(0));

    let text = fs::read_to_string(root.join(".overtruss/map.json")).unwrap();
    let bundle: serde_json::Value = serde_json::from_str(&text).unwrap();
    assert_eq!(bundle["project"], "site");
    assert!(bundle["result"]["head_commit"].as_str().unwrap().len() >= 40);
    assert_eq!(bundle["result"]["tree_dirty"], false);
    assert!(!bundle["run"]["committed"].as_str().unwrap().is_empty());

    let units = bundle["units"].as_array().unwrap();
    let site_css = units.iter().find(|u| u["id"] == "site.css").unwrap();
    assert_eq!(site_css["depends_on"], serde_json::json!(["tokens.css"]));
    let app_ts = units.iter().find(|u| u["id"] == "src/app.ts").unwrap();
    assert_eq!(app_ts["depends_on"], serde_json::json!(["site.css"]));
}
