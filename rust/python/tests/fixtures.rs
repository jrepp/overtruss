//! Replays the Python fixture pairs through the built `overtruss-python`
//! executable: every negative root reports its exact recorded diagnostics,
//! every positive root reports nothing, the acceptance matrix covers every
//! truss `list` prints (plus any named regression directories), and baselines,
//! map bundles, and pyproject/JSON configs satisfy the producer contract.

use std::collections::BTreeSet;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, Output};

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-python");

#[derive(serde::Deserialize)]
#[serde(deny_unknown_fields)]
struct Index {
    schema: String,
    language: String,
    fixtures: String,
    cases: Vec<Case>,
}

#[derive(serde::Deserialize)]
#[serde(deny_unknown_fields)]
struct Case {
    truss: String,
    kind: String,
    negative: String,
    positive: String,
    measurement: usize,
    #[serde(default)]
    regressions: Vec<Regression>,
}

#[derive(serde::Deserialize)]
#[serde(deny_unknown_fields)]
struct Regression {
    name: String,
    count: usize,
}

fn manifest_dir() -> &'static Path {
    Path::new(env!("CARGO_MANIFEST_DIR"))
}

fn fixtures_dir() -> PathBuf {
    manifest_dir().join("tests/fixtures")
}

fn fixture_root(code: &str, side: &str) -> PathBuf {
    fixtures_dir().join(code).join(side)
}

fn run(args: &[&str], root: &Path) -> Output {
    Command::new(BIN).args(args).arg(root).output().unwrap()
}

fn codes() -> Vec<String> {
    let output = Command::new(BIN).arg("list").output().unwrap();
    assert!(output.status.success());
    String::from_utf8(output.stdout)
        .unwrap()
        .lines()
        .filter_map(|line| line.split_whitespace().next().map(str::to_owned))
        .collect()
}

fn selected_codes() -> Vec<String> {
    let all = codes();
    if let Ok(target) = std::env::var("OVERTRUSS_REGRESSION_CODE")
        && !target.trim().is_empty()
    {
        assert!(
            all.contains(&target),
            "OVERTRUSS_REGRESSION_CODE={target} is not in `overtruss-python list`"
        );
        return vec![target];
    }
    all
}

fn directories(path: &Path) -> BTreeSet<String> {
    let Ok(entries) = fs::read_dir(path) else {
        return BTreeSet::new();
    };
    entries
        .map(|entry| entry.unwrap())
        .filter(|entry| entry.file_type().unwrap().is_dir())
        .map(|entry| entry.file_name().into_string().unwrap())
        .collect()
}

#[test]
fn the_matrix_covers_every_truss_with_its_measurement() {
    let text = fs::read_to_string(manifest_dir().join("acceptance.yml")).unwrap();
    let index: Index = serde_yaml_ng::from_str(&text).unwrap();
    assert_eq!(index.schema, "truss-acceptance/v1");
    assert_eq!(index.language, "python");
    assert_eq!(index.fixtures, "rust/python/tests/fixtures");

    let all_codes = codes();
    let indexed: Vec<String> = index.cases.iter().map(|c| c.truss.clone()).collect();
    assert_eq!(indexed, all_codes);
    assert_eq!(
        directories(&fixtures_dir()),
        all_codes.iter().cloned().collect::<BTreeSet<_>>()
    );

    for case in &index.cases {
        assert!(matches!(case.kind.as_str(), "ratchet" | "structural"));
        let neg_dir = fixtures_dir().join(&case.negative);
        let pos_dir = fixtures_dir().join(&case.positive);
        assert!(neg_dir.is_dir(), "missing {}", neg_dir.display());
        assert!(pos_dir.is_dir(), "missing {}", pos_dir.display());
        let recorded = fs::read_to_string(neg_dir.join("findings.txt")).unwrap();
        assert_eq!(
            case.measurement,
            recorded.lines().count(),
            "{}: measurement mismatch",
            case.truss
        );
        let recorded_regs: BTreeSet<_> = case.regressions.iter().map(|r| r.name.clone()).collect();
        assert_eq!(
            recorded_regs.len(),
            case.regressions.len(),
            "{}",
            case.truss
        );
        assert_eq!(
            directories(&fixtures_dir().join(&case.truss).join("regressions")),
            recorded_regs,
            "{}: unregistered regression directory",
            case.truss
        );
        for reg in &case.regressions {
            assert!(reg.count > 0, "{}/{}", case.truss, reg.name);
            let reg_dir = fixtures_dir()
                .join(&case.truss)
                .join("regressions")
                .join(&reg.name);
            assert!(
                reg_dir.join("bad").is_dir(),
                "missing {}/bad",
                reg_dir.display()
            );
            assert!(
                reg_dir.join("good").is_dir(),
                "missing {}/good",
                reg_dir.display()
            );
        }
    }
}

