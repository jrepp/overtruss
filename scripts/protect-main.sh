#!/usr/bin/env bash
# Enable branch protection on main: no direct pushes, one approving review,
# admins included, and no force-push or deletion. Idempotent; run once.
set -euo pipefail

repo="jrepp/overtruss"

gh api -X PUT "repos/$repo/branches/main/protection" \
  -H "Accept: application/vnd.github+json" \
  --input - <<'JSON'
{
  "required_status_checks": null,
  "enforce_admins": true,
  "required_pull_request_reviews": {
    "dismiss_stale_reviews": true,
    "require_code_owner_reviews": false,
    "required_approving_review_count": 1
  },
  "restrictions": null,
  "required_linear_history": false,
  "allow_force_pushes": false,
  "allow_deletions": false
}
JSON

echo "branch protection set on main for $repo"
