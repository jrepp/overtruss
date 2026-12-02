import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from pr_allowances import approval, compare


class ApprovalTest(unittest.TestCase):
    def test_requires_independent_writer_and_exact_comparison(self):
        command = "/overtruss approve base head"
        for body, login, user_id, kind, access, expected in [
            (command, "owner", 2, "User", "admin", "owner"),
            (command, "author", 1, "User", "admin", None),
            (command, "reader", 2, "User", "read", None),
            (command, "bot", 2, "Bot", "write", None),
            (" " + command, "owner", 2, "User", "write", None),
            (command + "-old", "owner", 2, "User", "write", None),
        ]:
            with self.subTest(login=login, body=body):
                comment = {"body": body, "user": {"id": user_id, "type": kind, "login": login}}
                self.assertEqual(expected, approval([comment], command, 1, lambda _: access, lambda _: True))

    def test_editing_another_users_comment_cannot_grant_approval(self):
        comment = {"body": "approve", "user": {"id": 2, "type": "User", "login": "owner"}}
        self.assertIsNone(approval([comment], "approve", 1, lambda _: "admin", lambda _: False))

    def test_comparison_publishes_decision_for_the_exact_head(self):
        base, head = "b" * 40, "a" * 40
        command = f"/overtruss approve {base} {head}"
        pr = {"state": "open", "base": {"ref": "main", "sha": base}, "head": {"sha": head}, "user": {"id": 1}}
        for result_code, approved, decision in [(0, False, "success"), (1, False, "failure"),
                                                 (1, True, "success"), (2, True, "success"),
                                                 (3, True, "error")]:
            with self.subTest(code=result_code, approved=approved), tempfile.TemporaryDirectory() as temp:
                statuses, reports = [], []
                def api(path, *args):
                    if path.endswith("/pulls/12"):
                        return json.dumps(pr)
                    if path.endswith("/issues/12/comments"):
                        reports.append(args[-1])
                    elif path.endswith("/statuses/" + head):
                        statuses.append(next(a for a in args if a.startswith("state="))[6:])
                    elif path.endswith("/collaborators/owner/permission"):
                        return '{"permission":"write"}'
                    elif path == "graphql":
                        return '{"data":{"node":{"lastEditedAt":null}}}'
                    else:
                        self.fail(f"unexpected API call: {path}")
                    return "{}"

                comments = [{"body": command, "user": {"id": 2, "login": "owner", "type": "User"}, "node_id": "node"}] if approved else []
                summary = Path(temp) / "summary"
                env = {"GITHUB_STEP_SUMMARY": str(summary), "GITHUB_SERVER_URL": "https://example.invalid",
                       "GITHUB_REPOSITORY": "org/repo", "GITHUB_RUN_ID": "123", "RUNNER_TEMP": temp}
                results = [subprocess.CompletedProcess([], 0), subprocess.CompletedProcess([], result_code, "delta", "")]
                with patch.dict(os.environ, env), patch("pr_allowances.gh", side_effect=api), \
                        patch("pr_allowances.pages", return_value=comments), \
                        patch("pr_allowances.subprocess.run", side_effect=results) as run:
                    if decision == "success":
                        compare("repos/org/repo", 12, "main")
                    else:
                        with self.assertRaises((ValueError, SystemExit)):
                            compare("repos/org/repo", 12, "main")
                    self.assertEqual(run.call_args.args[0], [str(Path(temp) / "overtruss"), "allowances", base, head])
                self.assertEqual(statuses, ["pending", decision])
                self.assertIn("delta", reports[0])
                self.assertIn(head, summary.read_text())
