//! Cargo's own account of a workspace: its members, targets, dependency
//! declarations and metadata table, read from `cargo metadata`.

use serde::Deserialize;
use std::collections::HashSet;
use std::path::{Path, PathBuf};
use std::process::Command;

#[derive(Deserialize)]
pub(crate) struct Metadata {
    workspace_members: HashSet<String>,
    pub(crate) workspace_root: PathBuf,
    #[serde(default, rename = "metadata")]
    pub(crate) workspace_metadata: serde_json::Value,
    packages: Vec<Package>,
}

#[derive(Deserialize)]
pub(crate) struct Package {
    id: String,
    pub(crate) name: String,
    pub(crate) manifest_path: PathBuf,
    /// The package directory with symlinks resolved; filled in by `decode`.
    #[serde(skip)]
    pub(crate) directory: PathBuf,
    pub(crate) dependencies: Vec<Dependency>,
    pub(crate) targets: Vec<Target>,
    /// Registries the package may be published to; an empty list means none.
    publish: Option<Vec<String>>,
}

impl Package {
    pub(crate) fn publishable(&self) -> bool {
        self.publish
            .as_ref()
            .is_none_or(|registries| !registries.is_empty())
    }
}

#[derive(Deserialize)]
pub(crate) struct Target {
    pub(crate) kind: Vec<String>,
    pub(crate) src_path: PathBuf,
}

impl Metadata {
    pub(crate) fn members(&self) -> impl Iterator<Item = &Package> {
        self.packages
            .iter()
            .filter(|package| self.workspace_members.contains(&package.id))
    }
}

#[derive(Deserialize)]
pub(crate) struct Dependency {
    pub(crate) name: String,
    path: Option<PathBuf>,
    /// The directory of a path dependency with symlinks resolved, or why it
    /// could not be resolved; filled in by `decode`.
    #[serde(skip)]
    pub(crate) directory: Option<Result<PathBuf, String>>,
    pub(crate) source: Option<String>,
    pub(crate) req: String,
}

pub(crate) fn metadata(manifest: &Path) -> Result<Metadata, String> {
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
    decode(&output.stdout, &|path| {
        path.canonicalize()
            .map_err(|error| format!("{}: {error}", path.display()))
    })
}

/// Decodes `cargo metadata` output. `resolve` turns a directory into the one
/// name two spellings of it share, so that rules compare paths without
/// touching the file system.
pub(crate) fn decode(
    json: &[u8],
    resolve: &dyn Fn(&Path) -> Result<PathBuf, String>,
) -> Result<Metadata, String> {
    let mut metadata: Metadata = serde_json::from_slice(json)
        .map_err(|error| format!("decoding cargo metadata: {error}"))?;
    for package in &mut metadata.packages {
        if let Some(directory) = package.manifest_path.parent() {
            package.directory = resolve(directory)?;
        }
        for dependency in &mut package.dependencies {
            dependency.directory = dependency.path.as_deref().map(resolve);
        }
    }
    Ok(metadata)
}
