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

    def test_project_eslint_audit(self):
        modules = self.work / "node_modules"
        modules.mkdir()
        config = self.work / "eslint.config.mjs"
        policy = self.work / "policy.json"
        command = ["node", ROOT / "typescript/cli.mjs", "audit", "--json", self.work, policy]
        mapping = {"no-alert": "javascript.ui.alert", "no-debugger": "javascript.debug.breakpoint",
                   "no-eval": "javascript.security.eval"}
        policy.write_text(json.dumps({"files": ["*.js"], "eslint": mapping}))
        self.assertTrue(all(r["status"] == "not_run" for r in json.loads(self.check(command, 1))["outcomes"]))
        (modules / "eslint").symlink_to(ROOT / "typescript/node_modules/eslint")
        config.write_text("export default [{rules:{'no-debugger':'warn','no-alert':'error','no-eval':'off'}},"
                          "{files:['broken.js'],rules:{'no-alert':'off'}}];")
        (self.work / "example.js").write_text("debugger;\n// eslint-disable-next-line no-debugger\ndebugger;\n")
        result = json.loads(self.check(command, 0))
        clean, bad = result["outcomes"]
        self.assertEqual((clean["truss_code"], clean["status"]), (mapping["no-alert"], "pass"))
        self.assertEqual((bad["truss_code"], bad["status"], bad["existing_count"]),
                         (mapping["no-debugger"], "violation", 1))
        self.assertIn("example.js:1:1 warning", bad["sites"][0]["label"])
        self.assertIn("Suppressed example.js:3:1", bad["detail"])
        self.assertEqual(result["excluded"][0]["truss_code"], mapping["no-eval"])
        (self.work / "broken.js").write_text("const ;")
        clean, partial = json.loads(self.check(command, 1))["outcomes"]
        self.assertEqual(clean["status"], "pass")
        self.assertEqual((partial["status"], partial["sites"]), ("not_run", bad["sites"]))
        self.assertIn("broken.js:1:", partial["detail"])
        mapping["unknown"] = mapping["no-alert"]
        policy.write_text(json.dumps({"files": ["*.js"], "eslint": mapping}))
        self.check(command, 2)

    def test_java_policy_and_partial_compiler_evidence(self):
        cli = ROOT / "java/overtruss-jvm"
        audit = [cli, "audit", "--json", self.work]
        typed = "java.types.javac-generic-warnings"
        source = self.work / "src"
        source.mkdir()
        (source / "Example.java").write_text("class Example { MissingType field; }")
        (self.work / "outside.java").write_text("class Outside { MissingType field; }")
        (self.work / "example.kt").write_text("class Healthy")
        policy = self.work / "overtruss-java.properties"
        policy.write_text("javac.sources=src\n")
        outcomes = {r["truss_code"]: r for r in json.loads(self.check(audit, 1))["outcomes"]}
        self.assertEqual(outcomes[typed]["status"], "not_run")
        self.assertEqual(outcomes[typed]["coverage_scope"], {"targets": ["src"], "complete": False})
        self.assertIn("src/Example.java", outcomes[typed]["detail"])
        self.assertEqual(outcomes[JAVA]["status"], "pass")
        (source / "Example.java").write_text("class Example {}")
        self.check(audit, 0)
        policy.write_text("javac.sources=src\njavac.classpath=absent.jar\n")
        self.assertIn("Missing javac.classpath", self.check(audit, 1))
        policy.write_text("max-parameters=0")
        outcomes = {r["truss_code"]: r for r in json.loads(self.check(audit, 1))["outcomes"]}
        self.assertIn("positive integer", outcomes[JAVA]["detail"])
        self.assertEqual(outcomes[KOTLIN]["status"], "pass")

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
        self.assertEqual([(r["truss_code"], r["status"], r["existing_count"]) for r in mixed
                          if r["truss_code"] in (JAVA, KOTLIN)],
                         [(JAVA, "pass", 0), (KOTLIN, "violation", 2)])
        src.write_text("import jdk.\nclass {")
        partial = json.loads(self.check(audit, 1))["outcomes"]
        self.assertEqual([r["status"] for r in partial if r["truss_code"] in (JAVA, KOTLIN)], ["pass", "not_run"])
