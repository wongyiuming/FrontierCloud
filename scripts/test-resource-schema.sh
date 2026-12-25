#!/usr/bin/env bash
# Isolated schema and storage boundary tests for the development host.
set -euo pipefail
cd "$(dirname "$0")/.."
source_root="$PWD"
run="fc-schema-$(date +%s)-$$"
# Optional reusable caches affect compiler speed only, never database facts.
cache=()
if [ -n "${FC_GO_MOD_CACHE:-}" ]; then cache+=(-v "$FC_GO_MOD_CACHE:/go/pkg/mod"); fi
if [ -n "${FC_GO_BUILD_CACHE:-}" ]; then cache+=(-v "$FC_GO_BUILD_CACHE:/root/.cache/go-build"); fi
docker run --rm --name "$run-go" --label "frontiercloud.test.run=$run" \
    --cpus=2 --memory=3g --memory-swap=3g -e GOMAXPROCS=2 -e GOMEMLIMIT=512MiB -e GOGC=25 \
    -v "$source_root:/src:ro" "${cache[@]}" -w /src golang:1.26.12-bookworm \
    go test -p=2 -count=1 -race -v ./internal/store/schema ./internal/store/business
printf '%s\n' 'PASS: isolated SQLite schema and storage business tests with the Go race detector'
