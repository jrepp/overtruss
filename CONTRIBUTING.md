# Contributing to OverTruss

OverTruss is a structural checker for Go (and, experimentally, Rust). It
enforces its own rules on itself, so a change that the project would flag
is also a change that fails CI. This file is the short version; the
mechanics live in `AGENTS.md` and `docs/`.

## Before you start

- Open an issue first when the change is a new check, a rule change, or a
  behavior change. Bug fixes and small improvements can skip this.
- A new or changed check follows the
  [truss-author](.agents/skills/truss-author/SKILL.md) skill, which also
  establishes the language acceptance evidence.
- Read `truss/llms.txt` for the CLI contract and `docs/releasing.md` for
  how versions ship.

## Change workflow

1. Work on a branch off `main`, never on `main` directly.
2. Commit with [Conventional Commits](https://www.conventionalcommits.org/):
   `type(scope): summary`. Types are `feat`, `fix`, `docs`, `refactor`,
   `test`, `chore`, `perf`, and `revert`. A breaking change uses `feat!`
   or `fix!` with a `BREAKING CHANGE:` footer.
3. Open a pull request with a conventional-commit title. The PR gate runs
   format, vet, build, and unit tests; the full CI matrix runs the
   acceptance suite and self-check.
4. Keep the change small and focused; do not batch unrelated work.
5. Request review and address the feedback. CI must be green and a reviewer
   must approve before merge.

## Rules the repo enforces on itself

- `overtruss check --strict --point ci .` must pass — this includes the
  architecture target (`truss/architecture.yml`) and the shrink-only
  import-edge allowlist.
- `gofmt`, `go vet`, and the lint and test gates must pass.
- A new internal package or import edge is a structural change: update
  `truss/architecture.yml` (or run `overtruss architecture init` to re-seed
  it) and record the edge in the allowlist.
- Repeated literals and bare magic numbers are named constants.

## Versions

Releases follow `docs/releasing.md`. The version in the root `Cargo.toml`
is the release switch: merging `X.Y.Z-rc.N` publishes a candidate, a human
previews it on codebases, and merging `X.Y.Z` releases it. The Go module
stays at `v0`/`v1`.
