# Native Python checker

`overtruss-python` checks the structure of a Python project or `uv` / PEP 621
workspace: its `.py` modules and `pyproject.toml` manifests. It is one static
binary. It parses modern Python 3.12–3.15 syntax (PEP 695 type parameters and
`type` aliases, PEP 701 f-strings, PEP 750 template strings, PEP 810
`lazy import`, `match`/`case`, and `except*`), needs no Python runtime or
`.venv`, and runs no project code.

```sh
cargo install --git https://github.com/jrepp/overtruss --locked overtruss-python
overtruss-python list
overtruss-python audit .
overtruss-python check --all .
overtruss-python check python.architecture.acyclic-modules .
overtruss-python map --data .overtruss/map.json .
```

Exit 0 is clean, 1 is findings, and 2 is invalid input: a malformed config or
baseline, a source or `pyproject.toml` that does not parse, conflicting config
in both `pyproject.toml` and `overtruss-python.json`, or a truss whose required
declaration is missing. `audit --json` prints the `truss-result/v1` artifact
the other producers emit, so `overtruss report` and `overtruss audit --polyglot`
combine it with them.

## The checks

| Truss code | One finding counts |
| --- | --- |
| `python.architecture.acyclic-modules` | One strongly connected group of production modules that import each other in a cycle, shown as its shortest cycle. `if TYPE_CHECKING:` guards, function-local deferred imports, `lazy import`, and test files are left out. |
| `python.architecture.file-size-limit` | One `.py` file over `file-lines` physical lines (default 1000). |
| `python.architecture.layered-imports` | One import from a file under a `forbid-imports` source prefix to a path prefix or package listed for it (with `!` exceptions). |
| `python.architecture.restricted-named-imports` | One import, re-export, or module-alias usage of a `module#name` symbol declared in `restricted-imports` outside exempted adapter files. |
| `python.complexity.parameter-limit` | One `def` or `async def` declaring more than `max-parameters` parameters (default 7), excluding `self`/`cls` method receivers and `@overload` typing stubs. |
| `python.concurrency.owned-tasks` | One bare expression spawning `asyncio.create_task`, `loop.create_task`, or `asyncio.ensure_future` whose returned `Task` handle is discarded (`asyncio.TaskGroup` spawns are owned and pass). |
| `python.configuration.read-at-entrypoints` | One `os.environ`, `os.environb`, or `os.getenv` read in a production file outside the declared `entrypoints`. |
| `python.contract.validated-boundary-payload` | One production site casting or annotating `.json()` without runtime validation, or reading raw `request.json()` in a route handler without schema validation. |
| `python.determinism.injected-clock` | One direct wall-clock call (`datetime.now`, `datetime.utcnow`, `date.today`, `time.time`, `time.time_ns`) in a production file outside declared `entrypoints`. |
| `python.errors.empty-catch` | One `except` or `except*` handler holding only `pass` or `...` (unless `catch-comment-explains` is set and a `#` comment explains why). |
| `python.workspace.dependencies-have-version-constraints` | One dependency in `pyproject.toml` (`project.dependencies`, `project.optional-dependencies`, `dependency-groups`, or `tool.uv.dev-dependencies`) lacking a bounding version specifier or full 40-digit Git commit pin (workspace/path sources in `[tool.uv.sources]` pass). |

Module resolution covers classic packages (`__init__.py`), PEP 420 implicit
namespace directories, `src/` layouts, relative imports (`from . import`,
`from ..pkg import`), and nested workspace packages with `pyproject.toml`.

The walker skips `.git`, `.overtruss`, `.venv`, `venv`, `__pycache__`, `.tox`,
`.nox`, `.mypy_cache`, `.ruff_cache`, `.pytest_cache`, `build`, `dist`,
`.eggs`, `*.egg-info`, `site-packages`, `node_modules`, `vendor`, `target`, and
`.pyi` type stubs. Test files are `test_*.py`, `*_test.py`, `conftest.py`, or
files under `test`, `tests`, or `testing`.

## Configuration

Configure `[tool.overtruss]` in `pyproject.toml` (recommended for modern Python
projects) or `overtruss-python.json` at the audit root. Both `kebab-case` and
`snake_case` keys are accepted; declaring both files' OverTruss sections at
once exits 2 so policy has one source of truth.

```toml
[tool.overtruss]
file-lines = 800
max-parameters = 6
catch-comment-explains = false
entrypoints = ["src/app/cli.py", "src/app/main.py", "scripts"]
exclude = ["migrations", "tests/fixtures"]

[tool.overtruss.forbid-imports]
"src/app/domain" = ["src/app/api", "fastapi", "httpx"]
"src/app/api" = ["src/app/infra", "!src/app/infra/dto"]

[[tool.overtruss.restricted-imports]]
files = ["src/**/*.py"]
except = ["src/app/infra/db.py"]
module = "sqlalchemy"
name = "create_engine"
reason = "Acquire database engines through src/app/infra/db.py."
```

## Baselines

Every truss takes a shrink-only baseline counted by owning directory:
`overtruss-python baseline CODE ROOT` records counts at
`truss/baselines/CODE.txt`, and `check` then fails only when a directory's
count rises. Recording growth requires `--grow-reason TEXT`.

## Acceptance

`acceptance.yml` indexes one case per truss in the `truss-acceptance/v1`
schema: a negative root under `tests/fixtures/CODE/bad` recording exact output
in `findings.txt` and a positive root under `clean`.
`cargo test --locked -p overtruss-python` replays every pair through the built
executable.
