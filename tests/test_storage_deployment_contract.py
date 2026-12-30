"""Lightweight architecture guards; real Compose/network proof is external."""
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class StorageDeploymentContract(unittest.TestCase):
    def test_log_rotation_is_explicit_for_every_service(self):
        for filename in ("docker-compose.yaml", "docker-compose.storage.yaml"):
            text = (ROOT / filename).read_text(encoding="utf-8")
            services = re.split(r"^\S", text.split("\nservices:\n", 1)[1], maxsplit=1, flags=re.M)[0]
            sections = re.split(r"^  ([a-z0-9-]+):\n", services, flags=re.M)
            self.assertIn("host-port-monitor", sections)
            for name, block in zip(sections[1::2], sections[2::2]):
                with self.subTest(filename=filename, service=name):
                    self.assertRegex(block, r"(?m)^    logging:")

    @unittest.skipUnless(os.environ.get("FRONTIERCLOUD_TEST_COMPOSE_LOGGING") == "1",
                         "real Compose parser runs on the development host")
    def test_rendered_log_rotation(self):
        with tempfile.TemporaryDirectory() as work:
            for profile in ("site", "direct", "relay"):
                site = profile == "site"
                filename = "docker-compose.yaml" if site else "docker-compose.storage.yaml"
                (Path(work) / filename).write_bytes((ROOT / filename).read_bytes())
                host = "site.example.org" if site else "storage.example.org"
                env = dict(os.environ, SERVER_NAME=host, TLS_ENABLED="true")
                if not site:
                    env.update(STORAGE_TRANSPORT=profile, STORAGE_PORT="443" if profile == "direct" else "8443",
                               STORAGE_ENDPOINT="https://" + host + ("" if profile == "direct" else ":8443"))
                output = subprocess.check_output(
                    ["docker", "compose", "-p", "fc-log-check", "-f", filename, "config", "--format", "json"],
                    cwd=work, env=env, timeout=20)
                services = json.loads(output)["services"]
                self.assertIn("host-port-monitor", services)
                self.assertIn("web", services)
                monitor = services["host-port-monitor"]
                web = services["web"]
                self.assertEqual(web["depends_on"]["host-port-monitor"]["condition"], "service_started")
                self.assertEqual(web["environment"]["HOST_SECURITY_STATUS_FILE"],
                                 "/run/frontiercloud-host-security/status.json")
                self.assertEqual(monitor["healthcheck"]["test"], [
                    "CMD", "/app/frontiercloud-host-security", "healthcheck" if site else "capture-healthcheck"])
                for name, config in services.items():
                    with self.subTest(profile=profile, service=name):
                        size, count = ("10m", "3") if site or name == "web" else ("5m", "2")
                        self.assertEqual(config.get("logging"), {
                            "driver": "json-file",
                            "options": {"max-file": count, "max-size": size},
                        })

    def test_builtin_http_edge_is_private_and_initialized_by_either_image(self):
        root = '/run/frontiercloud-edge'
        for name in ('Dockerfile', 'Dockerfile.gin', 'nginx/Dockerfile'):
            with self.subTest(dockerfile=name):
                self.assertIn('install -d -m 0750 -o 10001 -g 10001 ' + root,
                              (ROOT / name).read_text(encoding='utf-8'))
        compose = (ROOT / 'docker-compose.yaml').read_text(encoding='utf-8')
        self.assertIn('HTTP_ADDR: unix:' + root + '/web.sock', compose)
        self.assertEqual(compose.count('web_edge:' + root), 2)
        self.assertIn('web_edge:' + root + ':ro', compose.split('  nginx:', 1)[1])
        self.assertNotIn(root, (ROOT / 'docker-compose.storage.yaml').read_text(encoding='utf-8'))
        nginx = (ROOT / 'nginx/nginx.conf').read_text(encoding='utf-8')
        self.assertIn('server unix:' + root + '/web.sock;', nginx)
        self.assertNotIn('server web:8000', nginx)

    def test_local_web_images_declare_the_same_tls_topology(self):
        for name in ("Dockerfile.gin", "Dockerfile", "nginx/Dockerfile"):
            with self.subTest(dockerfile=name):
                source = (ROOT / name).read_text(encoding="utf-8")
                self.assertIn('frontiercloud.automatic-tls="1"', source)

    def test_certificate_services_are_compose_only_with_persistent_socket_volume(self):
        text = (ROOT / "docker-compose.storage.yaml").read_text(encoding="utf-8")
        for value in ("certificate-init:", "certificate-agent:", "command: [init-certificate]",
                      "cpus: 0.20", "mem_limit: 128m", "memswap_limit: 128m",
                      "cap_drop: [ALL]", "read_only: true", 'tmpfs: ["/tmp:size=16m,mode=1777"]',
                      "certificate_runtime:/run/frontiercloud-certificate:ro",
                      "certificate_published:/run/frontiercloud-tls:ro"):
            self.assertIn(value, text)
        controller = text.split("  certificate-agent:", 1)[1].split("  web:", 1)[0]
        self.assertNotIn('profiles:', text)
        for forbidden in ("systemctl", "sysusers", "docker.sock", "privileged:", "pid: host", "ports:", "/etc/systemd", "/usr/local/libexec"):
            self.assertNotIn(forbidden, controller)
        self.assertIn("network_mode: host", controller)
        self.assertIn("cap_add: [NET_BIND_SERVICE]", controller)
        code = (ROOT / "cmd/frontiercloud/certificate.go").read_text(encoding="utf-8")
        self.assertIn("requireCertificateVolumes()", code)
        self.assertNotIn('"os/exec"', code)

    def test_native_http_fixture_uses_the_current_runtime_initializers(self):
        text = (ROOT / "tests/test_gin_http.py").read_text(encoding="utf-8")
        self.assertIn('for command in ("init-secrets", "init-media"):', text)
        self.assertNotIn('"migrate"', text)

    def test_monitor_health_and_receiver_are_enabled_on_both_roles(self):
        for name in ("docker-compose.yaml", "docker-compose.storage.yaml"):
            with self.subTest(name=name):
                text = (ROOT / name).read_text(encoding="utf-8")
                monitor = text.split("  host-port-monitor:", 1)[1].split("  secrets-init:", 1)[0]
                self.assertNotIn("profiles:", monitor)
                check = "healthcheck" if name == "docker-compose.yaml" else "capture-healthcheck"
                self.assertIn(f"test: [CMD, /app/frontiercloud-host-security, {check}]", monitor)
                web = text.split("\n  web:", 1)[1]
                self.assertIn("host-port-monitor: {condition: service_started}", web)
                self.assertIn("HOST_SECURITY_STATUS_FILE: /run/frontiercloud-host-security/status.json", web)
                self.assertIn("host_port_status:/run/frontiercloud-host-security:ro", web)

    def test_appliance_limits_resident_services_and_isolates_host_monitor(self):
        text = (ROOT / "docker-compose.storage.yaml").read_text(encoding="utf-8")
        services = text.split("\nservices:\n", 1)[1].split("\nvolumes:\n", 1)[0]
        self.assertEqual(re.findall(r"^  ([a-z-]+):$", services, re.M),
                         ["host-port-monitor", "secrets-init", "media-init", "certificate-init", "certificate-agent", "web"])
        self.assertEqual(services.count('restart: "no"'), 3)
        self.assertEqual(services.count("restart: unless-stopped"), 3)
        monitor = services.split("  host-port-monitor:", 1)[1].split("  secrets-init:", 1)[0]
        for required in ("entrypoint: [/app/frontiercloud-host-security]", "command: [watch]",
                         "cap_drop: [ALL]", "cap_add: [NET_ADMIN]", "read_only: true",
                         "network_mode: host", "no-new-privileges:true"):
            self.assertIn(required, monitor)
        for forbidden in ("env_file:", "<<:", "privileged:", "pid: host", "/app/data", "secrets:"):
            self.assertNotIn(forbidden, monitor)
        web = services.split("  web:", 1)[1]
        self.assertIn("host_port_status:/run/frontiercloud-host-security:ro", web)
        self.assertNotIn("NET_ADMIN", web)
        for forbidden in ("docker.sock", "mysql:", "redis:", "nginx:", "coturn"):
            self.assertNotIn(forbidden, services)

    def test_storage_uses_explicit_network_profile_sqlite_and_no_proxy_acceleration(self):
        text = (ROOT / "docker-compose.storage.yaml").read_text(encoding="utf-8")
        for required in ("DEPLOYMENT_MODE: only_stroge", 'DB_TYPE: ${DB_TYPE:-sqlite}', 'TLS_ENABLED: ${TLS_ENABLED:-true}',
                         'NGINX_MEDIA_ACCEL: "false"', 'HTTP_ADDR: :${STORAGE_PORT:-443}',
                         'STORAGE_TRANSPORT: ${STORAGE_TRANSPORT:-direct}'):
            self.assertIn(required, text)
        for retired in ("STORAGE_TLS_CERT:", "STORAGE_TLS_KEY:", "SSL_CERT_PATH:", "SSL_KEY_PATH:"):
            self.assertNotIn(retired, text)
        config = (ROOT / "internal/config/config.go").read_text(encoding="utf-8")
        self.assertIn('value.StorageTransport == "direct" && value.StoragePort != 443', config)
        self.assertIn('"relay"', config)

    def test_both_profiles_build_the_same_native_web_image_from_source(self):
        for name in ('docker-compose.yaml', 'docker-compose.storage.yaml'):
            compose = (ROOT / name).read_text(encoding='utf-8')
            self.assertIn('image: &web-image ${FRONTIERCLOUD_WEB_IMAGE:-frontiercloud-plain-web:local}', compose)
            self.assertIn('pull_policy: never', compose)
            self.assertIn('dockerfile: Dockerfile', compose)
        business = (ROOT / 'docker-compose.yaml').read_text(encoding='utf-8')
        self.assertIn('dockerfile: nginx/Dockerfile', business)
        self.assertIn('image: ${FRONTIERCLOUD_NGINX_IMAGE:-frontiercloud-plain-nginx:local}', business)

    def test_storage_has_no_business_route_registration(self):
        text = (ROOT / "cmd/frontiercloud/storage.go").read_text(encoding="utf-8")
        for forbidden in ("RegisterAdmin(", "RegisterPublic(", "RegisterSiteAdmin("):
            self.assertNotIn(forbidden, text)
        self.assertIn("MinVersion: tls.VersionTLS12", text)
        self.assertNotIn("InsecureSkipVerify:", text)


if __name__ == "__main__":
    unittest.main()
