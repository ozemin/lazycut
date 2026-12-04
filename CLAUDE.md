# lazycut

## Before opening a PR

- If the change touches Go code under `video/` or `ui/`, run `scripts/bench-compare.sh origin/main` (takes a few minutes) and paste `bench-out/benchstat.txt` into the PR description under a "Benchmarks" heading.
- Report only rows where benchstat shows a significant change (no `~`). If nothing changed significantly, say so in one line.
- Numbers are from the local machine; the `bench` CI job posts the same comparison from a hosted runner. Neither is a gate.
