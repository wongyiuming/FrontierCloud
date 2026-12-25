#!/usr/bin/env bash
# Run the priority regression on the same fresh, private HTTPS Master as browser acceptance.
set -euo pipefail
cd "$(dirname "$0")/.."
unset FRONTIERCLOUD_TEST_STORAGE_FLEET
export FRONTIERCLOUD_TEST_ADMIN_PRIORITY=1
exec bash scripts/test-browser-security.sh
