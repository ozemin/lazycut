#!/usr/bin/env bash
# Usage: scripts/bench-compare.sh [base-ref]   (default: origin/main)
# Env: COUNT (runs per side, default 10), OUT (result dir, default bench-out)
set -euo pipefail

base=${1:-origin/main}
count=${COUNT:-10}
out=${OUT:-bench-out}
pkg=./video

tmp=$(mktemp -d)
cleanup() {
	git worktree remove --force "$tmp/base" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT

git worktree add --detach --quiet "$tmp/base" "$base"
(cd "$tmp/base" && go test -c -o "$tmp/base.test" "$pkg")
go test -c -o "$tmp/head.test" "$pkg"

mkdir -p "$out"
: >"$out/base.txt"
: >"$out/head.txt"
# Interleaved so drift in machine load hits both sides equally.
for i in $(seq "$count"); do
	echo "run $i/$count" >&2
	"$tmp/base.test" -test.run '^$' -test.bench . -test.benchmem >>"$out/base.txt"
	"$tmp/head.test" -test.run '^$' -test.bench . -test.benchmem >>"$out/head.txt"
done

go run golang.org/x/perf/cmd/benchstat@latest base="$out/base.txt" head="$out/head.txt" | tee "$out/benchstat.txt"
