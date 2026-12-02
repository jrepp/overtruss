import unittest
from check import dependents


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
