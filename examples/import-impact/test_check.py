import unittest
from check import dependents, findings_payload


class ImpactTest(unittest.TestCase):
    def test_diamond_cycle_and_isolated_package(self):
        graph = {"schema": "overtruss/go-import-graph/v1", "packages": [
            {"directory": directory, "imports": imports}
            for directory, imports in {
                "app": ["api", "worker"], "api": ["shared"], "worker": ["shared"],
                "shared": ["api"], "other": [],
            }.items()
        ]}
        self.assertEqual(dependents(graph, "shared"), ["api", "app", "worker"])
        self.assertEqual(dependents(graph, "other"), [])
        with self.assertRaises(ValueError):
            dependents(graph, "missing")

    def test_findings_v1_payload(self):
        clean = findings_payload("shared", ["api", "worker"], 2)
        self.assertEqual(clean, {"schema": "overtruss/findings/v1", "findings": []})
        over = findings_payload("shared", ["api", "app", "worker"], 1)
        self.assertEqual(over["schema"], "overtruss/findings/v1")
        self.assertEqual(over["findings"][0]["key"], "shared")
        self.assertEqual(over["findings"][0]["weight"], 2)
