# OverTruss contributors

Read [llms.txt](truss/llms.txt) for the current CLI contract. Use a truss code as the join key between a language implementation, its acceptance case, findings, and baselines. Use defined types for domain values such as truss codes, modes and phases. Decode or format text at system boundaries. Record each corrected checker regression with a named failing and passing fixture pair and its expected measurement. Follow the [regression guide](docs/dev/trusses.md#recording-a-regression) and replay it with `just regression TRUSS_CODE`. A Go implementation belongs under go and a Cargo-native implementation under rust.

- For a new check or a changed rule, use [truss-author](.agents/skills/truss-author/SKILL.md).
- For a finding, failed gate or stale baseline, use [truss-investigate](.agents/skills/truss-investigate/SKILL.md).
- For installing OverTruss in another repository, use [truss-adopt](.agents/skills/truss-adopt/SKILL.md).

Run `just ci` for the parallel verification lanes. Run `just truss-manual` after changing Go rules or their examples. The Astro site and both CLIs use truss/llms.txt directly. Update that file when bootstrap behavior changes. Follow `uvx docuchango bootstrap --guide agent` for engineering documents and validate them with `uvx docuchango validate`.

Use `just maintainer docs` for acceptance authoring guidance, `just maintainer audit` to check shared-catalog links, and `just maintainer init-test --language LANGUAGE --kind KIND SHARED_ID` to scaffold evidence for a missing binding. A draft stays out of the shared capability matrix until its native acceptance case passes and its binding is registered. Run `just maintainer test SHARED_ID` to replay a shared control across its implemented languages.

For any change to how the site, the map, a report or the manual looks, read [design/README.md](design/README.md) first. Colours and the mark come from design/tokens.json and design/marks. Run `just design` after changing them and `just design-check` before committing.
