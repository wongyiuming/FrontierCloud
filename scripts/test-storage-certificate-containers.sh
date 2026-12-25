#!/usr/bin/env bash
# Development-host only: real Compose volumes, recreation, TLS and temporary 80.
set -euo pipefail
cd "$(dirname "$0")/.."
test "$(id -u)" = 0
revision="${FRONTIERCLOUD_REVISION:-local}"
test "$(awk '/MemAvailable:/ {print $2}' /proc/meminfo)" -ge 3145728
test "$(df -Pk /tmp | awk 'NR==2 {print $4}')" -ge 262144
identity=fc-certificate-$(cat /proc/sys/kernel/random/uuid)
work=$(mktemp -d /tmp/fc-certificate-XXXXXXXX)
driver=frontiercloud-certificate-driver-test:$identity
cleanup() {
  docker rm -f "$identity-compiler" >/dev/null 2>&1 || true
  if [[ -e "$work/resources.json" ]]; then
    python3 tests/storage_certificate_containers.py cleanup "$work"
  fi
  if docker image inspect "$driver" >/dev/null 2>&1; then
    docker image rm "$driver" >/dev/null
  fi
  # Emit non-secret evidence before removing fixtures, including failed runs.
  python3 - "$work" <<'PY'
import json, pathlib, sys
work = pathlib.Path(sys.argv[1])
for name in ("domain-resources.json", "ip-resources.json", "resources.json", "ip-delivery-evidence.json"):
    path = work / name
    if path.is_file():
        print(json.dumps({"certificate_acceptance_record": name, "evidence": json.loads(path.read_text())}, sort_keys=True))
PY
  case "$work" in /tmp/fc-certificate-????????)
    test "$(readlink -f "$work")" = "$work"
    rm -rf -- "$work" ;;
  *) return 1;; esac
}
trap cleanup EXIT
bash scripts/build-fixture-images.sh "$revision" "$driver"
docker compose --project-directory "$work" --env-file /dev/null -f "$PWD/docker-compose.yaml" pull --policy missing redis stun
docker run --rm --name "$identity-compiler" --cpus=1 --memory=1g --memory-swap=1g -e GOMAXPROCS=1 -e GOMEMLIMIT=600MiB -e CGO_ENABLED=0 -v "$work:/out" "$driver" /usr/local/go/bin/go test -c -p=1 -o /out/certificate.test ./internal/certmanager
chmod 755 "$work/certificate.test"
python3 tests/storage_certificate_containers.py run "$work" "$identity" "$revision"
cp "$work/resources.json" "$work/domain-resources.json"
python3 tests/storage_certificate_containers.py run-ip "$work" "$identity" "$revision"
cp "$work/resources.json" "$work/ip-resources.json"
