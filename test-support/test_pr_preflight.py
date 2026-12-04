import sys
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
import pr_preflight


class PreflightTest(unittest.TestCase):
    def test_trusted_workflow_permissions(self):
        workflow = (pr_preflight.ROOT / pr_preflight.WORKFLOW).read_text()
        self.assertEqual([], pr_preflight.workflow_diagnostics(workflow))
        old = workflow.replace("pull-requests: write", "pull-requests: read")
        self.assertEqual(["trusted base compare job needs pull-requests: write"], pr_preflight.workflow_diagnostics(old))
        missing = workflow.replace("      statuses: write\n", "")
        self.assertEqual(["trusted base compare job needs statuses: write"], pr_preflight.workflow_diagnostics(missing))

    def test_refuses_uncommitted_candidate(self):
        with patch.object(sys, "argv", ["pr_preflight"]), patch.object(pr_preflight, "command") as run:
            run.return_value.stdout = " M policy.yml\n"
            self.assertEqual(2, pr_preflight.main())
            run.assert_called_once()

    def test_growth_remains_a_failure_after_ci_passes(self):
        with patch.object(sys, "argv", ["pr_preflight"]), patch.object(pr_preflight, "command") as run, \
                patch.object(pr_preflight, "revision", side_effect=["b" * 40, "a" * 40]), \
                patch.object(pr_preflight, "compare_base", return_value=True) as compare, \
                patch.object(pr_preflight.subprocess, "run") as describe:
            run.return_value.stdout = ""
            describe.return_value.returncode = 1
            self.assertEqual(1, pr_preflight.main())
            compare.assert_called_once_with("b" * 40, "a" * 40)
            self.assertIn(unittest.mock.call("just", "ci"), run.call_args_list)
