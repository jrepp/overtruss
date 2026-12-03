# Releasing OverTruss

OverTruss versions are Git tags: `vX.Y.Z` is a release and
`vX.Y.Z-rc.N` is the N-th release candidate of `vX.Y.Z`. A candidate is
previewed on real codebases and then approved into the release. The whole
flow runs through GitHub Actions; nothing is tagged from a laptop.

## Flow

1. Open a pull request with a conventional-commit title. CI and the
   fast PR gate must pass and a reviewer must approve. Merging to `main`
   is blocked except through a pull request.
2. release-please opens a **release PR** from the merged conventional
   commits with the version bump and changelog. Merging it tags the
   **candidate** automatically (a pre-release).
3. Preview the candidate on one or more consuming repositories:

   ```sh
   just install-at v1.2.3-rc.N
   overtruss check --strict --point ci /path/to/consuming/repo
   overtruss map --root /path/to/consuming/repo
   ```

   or, in one step, `just preview v1.2.3-rc.N /path/to/consuming/repo`.
4. If the preview is clean, approve it: run the **Release** workflow with
   the base version and `release`. It tags the full release. If the
   preview surfaces a problem, fix it on `main` and let release-please cut
   another candidate.

## Installing a release

In any Go module:

```sh
go install github.com/jrepp/overtruss/cmd/overtruss@v1.2.3
overtruss version
```

The Go module proxy serves the tagged version, and the binary reports it
(`overtruss version`) and records it in evidence artifacts. A candidate
installs the same way with `@v1.2.3-rc.N`.

## Version rules

- `vX.Y.Z` names a release; `vX.Y.Z-rc.N` names a candidate.
- The Go module stays at `v0`/`v1`. A `v2+` tag is refused by
  `versioncheck` and the release workflow, because a major bump renames the
  module path (`github.com/jrepp/overtruss/v2`) and every import path. Do not
  cut a `v2` without a deliberate, separate module-path migration.
- A release is tagged only after at least one candidate of that version
  has been previewed and approved.
- The same version is never re-tagged. A rejected candidate gets the next
  candidate number, never a rewrite.
- Candidates and releases always tag `main`; the workflow refuses any
  other branch.
