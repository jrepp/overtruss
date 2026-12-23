"""Run the pull request gates and compare committed policy with trusted base code."""

import io
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
WORKFLOW = ".github/workflows/allowances.yml"


def command(*args: str, cwd: Path | str = ROOT, capture: bool = False) -> subprocess.CompletedProcess[str]:
    return subprocess.run(args, cwd=cwd, check=True, text=True, capture_output=capture)


def revision(ref: str) -> str:
    return command("git", "rev-parse", "--verify", f"{ref}^{{commit}}", capture=True).stdout.strip()


def workflow_diagnostics(text: str) -> list[str]:
    """Check declared permissions in the trusted base's comparison job."""
    job = re.search(r"(?ms)^  compare:\s*\n(.*?)(?=^  [\w-]+:\s*$|\Z)", text)
    if job is None:
        return ["trusted base has no allowance compare job"]
    permissions = re.search(r"(?ms)^    permissions:\s*\n(.*?)(?=^    [\w-]+:|\Z)", job.group(1))
    if permissions is None:
        return ["trusted base does not declare comparison job permissions"]
    result: list[str] = []
    for scope in ("contents", "issues", "pull-requests", "statuses"):
        match = re.search(rf"(?m)^      {re.escape(scope)}:\s*(\w+)\s*$", permissions.group(1))
        minimum = "read" if scope == "contents" else "write"
        allowed = {"read", "write"} if minimum == "read" else {"write"}
        if match is None or match.group(1) not in allowed:
            result.append(f"trusted base compare job needs {scope}: {minimum}")
    return result


def compare_base(base: str, head: str) -> bool:
    workflow = command("git", "show", f"{base}:{WORKFLOW}", capture=True).stdout
    issues = workflow_diagnostics(workflow)
    if issues:
        for issue in issues:
            print(f"preflight: {issue}", file=sys.stderr)
        print("preflight: workflow_run uses the default branch workflow; land permission fixes there first", file=sys.stderr)
    print(
        "preflight: declared workflow permissions do not prove GitHub will grant access; check the Actions run for API permission errors",
        flush=True,
    )
    with tempfile.TemporaryDirectory(prefix="overtruss-preflight-") as temp:
        archive = subprocess.run(["git", "archive", base], cwd=ROOT, check=True, capture_output=True).stdout
        with tarfile.open(fileobj=io.BytesIO(archive)) as source:
            source.extractall(temp, filter="data")
        binary = Path(temp) / "overtruss-base"
        command("go", "build", "-o", str(binary), "./cmd/overtruss", cwd=temp)
        result = subprocess.run([str(binary), "allowances", base, head], cwd=ROOT, check=False)
    if result.returncode in (1, 2):
        print(f"preflight: allowance changes require independent review for base {base} and head {head}", file=sys.stderr)
    elif result.returncode != 0:
        print(f"preflight: allowance comparison failed (exit {result.returncode})", file=sys.stderr)
    return bool(issues) or result.returncode != 0


def main() -> int:
    if len(sys.argv) > 2:
        print("usage: just pr-preflight [BASE_REF]", file=sys.stderr)
        return 2
    try:
        if command("git", "status", "--porcelain", capture=True).stdout:
            print("preflight: commit your changes first; allowance comparison reads committed Git trees", file=sys.stderr)
            return 2
        base = revision(sys.argv[1] if len(sys.argv) == 2 else "origin/main")
        head = revision("HEAD")
        print(f"preflight: trusted base {base}; candidate {head}", flush=True)
        allowance_problem = compare_base(base, head)
        print("preflight: checking formatting, vet, build, and all CI lanes", flush=True)
        formatted = command("gofmt", "-l", "cmd", "go", "internal", "truss", capture=True).stdout
        if formatted:
            print(f"preflight: gofmt needed:\n{formatted}", file=sys.stderr)
            return 1
        command("go", "vet", "./...")
        command("go", "build", "./...")
        latest = subprocess.run(
            ["git", "describe", "--tags", "--abbrev=0"],
            cwd=ROOT,
            text=True,
            capture_output=True,
            check=False,
        )
        if latest.returncode == 0:
            command("go", "run", "./cmd/versioncheck", latest.stdout.strip())
        command("just", "ci")
        return int(allowance_problem)
    except (OSError, subprocess.CalledProcessError, tarfile.TarError) as err:
        print(f"preflight: {err}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
