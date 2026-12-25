#!/usr/bin/env bash
# Actual fresh default Compose; never select a deployed project or data root.
set -euo pipefail
cd "$(dirname "$0")/.."
revision="${FRONTIERCLOUD_REVISION:-local}"
[[ "$revision" == local || "$revision" =~ ^[a-f0-9]{40}$ ]]
source scripts/test-native-loopback-lib.sh
work=$(mktemp -d /tmp/fc-native-default-XXXXXXXX)
prefix="fc-native-default-$(cat /proc/sys/kernel/random/uuid)"
project=
ip_holder=
compose() {
  docker compose --project-directory "$work" --env-file /dev/null -p "$project" \
    -f "$PWD/docker-compose.yaml" -f "$PWD/tests/native-loopback.compose.yaml" "$@"
}
cleanup() {
  if [[ "$ip_holder" == "$prefix-"* ]]; then
    docker rm -f "$ip_holder" >/dev/null 2>&1 || true
    ip_holder=
  fi
  if [[ "$project" == "$prefix-"* && "$prefix" == fc-native-default-* ]]; then
    compose down --volumes --remove-orphans >/dev/null
  fi
}
diagnose() {
  if [[ "$project" == "$prefix-"* ]]; then
    compose logs --no-color --tail=15 nginx >&2 || true
  fi
}
trap diagnose ERR
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export FRONTIERCLOUD_REVISION="$revision"
export TLS_ENABLED=false SERVER_NAME=localhost DB_TYPE=sqlite PUBLIC_ORIGIN=http://localhost
prepare_loopback_images
for database in sqlite; do
  project="$prefix-$database"
  export COMPOSE_PROJECT_NAME="$project" DATA_DIRECTORY="$work/data-$database"
  check_loopback_compose
  compose up -d --pull never --no-build --wait --wait-timeout 180
  for component in web nginx; do
    cid=$(compose ps -q "$component")
    test "$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' "$cid")" = "$project"
    image=$(docker inspect --format '{{.Image}}' "$cid")
    test "$(docker image inspect --format '{{index .Config.Labels "frontiercloud.revision"}}' "$image")" = "$revision"
    test "$(docker image inspect --format '{{index .Config.Labels "frontiercloud.runtime"}}' "$image")" = go
  done
  compose exec -T web sh -ec 'test "$(id -u)" = 10001; test "$(readlink /proc/1/exe)" = /app/frontiercloud
    for tool in python python3 mysql; do if command -v "$tool"; then exit 1; fi; done'
  test "$(compose config --services | sort | tr '\n' ' ')" = \
    'certificate-agent certificate-init host-port-monitor media-init nginx redis secrets-init stun web '
  nginx_id=$(compose ps -q nginx)
  address=$(docker inspect --format "{{with index .NetworkSettings.Networks \"${project}_default\"}}{{.IPAddress}}{{end}}" "$nginx_id")
  [[ "$address" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]
  verify_home() {
    local args=(--noproxy '*' --connect-to "localhost:80:$address:80" --fail --silent --show-error --max-time 5)
    curl "${args[@]}" --retry 10 --retry-all-errors --retry-delay 1 http://localhost/health/ready >/dev/null
    curl "${args[@]}" --location --max-redirs 1 http://localhost/ -o "$work/home.html"
    grep -q '<title>前沿娱乐</title>' "$work/home.html"
  }
  verify_home
  test -f "$DATA_DIRECTORY/.native-runtime"
  # The receipt is deliberately 0600 and owned by the runtime UID, not the
  # unprivileged CI host user. Hash it as that UID without weakening permissions.
  receipt=$(compose exec --interactive=false -T web sha256sum /app/data/.native-runtime | cut -d' ' -f1)
  test "$(stat -c %a "$DATA_DIRECTORY/frontiercloud.db")" = 600
  compose stop web
  compose restart redis
  compose up -d --pull never --no-build --wait --wait-timeout 180
  test "$(compose exec --interactive=false -T web sha256sum /app/data/.native-runtime | cut -d' ' -f1)" = "$receipt"
  verify_home
  # Force a different Web address while keeping Nginx alive. Merely restarting
  # Web can accidentally reuse the old IP and conceal stale upstream DNS.
  nginx_before=$(compose ps -q nginx)
  web_before=$(compose ps -q web)
  old_ip=$(docker inspect --format "{{with index .NetworkSettings.Networks \"${project}_default\"}}{{.IPAddress}}{{end}}" "$web_before")
  test -n "$old_ip"
  compose stop web
  compose rm -f web
  ip_holder="$project-ip-holder"
  # Let the Engine allocate the holder address. Engines with automatic IPAM
  # reject --ip on their default subnet; consuming the next free address works
  # with both first-free and sequential allocators. Assert actual change below.
  docker run -d --pull never --name "$ip_holder" --network "${project}_default" \
    --entrypoint /bin/sleep "frontiercloud-plain-test-nginx:$revision" 240 >/dev/null
  compose up -d --pull never --no-build --no-deps --wait --wait-timeout 180 web
  new_ip=$(docker inspect --format "{{with index .NetworkSettings.Networks \"${project}_default\"}}{{.IPAddress}}{{end}}" "$(compose ps -q web)")
  test -n "$new_ip"
  test "$new_ip" != "$old_ip"
  test "$(compose ps -q nginx)" = "$nginx_before"
  verify_home
  test "$(compose exec --interactive=false -T web sha256sum /app/data/.native-runtime | cut -d' ' -f1)" = "$receipt"
  python3 scripts/check_cpu_quiescence.py "$(compose ps -q web)" --timeout 30
  cleanup
  project=
  printf 'PASS: actual native default %s bootstrap, no Python, persistent store and cache restart\n' "$database"
done
# Retain only this private host child for bounded diagnostics; no global prune.
