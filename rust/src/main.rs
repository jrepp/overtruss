mod workspace;

use std::env;
use std::ffi::{OsStr, OsString};
use std::path::Path;
use std::process::ExitCode;

const USAGE: &str = "overtruss-rust list | llms | check CODE [--manifest-path Cargo.toml]";

#[derive(Copy, Clone)]
enum Truss {
    WorkspacePathDependencies,
    RegistryVersionRequirements,
    GitCommitPins,
}

impl Truss {
    const ALL: [Self; 3] = [
        Self::WorkspacePathDependencies,
        Self::RegistryVersionRequirements,
        Self::GitCommitPins,
    ];

    fn parse(input: &OsStr) -> Option<Self> {
        if input == "TR-RUST-ARC-015" {
            return Some(Self::WorkspacePathDependencies);
        }
        Self::ALL.into_iter().find(|truss| input == truss.code())
    }

    fn code(self) -> &'static str {
        match self {
            Self::RegistryVersionRequirements => {
                "rust.workspace.registry-dependencies-have-version-constraints"
            }
            Self::GitCommitPins => "rust.workspace.git-dependencies-pin-commits",
            Self::WorkspacePathDependencies => "rust.workspace.path-dependencies-are-members",
        }
    }

    fn title(self) -> &'static str {
        match self {
            Self::RegistryVersionRequirements => {
                "Registry dependencies declare a version constraint"
            }
            Self::GitCommitPins => "Git dependencies pin a full commit revision",
            Self::WorkspacePathDependencies => {
                "Local path dependencies belong to the Cargo workspace"
            }
        }
    }
}

fn run(args: &[OsString]) -> Result<ExitCode, String> {
    if args == ["list"] {
        for truss in Truss::ALL {
            println!("{}  {}", truss.code(), truss.title());
        }
        return Ok(ExitCode::SUCCESS);
    }
    if args == ["llms"] {
        print!("{}", include_str!("../../truss/llms.txt"));
        return Ok(ExitCode::SUCCESS);
    }
    if args == ["--help"] || args == ["-h"] {
        println!("{USAGE}");
        return Ok(ExitCode::SUCCESS);
    }
    let (code, manifest) = match args {
        [cmd, code] if cmd == "check" => (code, Path::new("Cargo.toml")),
        [cmd, code, flag, path] if cmd == "check" && flag == "--manifest-path" => {
            (code, Path::new(path))
        }
        _ => return Err(USAGE.into()),
    };
    let truss =
        Truss::parse(code).ok_or_else(|| format!("unknown truss: {}", code.to_string_lossy()))?;
    let findings = workspace::findings(truss, manifest)?;
    for finding in &findings {
        println!("{} {finding}", truss.code());
    }
    Ok(if findings.is_empty() {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    })
}

fn main() -> ExitCode {
    match run(&env::args_os().skip(1).collect::<Vec<_>>()) {
        Ok(code) => code,
        Err(error) => {
            eprintln!("overtruss-rust: {error}");
            ExitCode::from(2)
        }
    }
}
