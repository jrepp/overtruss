"""Acceptance cases for the source-launched Java and TypeScript frontends."""

import json
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
JAVA = "java.hygiene.internal-jdk-imports"
TS = "typescript.architecture.restricted-named-imports"
KOTLIN = "kotlin.hygiene.internal-jdk-imports"


class ImportChecks(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.work = Path(work.name)

    def check(self, command, status):
        result = subprocess.run(command, capture_output=True, text=True)
        self.assertEqual(result.returncode, status, result.stdout + result.stderr)
        return result.stdout

    def test_java_internal_import(self):
        command = ["java", ROOT / "java/OverTruss.java", "check", JAVA, self.work]
        source = self.work / "Example.java"
        source.write_text("// import sun.misc.Unsafe;\nimport java.util.List;\nclass Example {}\n")
        self.check(command, 0)
        source.write_text("import static jdk.internal.misc.Unsafe.getUnsafe;\nimport sun.misc.Unsafe;\n")
        result = self.check(command, 1)
        self.assertIn(f"Example.java:1 {JAVA} jdk.internal.misc.Unsafe.getUnsafe", result)
        self.assertIn(f"Example.java:2 {JAVA} sun.misc.Unsafe", result)
        source.write_text("import ;")
        self.check(command, 2)

    def test_module_import_policy(self):
        policy = self.work / "policy.json"
        policy.write_text(json.dumps({"files": ["**/*.{js,tsx}"], "except": ["adapter.js"],
                                     "module": "storage", "name": "open", "reason": "Use adapter.js."}))
        command = ["node", ROOT / "typescript/cli.mjs", "check", TS, self.work, policy]
        (self.work / "adapter.js").write_text("export {open} from 'storage';")
        client = self.work / "client.tsx"
        client.write_text("import {open} from './adapter.js';\nexport const ui = <div/>;")
        self.check(command, 0)
        client.write_text("import {open as connect} from 'storage';")
        (self.work / "view.js").write_text("export {open as connect} from 'storage';")
        result = self.check(command, 1)
        for file in ("client.tsx", "view.js"):
            self.assertIn(f"{file}:1 {TS} storage#open", result)
        self.assertIn("2 restricted declarations in 2 files", result)
        audit = ["node", ROOT / "typescript/cli.mjs", "audit", "--json", self.work, policy]
        outcome = json.loads(self.check(audit, 0))["outcomes"][0]
        self.assertEqual((outcome["status"], outcome["existing_count"]), ("violation", 2))
        client.write_text("import {")
        self.check(command, 2)
        self.assertEqual(json.loads(self.check(audit, 1))["outcomes"][0]["status"], "not_run")

    def test_kotlin_and_java_share_one_audit(self):
        cli = ROOT / "java/overtruss-jvm"
        command = [cli, "check", KOTLIN, self.work]
        audit = [cli, "audit", "--json", self.work]
        script = self.work / "example.kts"
        script.write_text('/* /* import sun.misc.Unsafe */ */\nval text = """\nimport jdk.internal.misc.Unsafe\n"""')
        self.check(command, 0)
        script.write_text("import sun.misc.Unsafe as Raw\n")
        src = self.work / "Example.kt"
        src.write_text("package example\nimport jdk.`internal`.misc.*\nclass Example")
        result = self.check(command, 1)
        self.assertIn(f"example.kts:1 {KOTLIN} sun.misc.Unsafe", result)
        self.assertIn(f"Example.kt:2 {KOTLIN} jdk.internal.misc.*", result)
        kotlin_only = json.loads(self.check(audit, 0))
        self.assertEqual(kotlin_only["excluded"][0]["truss_code"], JAVA)
        (self.work / "Example.java").write_text("import java.util.List; class Example {}")
        mixed = json.loads(self.check(audit, 0))["outcomes"]
        self.assertEqual([(r["truss_code"], r["status"], r["existing_count"]) for r in mixed],
                         [(JAVA, "pass", 0), (KOTLIN, "violation", 2)])
        src.write_text("import jdk.\nclass {")
        partial = json.loads(self.check(audit, 1))["outcomes"]
        self.assertEqual([r["status"] for r in partial], ["pass", "not_run"])
