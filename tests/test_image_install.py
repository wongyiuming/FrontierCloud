"""Run the documented installer against a local Docker CLI fixture."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
REV = "a" * 40
DIGEST = "sha256:" + "b" * 64

# Simulate the CLI without a daemon, network or operator credentials.
DOCKER = r'''
log="$PWD/docker.log"
docker() {
  echo "$*" >>"$log"
  case "$*" in
    "compose version"|"compose config -q"|"compose ps -a"|"compose pull redis stun") ;;
    "compose config --services") echo host-port-monitor ;;
    "compose up -d --pull never --no-build --wait") ;;
    "ps -aq --filter "*) echo "${containers_found:-}" ;;
    "volume ls -q --filter "*) echo "${volumes_found:-}" ;;
    "pull ghcr.io/"*) ;;
    "image inspect -f "*RepoDigests*)
      echo "unrelated.example.org/web@$digest"
      echo "${5%:*}@$digest" ;;
    "image inspect -f "*frontiercloud.revision*"-web@$digest") echo "$commit" ;;
    "image inspect -f "*frontiercloud.revision*"-nginx@$digest") echo "${edge_commit:-$commit}" ;;
    "create --pull never "*"-web@$digest") echo fixture ;;
    "cp fixture:/app/deploy/${3:-} ${3:-}") cp "../$3" "$3" ;;
    "rm fixture") ;;
    *) echo "Unexpected Docker command: $*" >&2; return 2 ;;
  esac
}
'''


class ImageInstallTests(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.base = Path(work.name)
        for name in ("docker-compose.yaml", "docker-compose.storage.yaml"):
            (self.base / name).write_bytes((ROOT / name).read_bytes())
        readme = (ROOT / "README.md").read_text(encoding="utf-8")
        block = readme.split("## Online installation", 1)[1].split("```bash\n", 1)[1].split("```", 1)[0]
        self.script = DOCKER + block.replace(" </dev/tty", "")

    def run_install(self, role="", tag="", **env):
        return subprocess.run(
            ["bash", "-c", self.script], cwd=self.base,
            env={"PATH": os.environ["PATH"], "commit": REV, "digest": DIGEST, **env},
            input=f"{role}\nnode.example.org\n{tag}\n".encode(), capture_output=True, timeout=10)

    def test_image_contains_both_current_templates(self):
        for name in ("Dockerfile", "Dockerfile.gin"):
            final_stage = (ROOT / name).read_text(encoding="utf-8").rsplit("\nFROM ", 1)[1]
            self.assertIn("COPY docker-compose.yaml docker-compose.storage.yaml /app/deploy/", final_stage)

    def test_prebuilt_site_and_storage(self):
        for role, tag in (("", ""), ("direct", "pre-release"), ("relay", REV)):
            with self.subTest(role=role):
                result = self.run_install(role, tag)
                self.assertEqual(result.returncode, 0, result.stderr)
                directory = self.base / ("frontiercloud-plain-" + (role or "site"))
                values = dict(line.split("=", 1) for line in (directory / ".env").read_text().splitlines())
                log = (self.base / "docker.log").read_text()
                (self.base / "docker.log").unlink()
                self.assertIn("-web:" + ("sha-" + REV if role == "relay" else tag or "main"), log)
                self.assertIn("compose up -d --pull never --no-build --wait", log)
                self.assertIn("rm fixture", log)
                self.assertEqual(values["FRONTIERCLOUD_REVISION"], REV)
                self.assertTrue(values["FRONTIERCLOUD_WEB_IMAGE"].endswith("-web@" + DIGEST))
                if role:
                    self.assertEqual(values["STORAGE_TRANSPORT"], role)
                    port = ":8443" if role == "relay" else ""
                    self.assertEqual(values["STORAGE_ENDPOINT"], "https://node.example.org" + port)
                    self.assertNotIn("nginx", log)
                    self.assertNotIn("compose pull", log)
                else:
                    self.assertIn("-nginx:sha-" + REV, log)
                    self.assertTrue(values["FRONTIERCLOUD_NGINX_IMAGE"].endswith("-nginx@" + DIGEST))
                    self.assertIn("compose pull redis stun", log)
                filename = "docker-compose.storage.yaml" if role else "docker-compose.yaml"
                self.assertEqual((directory / filename).read_bytes(), (ROOT / filename).read_bytes())

    @unittest.skipUnless(os.environ.get("FRONTIERCLOUD_TEST_IMAGE_INSTALL") == "1",
                         "real Compose parser runs on the development host")
    def test_compose_uses_exact_refs_without_a_source_checkout(self):
        for role in ("site", "direct", "relay"):
            with self.subTest(role=role):
                result = self.run_install(role, REV)
                self.assertEqual(result.returncode, 0, result.stderr)
                directory = self.base / ("frontiercloud-plain-" + role)
                values = dict(line.split("=", 1) for line in (directory / ".env").read_text().splitlines())
                model = json.loads(subprocess.check_output(
                    ["docker", "compose", "config", "--format", "json"], cwd=directory, timeout=20))
                services = model["services"]
                self.assertEqual("nginx" in services, role == "site")
                for name in ("host-port-monitor", "secrets-init", "media-init", "certificate-init",
                             "certificate-agent", "web", *(["nginx"] if role == "site" else [])):
                    key = "FRONTIERCLOUD_NGINX_IMAGE" if name == "nginx" else "FRONTIERCLOUD_WEB_IMAGE"
                    self.assertEqual(services[name]["image"], values[key])
                    self.assertEqual(services[name]["pull_policy"], "never")

    def test_wrong_revision_invalid_digest_or_occupied_project_never_start(self):
        for error, options in (("Web revision mismatch", {"tag": "sha-" + "c" * 40}),
                               ("Nginx revision mismatch", {"edge_commit": "d" * 40}),
                               ("Missing digest", {"digest": "invalid"}),
                               ("Existing containers", {"volumes_found": "old_secrets"}),
                               ("Existing containers", {"containers_found": "old"}),
                               ("Unset DATA_DIRECTORY", {"DATA_DIRECTORY": "./existing"})):
            with self.subTest(options=options):
                result = self.run_install(**options)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(error.encode(), result.stderr)
                self.assertFalse((self.base / "frontiercloud-plain-site").exists())
                self.assertNotIn("compose up", (self.base / "docker.log").read_text())

    def test_existing_directory_is_untouched(self):
        path = self.base / "frontiercloud-plain-site"
        path.mkdir()
        (path / ".env").write_text("existing")
        result = self.run_install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"Directory exists", result.stderr)
        self.assertEqual((path / ".env").read_text(), "existing")
        self.assertNotIn("pull", (self.base / "docker.log").read_text())