#[test]
fn a_bad_root_reports_its_recorded_findings() {
    let text = fs::read_to_string(manifest_dir().join("acceptance.yml")).unwrap();
    let index: Index = serde_yaml_ng::from_str(&text).unwrap();
    for code in selected_codes() {
        let case = index.cases.iter().find(|c| c.truss == code).unwrap();
        let root = fixtures_dir().join(&case.negative);
        let output = run(&["check", &code], &root);
        assert_eq!(
            output.status.code(),
            Some(1),
            "{code}: stderr={}",
            String::from_utf8_lossy(&output.stderr)
        );
        let recorded = fs::read_to_string(root.join("findings.txt")).unwrap();
        assert_eq!(
            String::from_utf8(output.stdout).unwrap(),
            recorded,
            "{code}"
        );
        for reg in &case.regressions {
            let reg_bad = fixtures_dir()
                .join(&code)
                .join("regressions")
                .join(&reg.name)
                .join("bad");
            let reg_out = run(&["check", &code], &reg_bad);
            assert_eq!(reg_out.status.code(), Some(1), "{code}/{}", reg.name);
            let reg_recorded = fs::read_to_string(reg_bad.join("findings.txt")).unwrap();
            assert_eq!(reg_recorded.lines().count(), reg.count);
            assert_eq!(String::from_utf8(reg_out.stdout).unwrap(), reg_recorded);
        }
    }
}

#[test]
fn a_clean_root_reports_nothing() {
    let text = fs::read_to_string(manifest_dir().join("acceptance.yml")).unwrap();
    let index: Index = serde_yaml_ng::from_str(&text).unwrap();
    for code in selected_codes() {
        let case = index.cases.iter().find(|c| c.truss == code).unwrap();
        let root = fixtures_dir().join(&case.positive);
        let output = run(&["check", &code], &root);
        assert_eq!(
            (
                output.status.code(),
                String::from_utf8(output.stdout).unwrap().as_str()
            ),
            (Some(0), ""),
            "{code}: stderr={}",
            String::from_utf8_lossy(&output.stderr)
        );
        for reg in &case.regressions {
            let reg_dir = fixtures_dir()
                .join(&code)
                .join("regressions")
                .join(&reg.name);
            let good = if reg_dir.join("good").is_dir() {
                reg_dir.join("good")
            } else {
                reg_dir.join("clean")
            };
            let reg_out = run(&["check", &code], &good);
            assert_eq!(reg_out.status.code(), Some(0), "{code}/{}", reg.name);
            assert_eq!(String::from_utf8_lossy(&reg_out.stdout), "");
        }
    }
}

#[test]
fn a_truss_without_its_declaration_cannot_check() {
    let root = fixture_root("python.errors.empty-catch", "bad");
    let output = run(
        &["check", "python.configuration.read-at-entrypoints"],
        &root,
    );
    assert_eq!(output.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&output.stderr).contains("no entrypoints are declared"));
}

#[test]
fn audit_emits_truss_result_v1_and_excludes_undeclared_checks() {
    let root = fixture_root("python.errors.empty-catch", "bad");
    let output = run(&["audit", "--json"], &root);
    assert_eq!(output.status.code(), Some(0));
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    assert_eq!(result["schema"], "truss-result/v1");
    assert_eq!(result["producer"]["tool"], "overtruss-python");
    let outcome = result["outcomes"]
        .as_array()
        .unwrap()
        .iter()
        .find(|o| o["truss_code"] == "python.errors.empty-catch")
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
            "python.architecture.layered-imports",
            "python.architecture.restricted-named-imports",
            "python.configuration.read-at-entrypoints",
            "python.workspace.dependencies-have-version-constraints",
        ]
    );
}

