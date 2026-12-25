#!/usr/bin/env bash
# Only the isolated network namespace holder may configure its own loopback.
# The browser and test media endpoint run in a second, unprivileged container.
set -euo pipefail
cd "$(dirname "$0")/.."
image=${FRONTIERCLOUD_TEST_NETEM_IMAGE:?Set a local Playwright Python image with Chromium and iproute2}
image=$(docker image inspect --format '{{.Id}}' "$image")
holder=$(docker run -d --pull never --network none --cap-drop ALL --cap-add NET_ADMIN \
  --read-only --memory=48m --memory-swap=48m --pids-limit=16 --cpus=0.1 \
  "$image" sleep 240)
[[ "$holder" =~ ^[a-f0-9]{64}$ ]]
trap 'docker rm -f "$holder" >/dev/null' EXIT
test "$(docker inspect --format '{{.HostConfig.NetworkMode}}' "$holder")" = none
docker exec "$holder" sh -ec '
  test "$(ls /sys/class/net)" = lo
  tc qdisc add dev lo root netem delay 25ms 10ms loss random 1%
'
docker run --rm --pull never --network "container:$holder" --cap-drop ALL \
  --memory=640m --memory-swap=640m --shm-size=128m --pids-limit=256 --cpus=0.7 \
  -v "$PWD/static:/src/static:ro" -v "$PWD/tests:/src/tests:ro" -w /src "$image" sh -ec '
    driver=$(python3 -c "import pathlib,playwright;print(pathlib.Path(playwright.__file__).parent / \"driver\")")
    "$driver/node" tests/audio_continuous_browser.mjs --silent --disconnect \
      --fixtures /tmp/audio --browser /usr/bin/chromium --playwright "$driver/package"
  '
stats=$(docker exec "$holder" tc -s qdisc show dev lo)
printf '%s\n' "$stats"
grep -Eq 'dropped [1-9][0-9]*,' <<<"$stats"
