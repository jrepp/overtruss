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
            "javascript.configuration.read-at-entrypoints",
            "typescript.architecture.restricted-named-imports"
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

#[test]
fn check_all_enforces_applicable_trusses_and_respects_baselines() {
    let work =
        std::env::temp_dir().join(format!("overtruss-node-check-all-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    fs::create_dir_all(work.join("src")).unwrap();
    fs::write(work.join("src/a.js"), "try {} catch {}\n").unwrap();
    let failed = run(&["check", "--all"], &work);
    assert_eq!(failed.status.code(), Some(1));
    assert!(String::from_utf8_lossy(&failed.stdout).contains("javascript.errors.empty-catch"));
    assert_eq!(
        run(&["baseline", "javascript.errors.empty-catch"], &work)
            .status
            .code(),
        Some(0)
    );
    let passed = run(&["check", "--all"], &work);
    assert_eq!(passed.status.code(), Some(0));
    assert_eq!(String::from_utf8_lossy(&passed.stdout), "");
    fs::remove_dir_all(&work).unwrap();
}

#[test]
fn map_writes_valid_bundle_with_resolved_import_edges() {
    let work = std::env::temp_dir().join(format!("overtruss-node-map-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    fs::create_dir_all(work.join("src/app")).unwrap();
    fs::create_dir_all(work.join("src/lib")).unwrap();
    fs::write(work.join("package.json"), r#"{"name": "@demo/node-app"}"#).unwrap();
    fs::write(
        work.join("src/app/index.ts"),
        "import { helper } from '../lib/helper.js';\nexport const run = () => helper();\n",
    )
    .unwrap();
    fs::write(
        work.join("src/lib/helper.ts"),
        "export function helper() { try {} catch {} }\n",
    )
    .unwrap();
    let out = work.join("out/map.json");
    let output = Command::new(BIN)
        .args(["map", "--data"])
        .arg(&out)
        .arg(&work)
        .output()
        .unwrap();
    assert_eq!(
        output.status.code(),
        Some(0),
        "{}",
        String::from_utf8_lossy(&output.stderr)
    );
    let bundle: serde_json::Value =
        serde_json::from_str(&fs::read_to_string(&out).unwrap()).unwrap();
    assert_eq!(bundle["schema"], "overtruss/map/v1");
    assert_eq!(bundle["language"], "javascript");
    assert_eq!(bundle["project"], "@demo/node-app");
    assert_eq!(bundle["totals"]["files"], 2);
    assert_eq!(bundle["catalog"].as_array().unwrap().len(), 8);
    let app_unit = bundle["units"]
        .as_array()
        .unwrap()
        .iter()
        .find(|u| u["id"] == "src/app")
        .unwrap();
    assert_eq!(app_unit["depends_on"], serde_json::json!(["src/lib"]));
    assert_eq!(bundle["occurrences"].as_array().unwrap().len(), 1);
    fs::remove_dir_all(&work).unwrap();
}

#[test]
fn monorepo_tsconfig_paths_workspaces_type_boundaries_and_env_variants() {
    let work = std::env::temp_dir().join(format!("overtruss-node-mono-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    fs::create_dir_all(work.join("packages/web/src")).unwrap();
    fs::create_dir_all(work.join("packages/server/src")).unwrap();
    fs::write(
        work.join("package.json"),
        r#"{"workspaces": ["packages/*"]}"#,
    )
    .unwrap();
    fs::write(
        work.join("tsconfig.json"),
        r#"{
          // monorepo path aliases
          "compilerOptions": {
            "baseUrl": ".",
            "paths": {
              "@server/*": ["packages/server/src/*"],
            },
          },
        }"#,
    )
    .unwrap();
    fs::write(
        work.join("packages/server/package.json"),
        r#"{"name": "@acme/server", "main": "src/index.ts"}"#,
    )
    .unwrap();
    fs::write(
        work.join("packages/web/package.json"),
        r#"{"name": "@acme/web", "main": "src/index.ts"}"#,
    )
    .unwrap();
    fs::write(
        work.join("overtruss-node.json"),
        r#"{
          "forbid-type-imports": true,
          "entrypoints": ["packages/server/src/index.ts"],
          "forbid-imports": {
            "packages/web": ["packages/server"]
          }
        }"#,
    )
    .unwrap();
    fs::write(
        work.join("packages/server/src/index.ts"),
        "import '@acme/web';\nexport const port = process.env.PORT;\n",
    )
    .unwrap();
    fs::write(
        work.join("packages/server/src/db.ts"),
        "export type Row = { id: string };\nexport const db = 1;\n",
    )
    .unwrap();
    fs::write(
        work.join("packages/web/src/index.ts"),
        "import { env } from 'node:process';\nimport type { Row } from '@server/db';\nimport '@acme/server';\nexport const api = import.meta.env.VITE_API ?? globalThis.process.env.API ?? env.X;\n",
    )
    .unwrap();

    let cycle = run(&["check", "javascript.architecture.acyclic-modules"], &work);
    assert_eq!(cycle.status.code(), Some(1));
    assert!(String::from_utf8_lossy(&cycle.stdout).contains(
        "packages/server/src/index.ts -> packages/web/src/index.ts -> packages/server/src/index.ts"
    ));

    let boundary = run(&["check", "javascript.architecture.layered-imports"], &work);
    assert_eq!(boundary.status.code(), Some(1));
    let boundary_out = String::from_utf8_lossy(&boundary.stdout);
    assert!(boundary_out.contains("@server/db"), "{boundary_out}");
    assert!(boundary_out.contains("@acme/server"), "{boundary_out}");

    let env_check = run(
        &["check", "javascript.configuration.read-at-entrypoints"],
        &work,
    );
    assert_eq!(env_check.status.code(), Some(1));
    let env_lines: Vec<_> = String::from_utf8_lossy(&env_check.stdout)
        .lines()
        .map(str::to_owned)
        .collect();
    assert_eq!(env_lines.len(), 3, "{env_lines:?}");

    fs::remove_dir_all(&work).unwrap();
}

#[test]
fn forbid_imports_allows_negated_exceptions() {
    let work = std::env::temp_dir().join(format!("overtruss-node-except-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    fs::create_dir_all(work.join("web")).unwrap();
    fs::create_dir_all(work.join("src/shared")).unwrap();
    fs::create_dir_all(work.join("src/server")).unwrap();
    fs::write(
        work.join("overtruss-node.json"),
        r#"{"forbid-imports": {"web": ["src", "!src/shared"]}}"#,
    )
    .unwrap();
    fs::write(work.join("src/shared/format.ts"), "export const fmt = 1;\n").unwrap();
    fs::write(work.join("src/server/db.ts"), "export const db = 1;\n").unwrap();
    fs::write(
        work.join("web/clean.ts"),
        "import { fmt } from '../src/shared/format.js';\nexport const x = fmt;\n",
    )
    .unwrap();
    let clean = run(&["check", "javascript.architecture.layered-imports"], &work);
    assert_eq!(
        clean.status.code(),
        Some(0),
        "{}",
        String::from_utf8_lossy(&clean.stdout)
    );

    fs::write(
        work.join("web/bad.ts"),
        "import { db } from '../src/server/db.js';\nexport const y = db;\n",
    )
    .unwrap();
    let bad = run(&["check", "javascript.architecture.layered-imports"], &work);
    assert_eq!(bad.status.code(), Some(1));
    let out = String::from_utf8_lossy(&bad.stdout);
    assert!(out.contains("web/bad.ts:1"), "{out}");
    assert!(!out.contains("web/clean.ts"), "{out}");

    fs::write(
        work.join("overtruss-node.json"),
        r#"{"forbid-imports": {"web": ["src", "!"]}}"#,
    )
    .unwrap();
    let invalid = run(&["check", "javascript.architecture.layered-imports"], &work);
    assert_eq!(invalid.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&invalid.stderr).contains("invalid target"));
    fs::remove_dir_all(&work).unwrap();
}

#[test]
fn contract_extract_and_standalone_restricted_policy_work() {
    let work = std::env::temp_dir().join(format!("overtruss-node-contract-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    fs::create_dir_all(work.join("src")).unwrap();
    fs::write(
        work.join("src/client.tsx"),
        "import { open as connect } from 'storage';\nexport async function load(id: string) {\n  const res = await apiFetch(`/api/sessions/${id}`, { method: 'GET' });\n  return connect(res);\n}\n",
    )
    .unwrap();
    let policy = work.join("policy.json");
    fs::write(
        &policy,
        r#"{"files": ["**/*.{js,tsx}"], "except": ["src/adapter.ts"], "module": "storage", "name": "open", "reason": "Use adapter."}"#,
    )
    .unwrap();

    let policy_check = Command::new(BIN)
        .args(["check", "typescript.architecture.restricted-named-imports"])
        .arg(&work)
        .arg(&policy)
        .output()
        .unwrap();
    assert_eq!(policy_check.status.code(), Some(1));
    assert!(String::from_utf8_lossy(&policy_check.stdout).contains("storage#open — Use adapter."));

    let extracted = Command::new(BIN)
        .arg("contract-extract")
        .arg(&work)
        .args(["--service", "agent"])
        .output()
        .unwrap();
    assert_eq!(extracted.status.code(), Some(0));
    let bundle: serde_json::Value = serde_json::from_slice(&extracted.stdout).unwrap();
    assert_eq!(bundle["schema"], "overtruss/api-contract/v1");
    let obs = &bundle["observations"][0];
    assert_eq!(obs["file"], "src/client.tsx");
    assert_eq!(obs["service"], "agent");
    assert_eq!(obs["transport"], "apiFetch");
    assert_eq!(obs["method"], "GET");
    assert_eq!(obs["path"], "/api/sessions/{param}");

    fs::remove_dir_all(&work).unwrap();
}
