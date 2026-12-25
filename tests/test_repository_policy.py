from __future__ import annotations

import re
import json
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
_SOURCE_TREE_AVAILABLE = all((ROOT / path).exists() for path in (
    "README.md",
    "CONTRIBUTING.md",
    "ARCHITECTURE.md",
    "Dockerfile",
    "docker-compose.yaml",
))


@unittest.skipUnless(
    _SOURCE_TREE_AVAILABLE,
    "repository-policy contracts require the full source tree",
)
class RepositoryPolicyRegressionTests(unittest.TestCase):
    def test_compose_profiles_use_separate_plain_data_roots(self):
        for name, directory in [('docker-compose.yaml', './plain-data'),
                                ('docker-compose.storage.yaml', './plain-storage-data')]:
            source = (ROOT / name).read_text(encoding='utf-8')
            self.assertIn('${DATA_DIRECTORY:-' + directory + '}:/app/data:z', source)
            self.assertNotIn('docker.sock', source)
            self.assertNotIn('privileged: true', source)
            self.assertNotIn('replicas:', source)

    def test_upload_requires_an_explicit_writable_owner(self):
        script = (ROOT / 'static/js/admin-upload-integrity.js').read_text(encoding='utf-8')
        self.assertIn("empty.value = ''", script)
        self.assertIn("!destination?.writable", script)
        self.assertIn("storage_member_id: destination.member_id", script)
        self.assertIn("ticket.member_id !== destination.member_id", script)

    def test_media_mutation_fence_requires_single_web_process(self):
        dockerfile = (ROOT / "Dockerfile").read_text(encoding="utf-8")
        compose = (ROOT / "docker-compose.yaml").read_text(encoding="utf-8")
        combined = dockerfile + "\n" + compose

        self.assertIn('ENTRYPOINT ["/app/frontiercloud"]', dockerfile)
        self.assertIn('CMD ["serve"]', dockerfile)
        self.assertFalse((ROOT / "Dockerfile.python").exists())
        self.assertFalse((ROOT / "docker-compose.python.yaml").exists())
        self.assertNotRegex(combined, re.compile(r"--workers(?:=|\s)", re.I))
        self.assertNotRegex(combined, re.compile(r"\bWEB_CONCURRENCY\b", re.I))
        self.assertNotRegex(combined, re.compile(r"\bgunicorn\b", re.I))
        self.assertNotRegex(combined, r"(?i)replicas:\s*[2-9]")

    def test_python_is_not_a_deployment_profile(self):
        for name in ("app", "main.py", "migrations/__init__.py"):
            self.assertFalse((ROOT / name).exists(), name)
        tooling = (ROOT / "pyproject.toml").read_text(encoding="utf-8")
        self.assertIn('include = ["scripts*", "tests*"]', tooling)
        self.assertIn("dependencies = []", tooling)
        for folder in ("scripts", "tests"):
            self.assertTrue(any((ROOT / folder).glob("*.py")))

    def test_language_neutral_routes_preserve_wire_contract_without_application_references(self):
        routes = json.loads((ROOT / "protocol/v2/http-routes.json").read_text(encoding="utf-8"))
        identities = set()
        for route in routes:
            self.assertNotIn("handler", route)
            self.assertTrue(route["path"].startswith("/"))
            for method in route["methods"]:
                identity = (method, route["path"])
                self.assertNotIn(identity, identities)
                identities.add(identity)
        self.assertIn(("GET", "/health/ready"), identities)
        self.assertIn(("POST", "/internal/v1/pair"), identities)
        self.assertIn(("GET", "/api/v1/media/stream"), identities)


if __name__ == "__main__":
    unittest.main()
