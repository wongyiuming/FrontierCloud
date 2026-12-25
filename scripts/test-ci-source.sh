#!/usr/bin/env bash
# Source checks run on a checkout. Full acceptance runs on the development host.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 scripts/check_ci_budget.py
python3 scripts/check_cpu_boundary.py
python3 scripts/check_english_comments.py
python3 -m unittest discover -s tests -p 'test_*.py'
python3 scripts/check_ci_assets.py
git diff --check
# Native assets ship directly. Include every smoke suite, including new ones.
shopt -s globstar
for file in static/**/*.js; do node --check "$file"; done
node --test --test-concurrency=1 tests/*_smoke.mjs