#[test]
fn baseline_ratchet_check_all_and_map_bundle_work_end_to_end() {
    let work = std::env::temp_dir().join(format!("overtruss-python-e2e-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    fs::create_dir_all(work.join("src/app")).unwrap();
    fs::create_dir_all(work.join("src/lib")).unwrap();
    fs::write(
        work.join("pyproject.toml"),
        "[project]\nname = \"demo-py\"\nversion = \"0.1.0\"\ndependencies = [\"httpx>=0.28,<1\"]\n",
    )
    .unwrap();
    fs::write(
        work.join("src/app/main.py"),
        "from app import main as _self\nfrom lib.helper import load\n\ndef run() -> int:\n    return load()\n",
    )
    .unwrap();
    fs::write(
        work.join("src/lib/helper.py"),
        "def load() -> int:\n    try:\n        return 1\n    except ValueError:\n        pass\n    return 0\n",
    )
    .unwrap();

    let code = "python.errors.empty-catch";
    assert_eq!(run(&["check", "--all"], &work).status.code(), Some(1));
    assert_eq!(run(&["baseline", code], &work).status.code(), Some(0));
    assert_eq!(run(&["check", "--all"], &work).status.code(), Some(0));

    let out = work.join("out/map.json");
    let map_out = Command::new(BIN)
        .args(["map", "--data"])
        .arg(&out)
        .arg(&work)
        .output()
        .unwrap();
    assert_eq!(
        map_out.status.code(),
        Some(0),
        "{}",
        String::from_utf8_lossy(&map_out.stderr)
    );
    let bundle: serde_json::Value =
        serde_json::from_str(&fs::read_to_string(&out).unwrap()).unwrap();
    assert_eq!(bundle["schema"], "overtruss/map/v1");
    assert_eq!(bundle["language"], "python");
    assert_eq!(bundle["project"], "demo-py");
    assert_eq!(bundle["catalog"].as_array().unwrap().len(), 11);
    let app_unit = bundle["units"]
        .as_array()
        .unwrap()
        .iter()
        .find(|u| u["id"] == "src/app")
        .unwrap();
    assert_eq!(app_unit["depends_on"], serde_json::json!(["src/lib"]));

    // Growing debt past the recorded baseline fails `check` and refuses unreasoned `baseline`.
    fs::write(
        work.join("src/lib/helper.py"),
        "def load() -> int:\n    try:\n        return 1\n    except ValueError:\n        pass\n    try:\n        return 2\n    except KeyError:\n        ...\n    return 0\n",
    )
    .unwrap();
    let grown = run(&["check", code], &work);
    assert_eq!(grown.status.code(), Some(1));
    assert!(String::from_utf8_lossy(&grown.stdout).contains("src/lib: 2 measured, 1 allowed"));
    assert_eq!(run(&["baseline", code], &work).status.code(), Some(2));
    assert_eq!(
        Command::new(BIN)
            .args(["baseline", code])
            .arg(&work)
            .args(["--grow-reason", "migrating legacy parser"])
            .output()
            .unwrap()
            .status
            .code(),
        Some(0)
    );

    fs::remove_dir_all(&work).unwrap();
}

#[test]
fn dual_configs_fail_and_standalone_policy_json_works() {
    let work = std::env::temp_dir().join(format!("overtruss-python-cfg-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    fs::create_dir_all(work.join("src")).unwrap();
    fs::write(work.join("overtruss-python.json"), r#"{"file-lines": 500}"#).unwrap();
    fs::write(
        work.join("pyproject.toml"),
        "[tool.overtruss]\nfile-lines = 500\n",
    )
    .unwrap();
    fs::write(work.join("src/a.py"), "from storage import open\n").unwrap();

    let conflict = run(&["audit"], &work);
    assert_eq!(conflict.status.code(), Some(2));
    assert!(
        String::from_utf8_lossy(&conflict.stderr)
            .contains("both overtruss-python.json and pyproject.toml")
    );

    fs::remove_file(work.join("pyproject.toml")).unwrap();
    let policy = work.join("policy.json");
    fs::write(
        &policy,
        r#"{"files": ["src/**/*.py"], "except": ["src/adapter.py"], "module": "storage", "name": "open", "reason": "Use src.adapter."}"#,
    )
    .unwrap();
    let policy_check = Command::new(BIN)
        .args(["check", "python.architecture.restricted-named-imports"])
        .arg(&work)
        .arg(&policy)
        .output()
        .unwrap();
    assert_eq!(policy_check.status.code(), Some(1));
    assert!(
        String::from_utf8_lossy(&policy_check.stdout).contains("storage#open — Use src.adapter.")
    );
    fs::remove_dir_all(&work).unwrap();
}
