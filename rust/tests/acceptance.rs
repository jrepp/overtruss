use std::collections::BTreeSet;
use std::fs;
use std::path::Path;
use std::process::Command;

const BIN: &str = env!("CARGO_BIN_EXE_overtruss-rust");

/// The acceptance index, in the schema the Go matrix uses.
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
    kind: Kind,
    negative: String,
    positive: String,
    #[serde(default)]
    regressions: Vec<Regression>,
}

#[derive(serde::Deserialize)]
#[serde(rename_all = "kebab-case")]
enum Kind {
    Manifest,
    Program,
}

#[derive(serde::Deserialize)]
#[serde(deny_unknown_fields)]
struct Regression {
    name: String,
    /// The exact number of findings the negative workspace contributes.
    count: usize,
}

fn repository() -> &'static Path {
    Path::new(env!("CARGO_MANIFEST_DIR")).parent().unwrap()
}

fn index() -> Index {
    let text = fs::read_to_string(repository().join("rust/acceptance.yml")).unwrap();
    let index: Index = serde_yaml_ng::from_str(&text).unwrap();
    assert_eq!(index.schema, "truss-acceptance/v1");
    assert_eq!(index.language, "rust");
    index
}

fn listed() -> Vec<(String, String)> {
    let catalog = Command::new(BIN).arg("list").output().unwrap();
    assert!(catalog.status.success());
    String::from_utf8(catalog.stdout)
        .unwrap()
        .lines()
        .map(|line| {
            let (code, title) = line.split_once("  ").unwrap();
            (code.to_owned(), title.to_owned())
        })
        .collect()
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

/// Every truss has exactly one case, in catalog order, and every regression
/// directory is registered: an unrecorded pair or a record without its pair
/// fails here before the matrix runs.
#[test]
fn acceptance_index_covers_every_truss() {
    let index = index();
    let fixtures = repository().join(&index.fixtures);
    let cases: Vec<_> = index.cases.iter().map(|case| case.truss.as_str()).collect();
    let catalog = listed();
    let codes: Vec<_> = catalog.iter().map(|(code, _)| code.as_str()).collect();
    assert_eq!(cases, codes);
    assert_eq!(
        directories(&fixtures),
        codes.iter().map(|code| (*code).to_owned()).collect()
    );
    for case in &index.cases {
        let manifest = case.truss.starts_with("rust.workspace.");
        assert_eq!(
            matches!(case.kind, Kind::Manifest),
            manifest,
            "{}",
            case.truss
        );
        let recorded: BTreeSet<_> = case.regressions.iter().map(|r| r.name.clone()).collect();
        assert_eq!(recorded.len(), case.regressions.len(), "{}", case.truss);
        assert_eq!(
            directories(&fixtures.join(&case.truss).join("regressions")),
            recorded,
            "{}",
            case.truss
        );
        let mut workspaces = vec![case.negative.clone(), case.positive.clone()];
        for regression in &case.regressions {
            assert!(regression.count > 0, "{} {}", case.truss, regression.name);
            for side in ["bad", "good"] {
                let pair = format!("{}/regressions/{}/{side}", case.truss, regression.name);
                workspaces.push(pair);
            }
        }
        for workspace in workspaces {
            assert!(
                fixtures.join(&workspace).join("Cargo.toml").is_file(),
                "{workspace} has no Cargo.toml"
            );
        }
    }
}

/// Runs the matrix through the executable, one thread per truss. Set
/// OVERTRUSS_REGRESSION_CODE to replay a single truss.
#[test]
fn truss_acceptance() {
    let index = index();
    let fixtures = repository().join(&index.fixtures);
    let wanted = std::env::var("OVERTRUSS_REGRESSION_CODE").unwrap_or_default();
    assert!(
        wanted.is_empty() || index.cases.iter().any(|case| case.truss == wanted),
        "unknown Rust truss {wanted}"
    );
    std::thread::scope(|scope| {
        for case in &index.cases {
            if !wanted.is_empty() && case.truss != wanted {
                continue;
            }
            let fixtures = &fixtures;
            scope.spawn(move || {
                rejects(&case.truss, &fixtures.join(&case.negative), None);
                accepts(&case.truss, &fixtures.join(&case.positive));
                for regression in &case.regressions {
                    let pair = fixtures
                        .join(&case.truss)
                        .join("regressions")
                        .join(&regression.name);
                    rejects(&case.truss, &pair.join("bad"), Some(regression.count));
                    accepts(&case.truss, &pair.join("good"));
                }
            });
        }
    });
}

fn check(code: &str, workspace: &Path) -> (Option<i32>, String) {
    let result = Command::new(BIN)
        .args(["check", code, "--manifest-path"])
        .arg(workspace.join("Cargo.toml"))
        .output()
        .unwrap();
    let stderr = String::from_utf8_lossy(&result.stderr);
    assert!(
        matches!(result.status.code(), Some(0 | 1)),
        "{code} at {}: {stderr}",
        workspace.display()
    );
    (
        result.status.code(),
        String::from_utf8(result.stdout).unwrap(),
    )
}

/// The negative workspace reports exactly its recorded diagnostics.
fn rejects(code: &str, workspace: &Path, count: Option<usize>) {
    let at = workspace.display();
    let (status, findings) = check(code, workspace);
    assert_eq!(status, Some(1), "{code} accepts {at}");
    let recorded = fs::read_to_string(workspace.join("findings.txt")).unwrap();
    assert_eq!(findings, recorded, "{code} at {at}");
    if let Some(count) = count {
        assert_eq!(findings.lines().count(), count, "{code} at {at}");
    }
}

/// The positive workspace reports nothing.
fn accepts(code: &str, workspace: &Path) {
    let (status, findings) = check(code, workspace);
    assert_eq!(
        (status, findings.as_str()),
        (Some(0), ""),
        "{code} rejects {}",
        workspace.display()
    );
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

#[test]
fn a_layer_check_without_a_declaration_is_invalid_input() {
    let dir = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/fixtures/rust.architecture.acyclic-modules/good");
    let result = Command::new(BIN)
        .args(["check", "rust.architecture.layered-imports"])
        .current_dir(&dir)
        .output()
        .unwrap();
    assert_eq!(result.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&result.stderr).contains("no architecture is declared"));
}

#[test]
fn graph_exports_resolved_call_edges() {
    let dir = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/fixtures/rust.architecture.effect-free-layers/bad");
    let result = Command::new(BIN)
        .arg("graph")
        .current_dir(&dir)
        .output()
        .unwrap();
    assert_eq!(result.status.code(), Some(0));
    let graph = String::from_utf8(result.stdout).unwrap();
    assert!(graph.contains("overtruss/rust-item-graph/v1"));
    assert!(graph.contains("std::time::Instant::now"));
    assert!(graph.contains("std::io::stdio::_print"));
}

#[test]
fn version_reports_the_cargo_package_version() {
    let output = Command::new(BIN).arg("version").output().unwrap();
    assert!(output.status.success());
    assert_eq!(
        String::from_utf8(output.stdout).unwrap(),
        format!("overtruss-rust v{}\n", env!("CARGO_PKG_VERSION"))
    );
}

#[test]
fn every_catalog_row_matches_the_stock_text() {
    #[derive(serde::Serialize)]
    struct CatalogText<'a> {
        code: &'a str,
        title: &'a str,
        rule: &'a str,
        fix: &'a str,
    }
    const GOLDEN_CATALOG: &str = include_str!("goldens/catalog-v1.json");
    let fixtures = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures");
    let work = std::env::temp_dir().join(format!("overtruss-rust-cat-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&work);
    std::fs::create_dir_all(&work).unwrap();
    let data = work.join("map.json");
    let out = Command::new(BIN)
        .args(["map", "--data"])
        .arg(&data)
        .arg("--manifest-path")
        .arg(fixtures.join("rust.architecture.acyclic-modules/good/Cargo.toml"))
        .output()
        .unwrap();
    assert_eq!(out.status.code(), Some(0));
    let bundle: serde_json::Value = serde_json::from_slice(&std::fs::read(&data).unwrap()).unwrap();
    let rows: Vec<CatalogText> = bundle["catalog"]
        .as_array()
        .unwrap()
        .iter()
        .map(|entry| CatalogText {
            code: entry["code"].as_str().unwrap(),
            title: entry["title"].as_str().unwrap(),
            rule: entry["rule"].as_str().unwrap(),
            fix: entry["fix"].as_str().unwrap(),
        })
        .collect();
    assert_eq!(
        format!("{}\n", serde_json::to_string_pretty(&rows).unwrap()),
        GOLDEN_CATALOG
    );
}

/// A layer check where no layers are declared does not apply: the audit
/// lists it as excluded, with the reason, and still exits 0.
#[test]
fn audit_inventories_every_truss_and_fails_only_when_a_check_cannot_run() {
    let fixtures = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures");
    let audit = |workspace: &str| {
        Command::new(BIN)
            .args(["audit", "--json", "--manifest-path"])
            .arg(fixtures.join(workspace).join("Cargo.toml"))
            .output()
            .unwrap()
    };
    let debt = audit("rust.architecture.layered-imports/bad");
    assert_eq!(debt.status.code(), Some(0));
    let result: serde_json::Value = serde_json::from_slice(&debt.stdout).unwrap();
    assert_eq!(result["schema"], "truss-result/v1");
    assert_eq!(result["kind"], "audit");
    let layered = result["outcomes"]
        .as_array()
        .unwrap()
        .iter()
        .find(|outcome| outcome["truss_code"] == "rust.architecture.layered-imports")
        .unwrap();
    assert_eq!(layered["status"], "violation");
    assert_eq!(layered["sites"][0]["label"], "shop");

    let undeclared = audit("rust.architecture.acyclic-modules/good");
    assert_eq!(undeclared.status.code(), Some(0));
    let result: serde_json::Value = serde_json::from_slice(&undeclared.stdout).unwrap();
    let outcomes = result["outcomes"].as_array().unwrap();
    assert!(
        outcomes
            .iter()
            .all(|outcome| outcome["status"] != "not_run")
    );
    let excluded: Vec<_> = result["excluded"]
        .as_array()
        .unwrap()
        .iter()
        .map(|excluded| {
            assert!(
                excluded["reason"]
                    .as_str()
                    .unwrap()
                    .contains("no architecture is declared")
            );
            excluded["truss_code"].as_str().unwrap()
        })
        .collect();
    let layer_checks = [
        "rust.architecture.declared-layers",
        "rust.architecture.layered-imports",
        "rust.architecture.effect-free-layers",
        "rust.architecture.unsafe-in-declared-layers",
    ];
    assert_eq!(excluded, layer_checks);
    assert_eq!(outcomes.len() + excluded.len(), listed().len());
    assert!(
        outcomes
            .iter()
            .all(|outcome| !layer_checks.contains(&outcome["truss_code"].as_str().unwrap()))
    );
}

/// `check --all` runs the trusses that apply and notes the ones left out;
/// a declaration that is present but invalid fails before the program loads.
#[test]
fn check_all_leaves_out_what_does_not_apply_and_rejects_invalid_declarations() {
    let fixtures = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures");
    let run = |manifest: &Path| {
        let output = Command::new(BIN)
            .args(["check", "--all", "--manifest-path"])
            .arg(manifest)
            .output()
            .unwrap();
        (
            output.status.code(),
            String::from_utf8(output.stdout).unwrap(),
            String::from_utf8(output.stderr).unwrap(),
        )
    };
    let (status, stdout, stderr) =
        run(&fixtures.join("rust.architecture.acyclic-modules/bad/Cargo.toml"));
    assert_eq!(status, Some(1), "{stderr}");
    assert!(
        stdout.contains("rust.architecture.acyclic-modules "),
        "{stdout}"
    );
    assert!(
        stderr.contains("rust.architecture.layered-imports excluded: no architecture is declared"),
        "{stderr}"
    );

    let work = std::env::temp_dir().join(format!("overtruss-invalid-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    copy_workspace(
        &fixtures.join("rust.architecture.acyclic-modules/good"),
        &work,
    );
    let manifest = work.join("Cargo.toml");
    let declared = fs::read_to_string(&manifest).unwrap()
        + "\n[workspace.metadata.overtruss.architecture]\nlayers = []\n";
    fs::write(&manifest, declared).unwrap();
    let (status, stdout, stderr) = run(&manifest);
    assert_eq!((status, stdout.as_str()), (Some(2), ""), "{stderr}");
    assert!(stderr.contains("declare at least one layer"), "{stderr}");
    fs::remove_dir_all(&work).unwrap();
}

#[test]
fn map_writes_a_bundle_whose_sites_name_units() {
    let workspace = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/fixtures/rust.architecture.layered-imports/bad/Cargo.toml");
    let file = std::env::temp_dir().join(format!("overtruss-map-{}.json", std::process::id()));
    let output = Command::new(BIN)
        .args(["map", "--manifest-path"])
        .arg(&workspace)
        .arg("--data")
        .arg(&file)
        .output()
        .unwrap();
    assert!(output.status.success());
    let bundle: serde_json::Value = serde_json::from_slice(&fs::read(&file).unwrap()).unwrap();
    fs::remove_file(&file).unwrap();
    assert_eq!(bundle["schema"], "overtruss/map/v1");
    assert_eq!(bundle["language"], "rust");
    assert_eq!(bundle["vocabulary"]["unit"]["singular"], "module");
    let units: Vec<_> = bundle["units"]
        .as_array()
        .unwrap()
        .iter()
        .map(|unit| unit["id"].as_str().unwrap())
        .collect();
    for outcome in bundle["result"]["outcomes"].as_array().unwrap() {
        for site in outcome["sites"].as_array().into_iter().flatten() {
            assert!(units.contains(&site["label"].as_str().unwrap()));
        }
    }
    assert_eq!(bundle["catalog"].as_array().unwrap().len(), 16);
}

/// Resolving names ahead on several threads changes the order the database
/// interns items in; the exported facts must not follow it.
#[test]
fn the_facts_do_not_depend_on_the_job_count() {
    let graph = |jobs: &str| {
        let output = Command::new(BIN)
            .args(["graph", "--jobs", jobs, "--manifest-path"])
            .arg(repository().join("Cargo.toml"))
            .output()
            .unwrap();
        assert_eq!(output.status.code(), Some(0));
        output.stdout
    };
    let on_demand = graph("1");
    assert!(graph("4") == on_demand, "--jobs 4 changed the graph");
    assert!(
        graph("4") == on_demand,
        "a second --jobs 4 run changed the graph"
    );
}

#[test]
fn an_audit_records_what_each_evidence_worker_cost() {
    let output = Command::new(BIN)
        .args(["audit", "--json", "--manifest-path"])
        .arg(repository().join("Cargo.toml"))
        .output()
        .unwrap();
    let result: serde_json::Value = serde_json::from_slice(&output.stdout).unwrap();
    let workers = result["metrics"]["workers"].as_array().unwrap();
    let kinds: Vec<_> = workers.iter().map(|worker| &worker["kind"]).collect();
    assert_eq!(kinds, ["cargo-metadata", "program-facts"]);
    let trusses: u64 = workers.iter().map(|w| w["trusses"].as_u64().unwrap()).sum();
    assert_eq!(trusses as usize, listed().len());
}

/// Copies a fixture workspace, so a test may write a baseline into it.
fn copy_workspace(from: &Path, to: &Path) {
    fs::create_dir_all(to).unwrap();
    for entry in fs::read_dir(from).unwrap() {
        let entry = entry.unwrap();
        let target = to.join(entry.file_name());
        if entry.file_type().unwrap().is_dir() {
            copy_workspace(&entry.path(), &target);
        } else {
            fs::copy(entry.path(), target).unwrap();
        }
    }
}

/// A baseline holds unsafe code to a count per crate: at its allowance the
/// check passes, one more fails, fewer passes as stale, and recording a rise
/// needs a reason.
#[test]
fn a_baseline_ratchets_the_unsafe_budget() {
    const CODE: &str = "rust.security.unsafe-budget";
    let work = std::env::temp_dir().join(format!("overtruss-baseline-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    copy_workspace(
        &Path::new(env!("CARGO_MANIFEST_DIR"))
            .join("tests/fixtures/rust.security.unsafe-budget/bad"),
        &work,
    );
    let run = |args: &[&str]| {
        let output = Command::new(BIN)
            .args(args)
            .arg("--manifest-path")
            .arg(work.join("Cargo.toml"))
            .output()
            .unwrap();
        (
            output.status.code(),
            String::from_utf8(output.stdout).unwrap(),
            String::from_utf8(output.stderr).unwrap(),
        )
    };
    let file = work.join(format!("truss/baselines/{CODE}.txt"));
    let rows = || -> Vec<String> {
        fs::read_to_string(&file)
            .unwrap()
            .lines()
            .filter(|line| !line.starts_with('#'))
            .map(str::to_owned)
            .collect()
    };
    let allow = |rows: &str| {
        let header: String = fs::read_to_string(&file)
            .unwrap()
            .lines()
            .filter(|line| line.starts_with('#'))
            .map(|line| format!("{line}\n"))
            .collect();
        fs::write(&file, header + rows).unwrap();
    };

    let (status, stdout, _) = run(&["baseline", CODE]);
    assert_eq!(status, Some(0));
    assert!(
        stdout.contains(&format!("truss/baselines/{CODE}.txt")),
        "{stdout}"
    );
    assert_eq!(rows(), ["2 ffi", "4 shop"]);
    assert_eq!(
        run(&["check", CODE]),
        (Some(0), String::new(), String::new())
    );

    // One occurrence above the allowance fails, and names only that crate.
    allow("2 ffi\n3 shop\n");
    let (status, stdout, _) = run(&["check", CODE]);
    assert_eq!(status, Some(1));
    let lines: Vec<_> = stdout.lines().collect();
    assert_eq!(lines.len(), 5, "{stdout}");
    assert!(
        lines[..4]
            .iter()
            .all(|line| line.contains("crate shop's budget"))
    );
    assert_eq!(
        lines[4],
        format!("{CODE} shop: 4 measured, 3 allowed by truss/baselines/{CODE}.txt")
    );

    // Recording the rise is refused without a reason, and writes nothing.
    let before = fs::read_to_string(&file).unwrap();
    let (status, _, stderr) = run(&["baseline", CODE]);
    assert_eq!(status, Some(2));
    assert!(stderr.contains("shop: 4, allowed 3"), "{stderr}");
    assert!(stderr.contains("nothing was written"), "{stderr}");
    assert_eq!(fs::read_to_string(&file).unwrap(), before);
    let (status, _, _) = run(&[
        "baseline",
        CODE,
        "--grow-reason",
        "raw buffer reads; owner decided",
    ]);
    assert_eq!(status, Some(0));
    let text = fs::read_to_string(&file).unwrap();
    let grown = text
        .lines()
        .find(|line| line.starts_with("# Grown at "))
        .unwrap();
    assert!(
        grown.ends_with(
            ": raw buffer reads; owner decided (shop: 4, allowed 3) # pragma: allowlist secret"
        ),
        "{grown}"
    );
    assert_eq!(rows(), ["2 ffi", "4 shop"]);

    // Fewer occurrences than allowed pass, with a note to lower the baseline.
    allow("2 ffi\n5 shop\n");
    let (status, stdout, stderr) = run(&["check", CODE]);
    assert_eq!((status, stdout.as_str()), (Some(0), ""));
    assert!(
        stderr.contains("stale at shop: now 4, baseline says 5"),
        "{stderr}"
    );

    // A ratchet's bundle entry carries its allowance; the audit counts all
    // debt. The workspace declares no layers, so the layer checks are
    // excluded and the map exits 0.
    let data = work.join("map.json");
    let (status, _, _) = run(&["map", "--data", data.to_str().unwrap()]);
    assert_eq!(status, Some(0));
    let bundle: serde_json::Value = serde_json::from_slice(&fs::read(&data).unwrap()).unwrap();
    let entry = bundle["catalog"]
        .as_array()
        .unwrap()
        .iter()
        .find(|entry| entry["code"] == CODE)
        .unwrap();
    assert_eq!(entry["mode"], "ratchet");
    assert_eq!(
        entry["allowance"]["path"],
        format!("truss/baselines/{CODE}.txt")
    );
    assert_eq!(entry["allowance"]["allowed"], 7);
    assert_eq!(
        entry["allowance"]["stale"][0],
        "shop: now 4, baseline says 5"
    );
    let outcome = bundle["result"]["outcomes"]
        .as_array()
        .unwrap()
        .iter()
        .find(|outcome| outcome["truss_code"] == CODE)
        .unwrap();
    assert_eq!(outcome["existing_count"], 6);
    assert_eq!(outcome["ratchet_baseline"]["entries"], 2);

    // A malformed row is invalid input.
    allow("2 ffi\nfour shop\n");
    let (status, stdout, stderr) = run(&["check", CODE]);
    assert_eq!((status, stdout.as_str()), (Some(2), ""));
    assert!(stderr.contains("malformed row"), "{stderr}");

    fs::remove_dir_all(&work).unwrap();
}

/// Every truss takes a baseline: a truss that does not count by crate keys
/// its findings by the member or module that owns them, so existing debt can
/// be recorded and new debt fails the gate.
#[test]
fn a_baseline_ratchets_a_member_keyed_truss() {
    const CODE: &str = "rust.workspace.path-dependencies-are-members";
    let work =
        std::env::temp_dir().join(format!("overtruss-baseline-member-{}", std::process::id()));
    let _ = fs::remove_dir_all(&work);
    copy_workspace(
        &Path::new(env!("CARGO_MANIFEST_DIR"))
            .join("tests/fixtures/rust.workspace.path-dependencies-are-members/bad"),
        &work,
    );
    let run = |args: &[&str]| {
        let output = Command::new(BIN)
            .args(args)
            .arg("--manifest-path")
            .arg(work.join("Cargo.toml"))
            .output()
            .unwrap();
        (
            output.status.code(),
            String::from_utf8(output.stdout).unwrap(),
            String::from_utf8(output.stderr).unwrap(),
        )
    };
    let file = work.join(format!("truss/baselines/{CODE}.txt"));

    // The finding fails the check until the debt is recorded.
    let (status, stdout, _) = run(&["check", CODE]);
    assert_eq!(status, Some(1));
    assert!(stdout.contains("app -> library"), "{stdout}");

    // The baseline records the count under the member that declares it.
    let (status, stdout, _) = run(&["baseline", CODE]);
    assert_eq!(status, Some(0));
    assert!(
        stdout.contains(&format!("truss/baselines/{CODE}.txt")),
        "{stdout}"
    );
    let rows: Vec<_> = fs::read_to_string(&file)
        .unwrap()
        .lines()
        .filter(|line| !line.starts_with('#'))
        .map(str::to_owned)
        .collect();
    assert_eq!(rows, ["1 app"]);

    // The recorded debt passes the check.
    assert_eq!(
        run(&["check", CODE]),
        (Some(0), String::new(), String::new())
    );

    // A new finding above the row fails, and names both findings and the row.
    // Cargo makes a path dependency inside the workspace root a member unless
    // the root excludes it, so the root must exclude the new crate for the
    // finding to exist.
    fs::create_dir_all(work.join("outside")).unwrap();
    fs::write(
        work.join("outside/Cargo.toml"),
        "[package]\nname = \"outside\"\nversion = \"0.1.0\"\nedition = \"2024\"\n\n[lib]\npath = \"lib.rs\"\n",
    )
    .unwrap();
    fs::write(work.join("outside/lib.rs"), "").unwrap();
    fs::write(
        work.join("Cargo.toml"),
        "[workspace]\nmembers = [\"app\"]\nexclude = [\"library\", \"outside\"]\nresolver = \"3\"\n",
    )
    .unwrap();
    let manifest = fs::read_to_string(work.join("app/Cargo.toml")).unwrap();
    fs::write(
        work.join("app/Cargo.toml"),
        format!("{manifest}outside = {{ path = \"../outside\" }}\n"),
    )
    .unwrap();
    let (status, stdout, stderr) = run(&["check", CODE]);
    assert_eq!(status, Some(1), "stderr: {stderr}");
    let lines: Vec<_> = stdout.lines().collect();
    assert_eq!(lines.len(), 3, "{stdout}");
    assert!(lines[0].contains("app -> library"), "{stdout}");
    assert!(lines[1].contains("app -> outside"), "{stdout}");
    assert_eq!(
        lines[2],
        format!("{CODE} app: 2 measured, 1 allowed by truss/baselines/{CODE}.txt")
    );

    fs::remove_dir_all(&work).unwrap();
}

#[test]
fn advisory_points_print_findings_and_exit_zero_unless_strict() {
    const CODE: &str = "rust.workspace.path-dependencies-are-members";
    let bad_manifest = repository()
        .join("rust/tests/fixtures")
        .join(CODE)
        .join("bad/Cargo.toml");

    let run = |args: &[&str], env_point: Option<&str>| {
        let mut command = Command::new(BIN);
        command.args(args).arg("--manifest-path").arg(&bad_manifest);
        match env_point {
            Some(point) => {
                command.env("OVERTRUSS_POINT", point);
            }
            None => {
                command.env_remove("OVERTRUSS_POINT");
            }
        }
        let result = command.output().unwrap();
        (
            result.status.code(),
            String::from_utf8(result.stdout).unwrap(),
            String::from_utf8(result.stderr).unwrap(),
        )
    };

    // Advisory point via --point hook prints observe-mode findings and exits 0.
    let (status, stdout, stderr) = run(&["check", CODE, "--point", "hook"], None);
    assert_eq!(status, Some(0), "stderr: {stderr}");
    assert!(stdout.contains(CODE), "stdout: {stdout}");
    assert!(stderr.contains("advisory at hook"), "stderr: {stderr}");

    // Advisory point via $OVERTRUSS_POINT=nightly also exits 0.
    let (status, stdout, stderr) = run(&["check", CODE], Some("nightly"));
    assert_eq!(status, Some(0), "stderr: {stderr}");
    assert!(stdout.contains(CODE), "stdout: {stdout}");
    assert!(stderr.contains("advisory at nightly"), "stderr: {stderr}");

    // --strict (and -strict) blocks even at an advisory point.
    let (status, stdout, _) = run(&["check", CODE, "--point", "hook", "--strict"], None);
    assert_eq!(status, Some(1), "stdout: {stdout}");
    assert!(stdout.contains(CODE), "stdout: {stdout}");

    let (status, _, _) = run(&["check", CODE, "--point", "hook", "-strict"], None);
    assert_eq!(status, Some(1));

    // Enforcing points (`pre-commit`, default `ci`) exit 1 without --strict.
    let (status, _, _) = run(&["check", CODE, "--point", "pre-commit"], Some("hook"));
    assert_eq!(status, Some(1));

    // Unknown --point or $OVERTRUSS_POINT, or --strict on a non-check command, exits 2.
    let (status, _, stderr) = run(&["check", CODE, "--point", "lunchtime"], None);
    assert_eq!(status, Some(2));
    assert!(stderr.contains("--point"), "stderr: {stderr}");

    let (status, _, stderr) = run(&["check", CODE], Some("lunchtime"));
    assert_eq!(status, Some(2));
    assert!(stderr.contains("$OVERTRUSS_POINT"), "stderr: {stderr}");

    let (status, _, _) = run(&["audit", "--strict"], None);
    assert_eq!(status, Some(2));
}
