"""Exercise the shared workloads through prebuilt, user-facing audit commands."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
TARGET = Path(os.environ.get("CARGO_TARGET_DIR", ROOT / "target"))
if not TARGET.is_absolute():
    TARGET = ROOT / TARGET
GO = ROOT / "bin/overtruss"
JVM = ROOT / "java/overtruss-jvm"
NODE = TARGET / "debug/overtruss-node"
PYTHON = TARGET / "debug/overtruss-python"


def audit(root, language, code, budget, expected, settings=None, invalid=False):
    if language == "go":
        control = {"tool": "go-analysis", "check": "large-file"}
        if settings:
            control["limits"] = settings
        registry = {"schema": "truss-registry/v1", "trusses": [{
            "code": code, "family": "architecture", "title": "Bounded files",
            "rule": "Flag oversized files.", "fix": "Split the file.", "mode": "block",
            "points": ["ci"], "waiver_role": "review", "control": control,
        }]}
        (root / "registry.json").write_text(json.dumps(registry))
        command = [GO, "audit", "--json", "--root", root, "--registry", "registry.json"]
    elif language == "javascript":
        if settings:
            node_cfg = {key.replace("_", "-"): value for key, value in settings.items()}
            (root / "overtruss-node.json").write_text(json.dumps(node_cfg))
        command = [NODE, "audit", "--json", root]
    elif language == "python":
        if settings:
            py_cfg = {key.replace("_", "-"): value for key, value in settings.items()}
            (root / "overtruss-python.json").write_text(json.dumps(py_cfg))
        command = [PYTHON, "audit", "--json", root]
    else:
        if settings:
            (root / "overtruss-java.properties").write_text(
                "".join(f"{key}={value}\n" for key, value in settings.items()))
        command = [JVM, "audit", "--json", root]

    started = time.monotonic()
    result = subprocess.run(command, capture_output=True, text=True, timeout=budget)
    seconds = time.monotonic() - started
    if invalid:
        combined = result.stdout + result.stderr
        if result.returncode and ("file_lines" in combined or "file-lines" in combined):
            return
        raise ValueError(f"{code}: expected an invalid file_lines configuration to fail: {result.stdout} {result.stderr}")
    if result.returncode:
        raise ValueError(f"{code}: audit exited {result.returncode}\n{result.stdout}\n{result.stderr}")
    matches = [o for o in json.loads(result.stdout)["outcomes"] if o["truss_code"] == code]
    if len(matches) != 1 or matches[0]["status"] != "violation":
        raise ValueError(f"{code}: expected one completed violation outcome, got {matches}")
    if language == "go":
        # Go groups sites by package. This fixture has exactly one file per package.
        actual = sorted(site["label"] for site in matches[0]["sites"])
        expected = [str(Path(f).parent) for f in expected]
    else:
        actual = sorted(f for site in matches[0]["sites"] for f in site.get("files", []))
    if matches[0]["existing_count"] != len(expected) or actual != sorted(expected):
        raise ValueError(f"{code}: expected {expected}, got {matches}")
    print(f"{code}  {len(expected)} findings  {seconds:.2f}s / {budget}s", flush=True)


def size_workload(root, language, rule, count, budget):
    if language not in ("java", "go", "javascript", "python"):
        raise ValueError(f"Missing size fixture for {language}")
    settings = rule["config"]["file_lines"]
    override = settings["minimum"]
    if override == settings["default"]:
        override += 1
    if not settings["minimum"] <= override <= settings["maximum"]:
        raise ValueError("Override workload requires a valid file_lines value")
    if language == "go":
        (root / "go.mod").write_text("module example.test/size\n\ngo 1.24\n")
    ext = {"javascript": "js", "python": "py"}.get(language, language)
    comment_line = "# line\n" if language == "python" else "// line\n"
    for limit, config in [(settings["default"], None), (override, {"file_lines": override})]:
        expected = []
        for i in range(count):
            name = f"Unit{i}"
            if language == "go":
                body = f"package size; type {name} struct{{}}\n"
            elif language == "javascript":
                body = f"export class {name} {{}}\n"
            elif language == "python":
                body = f"class {name}: pass\n"
            else:
                body = f"class {name} {{}}\n"
            (root / name).mkdir(exist_ok=True)
            file = f"{name}/{name}.{ext}"
            (root / file).write_text(body + comment_line * (limit + i % 2 - body.count("\n")))
            if i % 2:
                expected.append(file)
        audit(root, language, rule["implementations"][language]["code"], budget, expected, config)
    for invalid in [settings["minimum"] - 2, settings["maximum"] + 1]:
        audit(root, language, rule["implementations"][language]["code"], budget, [],
              {"file_lines": invalid}, invalid=True)


def import_workload(root, language, rule, count, budget):
    if language not in ("java", "kotlin"):
        raise ValueError(f"Missing import fixture for {language}")
    expected = []
    for i in range(count):
        name = f"Unit{i}"
        target = "sun.misc.Unsafe" if i % 2 else "java.util.List"
        file = name + (".kt" if language == "kotlin" else ".java")
        (root / file).write_text(f"import {target};\nclass {name} {{}}\n")
        if i % 2:
            expected.append(file)
    audit(root, language, rule["implementations"][language]["code"], budget, expected)


def main():
    catalog = json.loads(subprocess.check_output(["go", "run", "scripts/capabilities.go", "--json"], cwd=ROOT))
    workloads = {"file-line-boundary": size_workload, "restricted-jdk-import": import_workload}
    measured = {key: rule for key, rule in catalog["rules"].items() if "performance" in rule}
    if {rule["performance"]["workload"] for rule in measured.values()} != workloads.keys():
        raise ValueError("Every declared performance budget needs a matching workload and vice versa")
    if len(sys.argv) > 2 or (len(sys.argv) == 2 and sys.argv[1] not in measured):
        raise ValueError("Expected a measured policy ID: " + ", ".join(measured))
    selected = sys.argv[1:] or measured
    for key in selected:
        rule = catalog["rules"][key]
        budget = rule["performance"]
        for language in rule["implementations"]:
            with tempfile.TemporaryDirectory() as directory:
                workloads[budget["workload"]](Path(directory), language, rule, budget["files"], budget["max_seconds"])


if __name__ == "__main__":
    try:
        main()
    except (ValueError, subprocess.SubprocessError) as error:
        sys.exit(str(error))
