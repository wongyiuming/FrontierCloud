#!/usr/bin/env bash
# Sourced by the two disposable business Compose acceptance drivers.
# Use FRONTIERCLOUD_TEST_LOCAL_IMAGES=1 to reuse exact, locally built images.
prepare_loopback_images() {
  local component image labels
  export FRONTIERCLOUD_TEST_WORK="$work" WEBRTC_STUN_PORT=3478 PUBLIC_BIND_ADDRESS=0.0.0.0
  export MASTER_PUBLIC_IPV6=false MASTER_PUBLIC_IPV6_BIND_ADDRESS= ADMIN_ORIGIN=
  unset COMPOSE_PROFILES
  mkdir -m 755 "$work/monitor"
  case "${FRONTIERCLOUD_TEST_LOCAL_IMAGES:-0}" in
    0) bash scripts/build-fixture-images.sh "$revision"
       docker compose --project-directory "$work" --env-file /dev/null -f "$PWD/docker-compose.yaml" \
         pull --policy missing redis stun ;;
    1) ;;
    *) echo 'FRONTIERCLOUD_TEST_LOCAL_IMAGES must be 0 or 1' >&2; return 1 ;;
  esac
  for component in web nginx; do
    image="frontiercloud-plain-test-$component:$revision"
    labels=$(docker image inspect --format '{{index .Config.Labels "frontiercloud.component"}} {{index .Config.Labels "frontiercloud.runtime"}} {{index .Config.Labels "frontiercloud.revision"}}' "$image")
    [[ "$labels" == "$component go $revision" ]] || { echo "Unexpected fixture image identity: $image" >&2; return 1; }
  done
}

check_loopback_compose() {
  compose config --format json | python3 -c '
import json, pathlib, sys
doc = json.load(sys.stdin)
root = pathlib.Path(sys.argv[1]).resolve(strict=True)
if doc["name"] != sys.argv[2] or str(root.parent) not in ("/tmp", "/var/tmp"):
    raise SystemExit("Expected a disposable project")
if any(not n.get("internal") or n.get("external") for n in doc["networks"].values()):
    raise SystemExit("Fixture networks must remain private")
services = doc["services"]
for name, service in services.items():
    if (service.get("network_mode") not in (None, "none") or service.get("ports")
            or service.get("privileged") or "NET_ADMIN" in service.get("cap_add", [])):
        raise SystemExit("Unsafe fixture network or privileges: " + name)
    for mount in service.get("volumes", []):
        if mount["type"] == "bind" and not pathlib.Path(mount["source"]).resolve().is_relative_to(root):
            raise SystemExit("Fixture bind outside temporary directory: " + name)
if services["web"]["environment"]["WEBRTC_STUN_PORT"] != "3478":
    raise SystemExit("Fixture STUN must stay inside its container")
if services["host-port-monitor"]["network_mode"] != "none":
    raise SystemExit("Status simulator must run with network disabled")
socket_volume = [(name, v.get("read_only", False)) for name, svc in services.items()
                 for v in svc.get("volumes", []) if v.get("source") == "web_edge"]
if sorted(socket_volume) != [("nginx", True), ("web", False)]:
    raise SystemExit("The socket volume must be private to Web and Nginx")
if services["web"]["environment"].get("PUBLIC_INGRESS_TRUSTED_PROXY_NETWORKS"):
    raise SystemExit("The built-in edge must work without a trusted IP override")
' "$work" "$project"
}
