"""Validation tests for repository Python scripts and the native overtruss-python CLI."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))

import shared_defaults  # noqa: E402
import site_snapshot  # noqa: E402


def python_cli() -> Path:
    target = Path(os.environ.get("CARGO_TARGET_DIR", ROOT / "target"))
    if not target.is_absolute():
        target = ROOT / target
    return target / "debug/overtruss-python"


class RepoScriptTests(unittest.TestCase):
    def test_site_snapshot_reduces_map_v1_bundle(self) -> None:
        golden = json.loads((ROOT / "rust/python/tests/goldens/map-v1.json").read_text(encoding="utf-8"))
        golden["result"]["head_commit"] = "abcdef1234567890abcdef1234567890abcdef12"
        summary = site_snapshot.summarize_bundle(golden, 16)
        self.assertEqual(summary["project"], "demo-python")
        self.assertEqual(summary["commit"], "abcdef1")
        self.assertEqual(summary["language"], "python")
        self.assertEqual(summary["checks"]["catalog"], 11)
        self.assertEqual(summary["checks"]["findings"], 1)
        self.assertEqual(summary["occurrences"], 1)
        self.assertEqual(summary["rust"], {"checks": 16})
        lib_unit = next(u for u in summary["units"] if u["id"] == "src/lib")
        self.assertEqual(lib_unit["findings"], 1)

    def test_shared_defaults_matches_committed_go_constants(self) -> None:
        raw = subprocess.check_output(["go", "run", "scripts/capabilities.go", "--json"], cwd=ROOT)
        generated = shared_defaults.generate_go_defaults(json.loads(raw))
        committed = (ROOT / "internal/limits/shared_defaults.go").read_bytes()
        self.assertEqual(generated, committed)


class OvertrussPythonValidationTests(unittest.TestCase):
    def setUp(self) -> None:
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.work = Path(temp.name)
        self.cli = python_cli()

    def run_cli(self, *args: str | Path, expected: int) -> subprocess.CompletedProcess[str]:
        res = subprocess.run(
            [str(self.cli), *(str(a) for a in args)],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(res.returncode, expected, f"args={args}\nstdout={res.stdout}\nstderr={res.stderr}")
        return res

    def test_uv_workspace_modern_syntax_and_config_aliases(self) -> None:
        (self.work / "packages/core/src/core_pkg").mkdir(parents=True)
        (self.work / "packages/api/src/api_pkg").mkdir(parents=True)
        (self.work / "pyproject.toml").write_text(
            '[project]\nname = "workspace-root"\nversion = "0.1.0"\ndependencies = ["core-pkg", "fastapi>=0.115,<1"]\n\n'
            '[tool.uv.sources]\ncore-pkg = { workspace = true }\n\n'
            '[tool.overtruss]\nfile_lines = 200\nmax_parameters = 5\nentrypoints = ["packages/api/src/api_pkg/main.py"]\n\n'
            '[tool.overtruss.forbid_imports]\n"packages/core" = ["packages/api", "fastapi"]\n',
            encoding="utf-8",
        )
        (self.work / "packages/core/pyproject.toml").write_text(
            '[project]\nname = "core-pkg"\nversion = "0.1.0"\ndependencies = ["pydantic>=2.10,<3"]\n',
            encoding="utf-8",
        )
        (self.work / "packages/core/src/core_pkg/domain.py").write_text(
            "type Ident[T] = T\n\n"
            "def render[T](item: Ident[T]) -> object:\n"
            '    return t"item={item}"\n',
            encoding="utf-8",
        )
        (self.work / "packages/api/src/api_pkg/main.py").write_text(
            "import os\nfrom core_pkg.domain import render\n\n"
            "def start() -> object:\n"
            '    return render(os.getenv("ENV", "prod"))\n',
            encoding="utf-8",
        )
        self.run_cli("check", "--all", self.work, expected=0)
        audit = json.loads(self.run_cli("audit", "--json", self.work, expected=0).stdout)
        statuses = {o["truss_code"]: o["status"] for o in audit["outcomes"]}
        self.assertEqual(statuses["python.workspace.dependencies-have-version-constraints"], "pass")
        self.assertEqual(statuses["python.architecture.layered-imports"], "pass")
        self.assertEqual(statuses["python.configuration.read-at-entrypoints"], "pass")

        # Introduce a boundary violation from core -> fastapi and verify detection.
        (self.work / "packages/core/src/core_pkg/domain.py").write_text(
            "import fastapi\n",
            encoding="utf-8",
        )
        bad = self.run_cli("check", "python.architecture.layered-imports", self.work, expected=1)
        self.assertIn("imports fastapi, forbidden here by rule fastapi", bad.stdout)

    def test_broken_pyproject_fails_closed(self) -> None:
        (self.work / "pyproject.toml").write_text("[project\nbroken =\n", encoding="utf-8")
        (self.work / "app.py").write_text("def ok() -> int:\n    return 1\n", encoding="utf-8")
        self.run_cli("check", "--all", self.work, expected=2)


if __name__ == "__main__":
    unittest.main()
