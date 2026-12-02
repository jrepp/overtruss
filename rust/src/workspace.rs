use crate::Truss;
use serde::Deserialize;
use std::collections::HashSet;
use std::path::{Path, PathBuf};
use std::process::Command;

#[derive(Deserialize)]
struct Metadata {
    workspace_members: HashSet<String>,
    packages: Vec<Package>,
}

#[derive(Deserialize)]
struct Package {
    id: String,
    name: String,
    manifest_path: PathBuf,
    dependencies: Vec<Dependency>,
}

#[derive(Deserialize)]
struct Dependency {
    name: String,
    path: Option<PathBuf>,
    source: Option<String>,
    req: String,
}

pub(crate) fn findings(truss: Truss, manifest: &Path) -> Result<Vec<String>, String> {
    let output = Command::new("cargo")
        .args([
            "metadata",
            "--offline",
            "--no-deps",
            "--format-version",
            "1",
            "--manifest-path",
        ])
        .arg(manifest)
        .output()
        .map_err(|error| format!("running cargo metadata: {error}"))?;
    if !output.status.success() {
        return Err(String::from_utf8_lossy(&output.stderr).trim().to_owned());
    }
    let metadata: Metadata = serde_json::from_slice(&output.stdout)
        .map_err(|error| format!("decoding cargo metadata: {error}"))?;
    let members: Vec<_> = metadata
        .packages
        .iter()
        .filter(|package| metadata.workspace_members.contains(&package.id))
        .collect();
    let mut directories = HashSet::new();
    if matches!(truss, Truss::WorkspacePathDependencies) {
        for directory in members
            .iter()
            .filter_map(|member| member.manifest_path.parent())
        {
            directories.insert(canonical_directory(directory)?);
        }
    }
    let mut findings = Vec::new();
    for member in members {
        for dependency in &member.dependencies {
            let source = dependency.source.as_deref().unwrap_or_default();
            let reason = match truss {
                Truss::WorkspacePathDependencies => match &dependency.path {
                    Some(path) if !directories.contains(&canonical_directory(path)?) => {
                        "path dependency outside workspace membership"
                    }
                    _ => continue,
                },
                Truss::RegistryVersionRequirements
                    if dependency.req == "*"
                        && (source.starts_with("registry+") || source.starts_with("sparse+")) =>
                {
                    "registry dependency has unrestricted version requirement"
                }
                Truss::GitCommitPins if source.starts_with("git+") && !has_commit_pin(source) => {
                    "git dependency lacks a full commit pin"
                }
                _ => continue,
            };
            findings.push(format!("{} -> {} ({reason})", member.name, dependency.name));
        }
    }
    findings.sort();
    findings.dedup();
    Ok(findings)
}

fn canonical_directory(path: &Path) -> Result<PathBuf, String> {
    path.canonicalize()
        .map_err(|error| format!("{}: {error}", path.display()))
}

fn has_commit_pin(source: &str) -> bool {
    let location = source.split('#').next().unwrap_or(source);
    location.split_once('?').is_some_and(|(_, query)| {
        query
            .split('&')
            .filter_map(|pair| pair.strip_prefix("rev="))
            .any(|rev| rev.len() == 40 && rev.bytes().all(|byte| byte.is_ascii_hexdigit()))
    })
}
