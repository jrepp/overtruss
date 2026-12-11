#!/usr/bin/env bash
set -euo pipefail

TAG="${1:?usage: scripts/sign-release.sh <tag> [ssh-key-path]}"
KEY_PATH="${2:-${HOME}/.ssh/id_ed25519}"
REPO="${GH_REPO:-jrepp/overtruss}"

TMPDIR_SIGN=$(mktemp -d)
trap 'rm -rf "$TMPDIR_SIGN"' EXIT

echo "Downloading SHA256SUMS for ${REPO}@${TAG}..."
gh release download "${TAG}" --repo "${REPO}" --pattern "SHA256SUMS" --dir "${TMPDIR_SIGN}"

echo "Signing SHA256SUMS with ${KEY_PATH} (namespace: overtruss-release)..."
ssh-keygen -Y sign -f "${KEY_PATH}" -n overtruss-release "${TMPDIR_SIGN}/SHA256SUMS"

echo "Verifying signature against ALLOWED_SIGNERS..."
ssh-keygen -Y verify -f ALLOWED_SIGNERS -I jrepp -n overtruss-release \
  -s "${TMPDIR_SIGN}/SHA256SUMS.sig" < "${TMPDIR_SIGN}/SHA256SUMS"

echo "Uploading SHA256SUMS.sig to ${REPO}@${TAG}..."
gh release upload "${TAG}" "${TMPDIR_SIGN}/SHA256SUMS.sig" --repo "${REPO}" --clobber
echo "Signed and verified release ${TAG}."
