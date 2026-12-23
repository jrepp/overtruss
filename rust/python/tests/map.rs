//! The `overtruss/map/v1` bundle `overtruss-python map` writes, pinned modulo
//! timing metrics against `tests/goldens/map-v1.json` — matching `overtruss-web`
//! and `overtruss-core` goldens.

use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-python");
const GOLDEN: &str = include_str!("goldens/map-v1.json");

fn scratch_project(name: &str) -> PathBuf {
    let dir = std::env::temp_dir()
        .join(format!("overtruss-python-map-{}", std::process::id()))
        .join(name)
        .join("service");
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(dir.join("src/app")).unwrap();
    fs::create_dir_all(dir.join("src/lib")).unwrap();
    fs::write(
        dir.join("pyproject.toml"),
        "[project]\nname = \"demo-python\"\nversion = \"0.1.0\"\ndependencies = [\"httpx>=0.28,<1\"]\n",
    )
    .unwrap();
    fs::write(
        dir.join("src/app/main.py"),
        "from lib.helper import load\n\n\ndef run() -> int:\n    return load()\n",
    )
    .unwrap();
    fs::write(
        dir.join("src/lib/helper.py"),
        "def load() -> int:\n    try:\n        return 1\n    except ValueError:\n        pass\n    return 0\n",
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

#[test]
fn map_writes_the_shared_bundle() {
    let root = scratch_project("map_writes_the_shared_bundle");
    let record = Command::new(BIN)
        .args(["baseline", "python.errors.empty-catch"])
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
    assert!(stdout.contains("map bundle written to"), "{stdout}");

    let text = fs::read_to_string(root.join(".overtruss/map.json")).unwrap();
    let mut bundle: serde_json::Value = serde_json::from_str(&text).unwrap();
    let metrics = &mut bundle["result"]["metrics"];
    metrics["started_at"] = "1970-01-01T00:00:00Z".into();
    metrics["total_ms"] = 0.into();
    metrics["workers"][0]["ms"] = 0.into();

    let expected: serde_json::Value = serde_json::from_str(GOLDEN).unwrap();
    bundle["result"]["producer"]["version"] = expected["result"]["producer"]["version"].clone();
    let pinned = serde_json::to_string_pretty(&bundle).unwrap();
    assert_eq!(
        format!("{pinned}\n"),
        format!("{}\n", serde_json::to_string_pretty(&expected).unwrap())
    );
    fs::remove_dir_all(root.parent().unwrap()).unwrap();
}

#[test]
fn map_data_names_the_destination() {
    let root = scratch_project("map_data_names_the_destination");
    let out = root.parent().unwrap().join("bundle.json");
    let (status, stdout, stderr) = run_map(&root, &["--data", out.to_str().unwrap()]);
    assert_eq!(status, Some(0), "{stderr}");
    assert!(stdout.contains("map bundle written to"), "{stdout}");
    assert!(out.is_file(), "{out:?}");
    assert!(
        !root.join(".overtruss").exists(),
        "the default path stays unwritten"
    );
    fs::remove_dir_all(root.parent().unwrap()).unwrap();
}

#[test]
fn map_populates_git_metadata_project_name_and_import_edges() {
    let root = scratch_project("map_populates_git_metadata_project_name_and_import_edges");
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

    let output = Command::new(BIN)
        .args(["map", "."])
        .current_dir(&root)
        .output()
        .unwrap();
    assert_eq!(output.status.code(), Some(0));

    let text = fs::read_to_string(root.join(".overtruss/map.json")).unwrap();
    let bundle: serde_json::Value = serde_json::from_str(&text).unwrap();
    assert_eq!(bundle["project"], "demo-python");
    assert!(bundle["result"]["head_commit"].as_str().unwrap().len() >= 40);
    assert_eq!(bundle["result"]["tree_dirty"], false);
    assert!(!bundle["run"]["committed"].as_str().unwrap().is_empty());

    let units = bundle["units"].as_array().unwrap();
    let app = units.iter().find(|u| u["id"] == "src/app").unwrap();
    assert_eq!(app["depends_on"], serde_json::json!(["src/lib"]));
    fs::remove_dir_all(root.parent().unwrap()).unwrap();
}
