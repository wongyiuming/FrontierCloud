#!/usr/bin/env bash
# Real TLS/browser checks on a fresh isolated project; never target a live node.
set -euo pipefail
cd "$(dirname "$0")/.."
revision="${FRONTIERCLOUD_REVISION:-local}"
[[ "$revision" == local || "$revision" =~ ^[a-f0-9]{40}$ ]]
source scripts/test-native-loopback-lib.sh
# Small hosts often mount /tmp on a tmpfs smaller than the 1 GiB disk reserve.
work=$(mktemp -d /var/tmp/fc-browser-security-XXXXXXXX)
project="fc-browser-security-$(cat /proc/sys/kernel/random/uuid)"
fleet_active=0
fault_pid=
printf 'Browser fixture ownership: project=%s work=%s\n' "$project" "$work"
compose() {
  docker compose --project-directory "$work" --env-file /dev/null -p "$project" \
    -f "$PWD/docker-compose.yaml" -f "$PWD/tests/browser-tls.compose.yaml" \
    -f "$PWD/tests/native-loopback.compose.yaml" "$@"
}
cleanup_failed() {
  printf 'Browser fixture cleanup failed: %s; preserving project=%s work=%s\n' "$1" "$project" "$work" >&2
  exit 1
}
cleanup() {
  local resolved remaining ids sources source
  local -a container_ids
  [[ "$project" =~ ^fc-browser-security-[a-f0-9-]{36}$ ]] || cleanup_failed 'unexpected project identity'
  [[ -d "$work" && ! -L "$work" ]] || cleanup_failed 'work is missing or a symlink'
  resolved=$(readlink -f -- "$work") || cleanup_failed 'work cannot be resolved'
  [[ "$resolved" = "$work" && "$resolved" =~ ^/var/tmp/fc-browser-security-[a-zA-Z0-9]{8}$ ]] || cleanup_failed 'work is outside its exact temporary directory'
  if [[ -n "$fault_pid" ]]; then
    touch "$work/plain-results/cancel"
    wait "$fault_pid" || true
  fi
  if [[ "$fleet_active" == 1 ]]; then
    python3 tests/isolated_storage_fleet.py down || cleanup_failed 'storage project down did not complete'
  fi
  compose down --volumes --remove-orphans >/dev/null || cleanup_failed 'project down did not complete'
  remaining=$(docker ps -aq --filter "label=com.docker.compose.project=$project") || cleanup_failed 'container inventory failed'
  [[ -z "$remaining" ]] || cleanup_failed 'project containers remain'
  remaining=$(docker network ls -q --filter "label=com.docker.compose.project=$project") || cleanup_failed 'network inventory failed'
  [[ -z "$remaining" ]] || cleanup_failed 'project networks remain'
  remaining=$(docker volume ls -q --filter "label=com.docker.compose.project=$project") || cleanup_failed 'volume inventory failed'
  [[ -z "$remaining" ]] || cleanup_failed 'project volumes remain'
  # Include stopped containers: their bind mounts still refer to retained data.
  ids=$(docker ps -aq) || cleanup_failed 'mount owner inventory failed'
  if [[ -n "$ids" ]]; then
    readarray -t container_ids <<< "$ids"
    sources=
    for item in "${container_ids[@]}"; do
      if snapshot=$(docker inspect --format '{{range .Mounts}}{{println .Source}}{{end}}' "$item" 2>"$work/inspect-error"); then
        sources+="$snapshot"$'\n'
      elif grep -qi 'no such object' "$work/inspect-error" && ! docker inspect "$item" >/dev/null 2>&1; then
        continue
      else
        cleanup_failed 'mount inspection failed'
      fi
    done
    while IFS= read -r source; do
      [[ -z "$source" ]] && continue
      source=$(readlink -m -- "$source") || cleanup_failed 'mount cannot be resolved'
      [[ "$source" != "$resolved" && "$source" != "$resolved/"* && "$resolved" != "${source%/}/"* ]] || cleanup_failed 'a container still references work'
    done <<< "$sources"
  fi
  rm -rf -- "$resolved" || cleanup_failed 'work removal failed'
  [[ ! -e "$resolved" ]] || cleanup_failed 'work still exists'
  printf 'Browser fixture cleanup verified: project=%s work=%s removed\n' "$project" "$resolved"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export COMPOSE_PROJECT_NAME="$project" FRONTIERCLOUD_REVISION="$revision"
export REDIS_URL=redis://redis:6379/0
export DATA_DIRECTORY="$work/data" DB_TYPE=sqlite TLS_ENABLED=true SERVER_NAME=business.fixture.test
export FRONTIERCLOUD_TEST_TLS_WORK="$work" FRONTIERCLOUD_TEST_WORK="$work"
export SECURITY_CONTACT=https://reports.example.test/security
base=https://business.fixture.test
export PUBLIC_ORIGIN="$base"
mkdir -p "$work/private" "$work/published"
mkdir -p "$work/plain/plain-fixture" "$work/plain/plain-video" "$work/plain-results"
test_python=${FRONTIERCLOUD_TEST_PYTHON:-python3}
browser_image=${FRONTIERCLOUD_TEST_BROWSER_IMAGE:-}
for tool in openssl curl; do command -v "$tool" >/dev/null; done
if [[ -n "$browser_image" ]]; then
  browser_image=$(docker image inspect --format '{{.Id}}' "$browser_image")
  fixture_tool() {
    docker run --rm --pull never --network none --cpus=0.60 --memory=384m --memory-swap=384m \
      --cap-drop ALL -v "$work:$work" "$browser_image" "$@"
  }
  ffmpeg() { fixture_tool ffmpeg "$@"; }
  certutil() { fixture_tool certutil "$@"; }
  fixture_tool python3 -c 'import playwright.sync_api,sys; sys.exit(0 if __debug__ else "Python assertions must be enabled")'
else
  for tool in ffmpeg certutil unshare; do command -v "$tool" >/dev/null; done
  "$test_python" -c 'import playwright.sync_api,sys; sys.exit(0 if __debug__ else "Python assertions must be enabled")'
fi
# Leave the datastore empty. Silent media enters through authenticated Admin uploads.
for spec in '01-first:90' '02-second:8'; do
  name=${spec%:*}; duration=${spec#*:}
  ffmpeg -hide_banner -loglevel error -f lavfi -i "anullsrc=r=44100:cl=stereo" -t "$duration" \
    -c:a libmp3lame -b:a 128k -y "$work/plain/plain-fixture/$name.mp3"
done
ffmpeg -hide_banner -loglevel error -f lavfi -i 'anullsrc=r=16000:cl=mono' -t 1 \
  -c:a pcm_s16le -y "$work/plain/silence.wav"
ffmpeg -hide_banner -loglevel error -f lavfi -i 'testsrc2=size=320x180:rate=15:duration=10' \
  -an -c:v libx264 -threads 1 -preset ultrafast -pix_fmt yuv420p -movflags +faststart -y "$work/plain/plain-video/clip.mp4"
printf '[00:00.10]同步歌词第一行\n[00:01.00]同步歌词第二行\n' > "$work/plain/plain-lyrics.lrc"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 \
  -keyout "$work/ca.key" -out "$work/ca.pem" -subj '/CN=Disposable browser fixture CA' \
  -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign >/dev/null 2>&1
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes \
  -keyout "$work/key.pem" -out "$work/request.pem" -subj /CN=business.fixture.test >/dev/null 2>&1
printf '%s\n' 'subjectAltName=DNS:business.fixture.test,DNS:nginx' 'basicConstraints=critical,CA:FALSE' 'keyUsage=critical,digitalSignature' 'extendedKeyUsage=serverAuth' > "$work/extensions"
openssl x509 -req -in "$work/request.pem" -CA "$work/ca.pem" -CAkey "$work/ca.key" -CAcreateserial \
  -days 1 -extfile "$work/extensions" -out "$work/cert.pem" >/dev/null 2>&1
chmod 600 "$work/ca.key" "$work/key.pem"
# Compose mounts only the public CA into the unprivileged Web containers.
# Root's restrictive umask must not make this trust file unreadable.
chmod 644 "$work/ca.pem"
python3 - "$work" <<'PY'
import json,os,pathlib,sys,uuid
root=pathlib.Path(sys.argv[1]); generation=uuid.uuid4().hex
for name in ('private','published'):
    directory=root/name;directory.chmod(0o750);os.chown(directory,0,10001)
    target=directory/generation;target.mkdir(mode=0o750);os.chown(target,0,10001)
    for source,dest in (('cert.pem','fullchain.pem'),('key.pem','privkey.pem')):
        path=target/dest;path.write_bytes((root/source).read_bytes());path.chmod(0o640);os.chown(path,0,10001)
    pointer=directory/'current.json';pointer.write_text(json.dumps({'generation':generation}));pointer.chmod(0o640);os.chown(pointer,0,10001)
PY
assert_web_cpu() {
  local web_id resources
  web_id=$(compose ps -q web)
  test -n "$web_id"
  resources=$(docker inspect --format '{{.HostConfig.NanoCpus}}' "$web_id")
  test "$resources" = 1000000000
  printf 'Verified browser fixture Web %s: NanoCpus=%s (1 CPU)\n' "${web_id:0:12}" "$resources"
}
prepare_loopback_images
if [[ -n "${FRONTIERCLOUD_TEST_CERTIFICATE_BINARY:-}" ]]; then
  cp -- "$FRONTIERCLOUD_TEST_CERTIFICATE_BINARY" "$work/certificate.test"
else
  docker run --rm --cpus=1 --memory=1g --memory-swap=1g -e GOMAXPROCS=1 -e CGO_ENABLED=0 \
    -v "$PWD:/src:ro" -v "$work:/out" -w /src "golang:$(awk '$1=="go" {print $2}' go.mod)-bookworm" \
    go test -c -p=1 -o /out/certificate.test ./internal/certmanager
fi
if [[ -n "${FRONTIERCLOUD_TEST_OTP_BINARY:-}" ]]; then
  cp -- "$FRONTIERCLOUD_TEST_OTP_BINARY" "$work/browser-otp"
else
  docker run --rm --cpus=1 --memory=1g --memory-swap=1g -e GOMAXPROCS=1 -e CGO_ENABLED=0 \
    -v "$PWD:/src:ro" -v "$work:/out" -w /src "golang:$(awk '$1=="go" {print $2}' go.mod)-bookworm" \
    go build -p=1 -o /out/browser-otp ./tests/browser-otp
fi
chmod 755 "$work/certificate.test" "$work/browser-otp"
export FC_BROWSER_OTP_CLIENT="$work/browser-otp"
check_loopback_compose
compose up -d --pull never --no-build --wait --wait-timeout 180
assert_web_cpu
compose exec -T nginx nginx -t
# Use the current address only to reach the public side of the private edge.
nginx_id=$(compose ps -q nginx)
proxy=$(docker inspect --format "{{with index .NetworkSettings.Networks \"${project}_default\"}}{{.IPAddress}}{{end}}" "$nginx_id")
[[ "$proxy" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]
compose exec -T web sh -ec 'test -S /run/frontiercloud-edge/web.sock
  test "$(stat -c %a:%u:%g /run/frontiercloud-edge/web.sock)" = 660:10001:10001'
fixture_curl() {
  curl --silent --show-error --max-time 15 --noproxy '*' --resolve "$SERVER_NAME:443:$proxy" --cacert "$work/ca.pem" "$@"
}
fixture_curl --fail --retry 10 --retry-delay 1 --retry-all-errors "$base/health/ready" >/dev/null
for asset in player.js audio-continuous-stream.js player-directory-label.js lyrics.js music-metadata.js; do
  fixture_curl --fail "$base/static/js/$asset" -o "$work/$asset"
  cmp "static/js/$asset" "$work/$asset"
done
for protocol in 1.2 1.3; do
  fixture_curl --fail --tlsv1."${protocol#1.}" --tls-max "$protocol" "$base/health/ready" >/dev/null
done
for old in tls1 tls1_1; do
  timeout 10 openssl s_client -connect "$proxy:443" -servername "$SERVER_NAME" -"$old" -cipher 'ALL:@SECLEVEL=0' </dev/null > "$work/$old.log" 2>&1 || true
  grep -q 'alert protocol version' "$work/$old.log"
done
fixture_curl --http2 -D "$work/headers" -o /dev/null "$base/api/v1/media"
grep -q '^HTTP/2 200' "$work/headers"
if grep -qi 'server: nginx/' "$work/headers"; then exit 1; fi
test "$(grep -ci '^content-security-policy:' "$work/headers")" = 1
for route in /api/v1/media/music /api/v1/media/video /karaoke/; do
  fixture_curl --fail -D "$work/public-headers" -o /dev/null "$base$route"
  grep -Eq '^HTTP/[^ ]+ 303' "$work/public-headers"
  grep -Eiq '^location: /auth\?return_to=' "$work/public-headers"
  for header in content-security-policy x-content-type-options x-frame-options referrer-policy permissions-policy strict-transport-security; do
    test "$(grep -ci "^$header:" "$work/public-headers")" = 1
  done
done
# HTTPS Range checks use the current authorized object in plain_media_browser.py.
# Keep trust and name resolution private to this test. Neither /etc/hosts nor
# the user/system CA stores change outside the disposable browser.
printf '127.0.0.1 localhost\n%s %s\n' "$proxy" "$SERVER_NAME" > "$work/hosts"
browser_home="$work/browser"
mkdir -p "$browser_home/.pki/nssdb" "$browser_home/.local/share/pki"
ln -s "$browser_home/.pki/nssdb" "$browser_home/.local/share/pki/nssdb"
certutil -N -d "sql:$browser_home/.pki/nssdb" --empty-password
certutil -A -d "sql:$browser_home/.pki/nssdb" -n fixture -t 'C,,' -i "$work/ca.pem"
# Only the isolated Compose owner reads the answer to the challenge it
# requested over verified HTTPS. Never give the browser a Redis or Docker
# control channel. The application issues the session through its regular UI.
register_fixture_account() {
  local account="$base/api/v1/karaoke/account" challenge answer
  local registration
  registration=$(mktemp -d "$work/registration-XXXXXXXX")
  FC_BROWSER_USER="fixture_$(openssl rand -hex 8)"
  FC_BROWSER_PASSWORD="$(openssl rand -hex 16)Aa9!"
  fixture_curl --fail --cookie-jar "$registration/cookies" "$account/flow" |
    python3 -c 'import json,sys; print("X-Karaoke-CSRF: " + json.load(sys.stdin)["csrf"])' > "$registration/header"
  challenge=$(fixture_curl --fail --cookie "$registration/cookies" "$account/captcha?purpose=register" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["challenge"])')
  [[ "$challenge" =~ ^[0-9a-f]{32}$ ]]
  answer=$(compose exec -T redis redis-cli --raw GET "karaoke:v3:captcha:$challenge:image")
  [[ "$answer" =~ ^[0-9]{6}$ ]]
  printf '{"username":"%s","password":"%s","confirm_password":"%s","challenge":"%s","captcha":"%s"}' \
    "$FC_BROWSER_USER" "$FC_BROWSER_PASSWORD" "$FC_BROWSER_PASSWORD" "$challenge" "$answer" |
    fixture_curl --fail --cookie "$registration/cookies" --cookie-jar "$registration/cookies" \
      --header "Origin: $base" --header 'Content-Type: application/json' --header "@$registration/header" \
      --data-binary @- "$account/register" |
    python3 -c 'import json,sys; sys.exit(0 if json.load(sys.stdin).get("step") == "login" else 1)'
  if grep -q '__Host-karaoke_session' "$registration/cookies"; then
    echo 'Registration issued an unexpected session' >&2
    return 1
  fi
}
run_browser() {
  local -x FC_BROWSER_USER= FC_BROWSER_PASSWORD=
  # One fresh registration per public scenario, at most three per suite.
  if [[ "$*" != *--maintenance-only* ]]; then
    register_fixture_account
  fi
  if [[ -n "$browser_image" ]]; then
    # The Chromium process only needs the tests,
    # disposable input/output, trust store and CA certificate. No node state.
    docker run --rm --pull never --network "${project}_default" --cpus=0.75 \
      --memory=720m --memory-swap=720m --shm-size=128m --pids-limit=256 --cap-drop ALL \
      -e FC_BROWSER_USER -e FC_BROWSER_PASSWORD -e FC_BROWSER_OTP_CLIENT \
      -v "$work/browser-otp:$work/browser-otp:ro" \
      -e ADMIN_KEY -e HOME="$browser_home" -e NODE_EXTRA_CA_CERTS="$work/ca.pem" -e NO_PROXY='*' \
      -e PLAYWRIGHT_CHROMIUM_EXECUTABLE=/usr/bin/chromium \
      -v "$PWD/tests:/src/tests:ro" \
      -v "$work/plain:$work/plain:ro" -v "$work/plain-results:$work/plain-results" \
      -v "$work/ca.pem:$work/ca.pem:ro" -v "$browser_home:$browser_home" -w /src \
      "$browser_image" python3 "$@"
  else
    PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-$HOME/.cache/ms-playwright}" \
      HOME="$browser_home" NODE_EXTRA_CA_CERTS="$work/ca.pem" NO_PROXY='*' \
      unshare --mount --propagation private -- sh -ec '
        mount --bind "$1" /etc/hosts
        shift
        exec "$@"
      ' sh "$work/hosts" "$test_python" "$@"
  fi
}
ADMIN_KEY=$(compose exec -T web sh -c 'cat /run/frontiercloud-secrets/admin_key')
export ADMIN_KEY
if [[ "${FRONTIERCLOUD_TEST_STORAGE_FLEET:-}" == 1 ]]; then
  fleet_active=1
  python3 tests/isolated_storage_fleet.py up
  cp "$work/fleet-public.json" "$work/plain/"
  python3 - "$work/fleet-public.json" >> "$work/hosts" <<'PY'
import json,sys
for nodes in json.load(open(sys.argv[1])).values():
    for node in nodes:
        print(node['ip'], node['host'])
PY
  # Owner 0 is the Master. Owners 1 through 4 are the paired storage nodes.
  for i in 0 1 2 3 4; do
    mkdir "$work/plain/owner-$i"
    cp "$work/plain/plain-fixture/02-second.mp3" "$work/plain/owner-$i/track-$i.mp3"
  done
  # Only the parent controls Docker. The browser can signal fixed events.
  (
    trap - EXIT
    for action in recreate-master stop-direct start-direct stop-relay start-relay; do
      deadline=$((SECONDS + 240))
      while [[ ! -f "$work/plain-results/$action" ]]; do
        [[ ! -f "$work/plain-results/cancel" && "$SECONDS" -lt "$deadline" ]] || exit 1
        sleep 1
      done
      if [[ "$action" == recreate-master ]]; then
        old_master=$(compose ps -q web)
        compose up -d --no-build --pull never --wait --wait-timeout 90 --force-recreate --no-deps web
        test -n "$old_master" && test "$(compose ps -q web)" != "$old_master"
        test "$(compose ps -q nginx)" = "$nginx_id"
        fixture_curl --fail --retry 10 --retry-delay 1 --retry-all-errors "$base/health/ready" >/dev/null
        python3 tests/isolated_storage_fleet.py verify
      else
        python3 tests/isolated_storage_fleet.py "$action"
      fi
      touch "$work/plain-results/$action.done"
    done
  ) &
  fault_pid=$!
  run_browser tests/storage_fleet_browser.py --fixtures "$work/plain" --output "$work/plain-results"
  wait "$fault_pid"
  fault_pid=
  relay=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["relay"][1]["member_id"])' "$work/fleet-public.json")
  run_browser tests/plain_queue_browser.py --base-url "$base" --site relay --member-id "$relay" \
    --audio "$work/plain/plain-fixture/02-second.mp3" --output "$work/plain-results/relay-queue"
  run_browser tests/plain_media_browser.py --base-url "$base" --fixtures "$work/plain" --output "$work/plain-results" --require-direct
elif [[ "${FRONTIERCLOUD_TEST_ADMIN_PRIORITY:-}" == 1 ]]; then
  run_browser tests/admin_priority_browser.py --base-url "$base" --fixtures "$work/plain"
elif [[ "${FRONTIERCLOUD_TEST_AUDIO_QUEUE:-}" == 1 ]]; then
  run_browser tests/plain_queue_browser.py --base-url "$base" \
    --audio "$work/plain/plain-fixture/02-second.mp3" --output "$work/plain-results/queue"
elif [[ "${FRONTIERCLOUD_TEST_LONG_AUDIO:-}" == 1 ]]; then
  mkdir "$work/plain/long-audio"
  for i in 0 1; do
    ffmpeg -hide_banner -loglevel error -f lavfi -i "anullsrc=r=48000:cl=stereo" -t "$((900 + 7*i))" \
      -c:a libmp3lame -b:a 320k -y "$work/plain/long-audio/$i.mp3"
  done
  run_browser tests/audio_long_browser.py --base-url "$base" --fixtures "$work/plain" --output "$work/plain-results/long"
else
  run_browser tests/plain_media_browser.py --base-url "$base" --fixtures "$work/plain" --output "$work/plain-results" --layouts
  run_browser tests/browser_security_smoke.py --base-url "$base"
  run_browser tests/browser_security_smoke.py --base-url "$base" --maintenance-only
  run_browser tests/browser_ui_regression.py --base-url "$base" --fixtures "$work/plain"
fi
unset ADMIN_KEY
fixture_curl --fail "$base/api/v1/media" >/dev/null
printf '%s\n' 'PASS: private browser scenario, TLS 1.2/1.3, HTTP/2, old TLS rejected, single CSP, no version banner'
