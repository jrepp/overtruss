"""Publish the trusted allowance comparison for a pull request on the default branch."""

from collections.abc import Callable
import html
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from typing import Any

type Comment = dict[str, Any]


def gh(path: str, *args: str) -> str:
    return subprocess.check_output(["gh", "api", path, *args], text=True)


def pages(path: str) -> list[dict[str, Any]]:
    return [item for page in json.loads(gh(path, "--paginate", "--slurp")) for item in page]


def revision(sha: str) -> str:
    if not re.fullmatch(r"[0-9a-f]{40}", sha):
        raise ValueError("invalid GitHub commit ID")
    return sha


def relevant_pulls(event: dict[str, Any], api: str, branch: str) -> list[int]:
    if "issue" in event:
        return [int(event["issue"]["number"])] if "pull_request" in event["issue"] else []
    sha = revision(event["workflow_run"]["head_sha"])
    return [
        int(pr["number"])
        for pr in pages(f"{api}/commits/{sha}/pulls")
        if pr["state"] == "open" and pr["head"]["sha"] == sha and pr["base"]["ref"] == branch
    ]


def unedited(comment: Comment) -> bool:
    query = "query($id:ID!){node(id:$id){... on IssueComment{lastEditedAt}}}"
    data = json.loads(gh("graphql", "-f", f"query={query}", "-F", f"id={comment['node_id']}"))
    return data["data"]["node"]["lastEditedAt"] is None


def approval(
    comments: list[Comment],
    command: str,
    author_id: int,
    permission: Callable[[str], str],
    original: Callable[[Comment], bool] = unedited,
) -> str | None:
    for comment in comments:
        user = comment["user"]
        if (
            user["type"] == "User"
            and user["id"] != author_id
            and comment["body"].rstrip() == command
            and original(comment)
            and permission(user["login"]) in {"admin", "write", "maintain"}
        ):
            return str(user["login"])
    return None


def publish_report(api: str, number: int, comments: list[Comment], summary: str) -> None:
    marker = "<!-- overtruss-allowance-comparison -->"
    body = f"{marker}\n{summary}"
    for comment in comments:
        if comment["user"]["login"] == "github-actions[bot]" and comment["body"].startswith(marker):
            gh(f"{api}/issues/comments/{comment['id']}", "-X", "PATCH", "-f", f"body={body}")
            return
    gh(f"{api}/issues/{number}/comments", "-f", f"body={body}")


def compare(api: str, number: int, branch: str) -> None:
    pr = json.loads(gh(f"{api}/pulls/{number}"))
    if pr["state"] != "open" or pr["base"]["ref"] != branch:
        return
    base, head = revision(pr["base"]["sha"]), revision(pr["head"]["sha"])
    target = f'{os.environ["GITHUB_SERVER_URL"]}/{os.environ["GITHUB_REPOSITORY"]}/actions/runs/{os.environ["GITHUB_RUN_ID"]}'

    def status(state: str, detail: str) -> None:
        gh(
            f"{api}/statuses/{head}",
            "-f",
            f"state={state}",
            "-f",
            "context=OverTruss / allowances",
            "-f",
            f"description={detail}",
            "-f",
            f"target_url={target}",
        )

    status("pending", "Comparing recorded allowances")
    command = f"/overtruss approve {base} {head}"
    try:
        subprocess.run(
            ["git", "fetch", "--no-tags", "--depth=1", "origin", base, f"refs/pull/{number}/head"],
            check=True,
        )
        run = subprocess.run(
            [str(Path(os.environ["RUNNER_TEMP"]) / "overtruss"), "allowances", base, head],
            capture_output=True,
            text=True,
            check=False,
        )
        report = (run.stdout + run.stderr).strip()
        details = f"## OverTruss allowance comparison\n\nBase `{base}` · candidate `{head}`\n\n"
        if run.returncode in (1, 2):
            details += f"An independent maintainer can approve this comparison with a PR comment:\n\n`{command}`\n\n"
        rendered = html.escape(report)
        with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a", encoding="utf-8") as summary:
            summary.write(f"{details}<pre>{rendered[:85000]}</pre>\n")
        comments = pages(f"{api}/issues/{number}/comments")
        excerpt = rendered[:40000]
        if len(excerpt) < len(rendered):
            excerpt += f"\n… see the run summary: {target}"
        publish_report(api, number, comments, f"{details}<pre>{excerpt}</pre>")
        if run.returncode == 0:
            status("success", "No allowance growth or enforcement weakening")
            return
        if run.returncode not in (1, 2):
            raise ValueError("Invalid comparison inputs. See the run summary.")

        def permission(login: str) -> str:
            return str(json.loads(gh(f"{api}/collaborators/{login}/permission"))["permission"])

        reviewer = approval(comments, command, pr["user"]["id"], permission)
        if reviewer:
            status("success", f"Allowance change approved by {reviewer}")
            return
    except Exception:
        status("error", "Allowance comparison could not be verified")
        raise
    status("failure", "Allowance change needs approval. See the run summary.")
    raise SystemExit(1)


if __name__ == "__main__":
    api = "repos/" + os.environ["GITHUB_REPOSITORY"]
    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text(encoding="utf-8"))
    branch = event["repository"]["default_branch"]
    if sys.argv[1] == "resolve":
        print(json.dumps(relevant_pulls(event, api, branch)))
    else:
        compare(api, int(sys.argv[1]), branch)
