#!/usr/bin/env bash
# Build isolated test images from the same allowlisted source as offline kits.
set -euo pipefail
cd "$(dirname "$0")/.."
revision=${1:-local}
[[ "$revision" == local || "$revision" =~ ^[a-f0-9]{40}$ ]]
work=$(mktemp -d /tmp/fc-plain-build-XXXXXXXX)
trap 'rm -f -- "$work/source.tar"; rmdir -- "$work"' EXIT
python3 -c 'from pathlib import Path
from scripts.offline_build import write_source
import sys
write_source(Path.cwd(), Path(sys.argv[1]))' "$work/source.tar"
build_fixture() {
  DOCKER_BUILDKIT=0 docker build --memory=1g --memory-swap=1g --cpu-period=100000 --cpu-quota=100000 \
    --build-arg "REVISION=$revision" "$@" - < "$work/source.tar"
}
build_fixture -f Dockerfile -t "frontiercloud-plain-test-web:$revision"
build_fixture -f nginx/Dockerfile -t "frontiercloud-plain-test-nginx:$revision"
if [[ -n "${2:-}" ]]; then
  build_fixture -f Dockerfile --target build -t "$2"
fi
