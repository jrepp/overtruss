//! Rules over the dependency declarations of workspace members.

use crate::cargo::Metadata;
use crate::catalog::{Finding, Truss};
use std::collections::HashSet;

pub(crate) fn findings(truss: Truss, metadata: &Metadata) -> Result<Vec<Finding>, String> {
    let members: Vec<_> = metadata.members().collect();
    let directories: HashSet<_> = members.iter().map(|member| &member.directory).collect();
    let mut findings = Vec::new();
    for member in members {
        for dependency in &member.dependencies {
            let source = dependency.source.as_deref().unwrap_or_default();
            let reason = match truss {
                Truss::WorkspacePathDependencies => match &dependency.directory {
                    Some(Ok(directory)) if !directories.contains(directory) => {
                        "path dependency outside workspace membership"
                    }
                    Some(Err(unresolved)) => return Err(unresolved.clone()),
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
            let manifest = &member.manifest_path;
            let file = manifest
                .strip_prefix(&metadata.workspace_root)
                .unwrap_or(manifest);
            // The baseline counts the finding under the member that declares
            // it, so the truss takes a baseline like any other.
            findings.push(Finding {
                text: format!("{} -> {} ({reason})", member.name, dependency.name),
                file: Some(file.to_string_lossy().replace('\\', "/")),
                line: 0,
                module: None,
                key: Some(member.name.clone()),
            });
        }
    }
    findings.sort();
    findings.dedup();
    Ok(findings)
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

#[cfg(test)]
mod tests {
    use super::*;
    use crate::cargo;

    /// A workspace held in memory as `cargo metadata` would describe it.
    fn workspace(dependencies: &str) -> Metadata {
        let json = format!(
            r#"{{"workspace_members": ["app"], "workspace_root": "/w", "packages": [
                {{"id": "app", "name": "app", "manifest_path": "/w/app/Cargo.toml",
                  "targets": [], "dependencies": [{dependencies}]}},
                {{"id": "other", "name": "other", "manifest_path": "/w/other/Cargo.toml",
                  "targets": [], "dependencies": []}}]}}"#
        );
        cargo::decode(json.as_bytes(), &|path| Ok(path.to_path_buf())).unwrap()
    }

    fn texts(truss: Truss, dependencies: &str) -> Vec<String> {
        let found = findings(truss, &workspace(dependencies)).unwrap();
        assert!(
            found
                .iter()
                .all(|finding| finding.file.as_deref() == Some("app/Cargo.toml"))
        );
        found.into_iter().map(|finding| finding.text).collect()
    }

    #[test]
    fn findings_carry_the_member_as_the_baseline_key() {
        let dependencies = r#"
            {"name": "other", "path": "/w/other", "source": null, "req": "*"}"#;
        let found = findings(Truss::WorkspacePathDependencies, &workspace(dependencies)).unwrap();
        assert_eq!(found.len(), 1);
        assert_eq!(found[0].key.as_deref(), Some("app"));
    }

    #[test]
    fn a_path_dependency_must_be_a_member() {
        let dependencies = r#"
            {"name": "app", "path": "/w/app", "source": null, "req": "*"},
            {"name": "other", "path": "/w/other", "source": null, "req": "*"}"#;
        assert_eq!(
            texts(Truss::WorkspacePathDependencies, dependencies),
            ["app -> other (path dependency outside workspace membership)"]
        );
    }

    #[test]
    fn a_registry_dependency_states_a_version() {
        let dependencies = r#"
            {"name": "any", "path": null, "source": "registry+https://example.invalid/index", "req": "*"},
            {"name": "partial", "path": null, "source": "sparse+https://example.invalid/", "req": "1.*"},
            {"name": "local", "path": "/w/app", "source": null, "req": "*"}"#;
        assert_eq!(
            texts(Truss::RegistryVersionRequirements, dependencies),
            ["app -> any (registry dependency has unrestricted version requirement)"]
        );
    }

    #[test]
    fn a_git_dependency_pins_a_full_commit() {
        let pin = "0123456789abcdef0123456789abcdef01234567";
        let dependencies = format!(
            r#"
            {{"name": "branch", "path": null, "source": "git+https://example.invalid/a?branch=main", "req": "*"}},
            {{"name": "short", "path": null, "source": "git+https://example.invalid/b?rev=0123456", "req": "*"}},
            {{"name": "pinned", "path": null, "source": "git+https://example.invalid/c?rev={pin}#{pin}", "req": "*"}}"#
        );
        assert_eq!(
            texts(Truss::GitCommitPins, &dependencies),
            [
                "app -> branch (git dependency lacks a full commit pin)",
                "app -> short (git dependency lacks a full commit pin)"
            ]
        );
    }
}
