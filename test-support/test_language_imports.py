"""Acceptance cases for the source-launched Java and TypeScript frontends."""

import json
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
JAVA = "java.hygiene.internal-jdk-imports"
TS = "typescript.architecture.restricted-named-imports"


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
        client.write_text("import {")
        self.check(command, 2)
