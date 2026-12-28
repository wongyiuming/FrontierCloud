"""Source contracts for offline development builds without invoking Docker."""

from __future__ import annotations

import hashlib
import re
import tempfile
import unittest
from pathlib import Path

from scripts.offline_recipes import dependency_recipes, offline_recipes

ROOT = Path(__file__).resolve().parents[1]


class OfflineRecipes(unittest.TestCase):
    def setUp(self):
        self.deps = dependency_recipes(ROOT)
        self.images = {key: f"fixture-{key}:test" for key in self.deps}
        self.builds = offline_recipes(ROOT, self.images)
        self.web = (ROOT / "Dockerfile.gin").read_text(encoding="utf-8")
        self.edge = (ROOT / "nginx/Dockerfile").read_text(encoding="utf-8")

    def test_preparation_only_fetches_dependencies(self):
        self.assertEqual(set(self.deps), {"go", "rust", "web-runtime", "nginx-build", "nginx-runtime"})
        prep = "\n".join(self.deps.values())
        self.assertEqual(re.findall(r"^(?:COPY|ADD) .*", prep, re.M), ["COPY go.mod go.sum ./"])
        self.assertNotRegex(prep, r"go (?:test|build)|frontiercloud|make -j|patch --")
        self.assertIn("go mod download && go mod verify", self.deps["go"])
        self.assertIn("apt-get install -y --no-install-recommends ca-certificates iptables",
                      self.deps["web-runtime"])
        builder = self.deps["nginx-build"]
        self.assertIn("RUN apk add --no-cache", builder)
        self.assertIn("WORKDIR /build\nRUN curl -fsSL ", builder)
        self.assertEqual(self.deps["nginx-runtime"], builder.splitlines()[0] + "\n")

    def test_offline_stages_only_use_prepared_images(self):
        self.assertEqual(set(self.builds), {"web", "nginx"})
        for name, stages in {"web": ("rust", "go", "web-runtime"),
                             "nginx": ("rust", "go", "nginx-build", "nginx-runtime")}.items():
            recipe = self.builds[name]
            self.assertEqual(re.findall(r"^FROM (\S+)", recipe, re.M), [self.images[s] for s in stages])
            self.assertIn("ENV GOPROXY=off GOTOOLCHAIN=local\nRUN go mod verify", recipe)
            self.assertNotRegex(recipe, r"go mod download|apt-get|apk add|curl |https?://")
            self.assertIn("ARG REVISION", recipe)
            self.assertNotIn("rustup target add", recipe)
            self.assertIn("RUN sh /scene/build.sh /out", recipe)
            self.assertIn("LABEL frontiercloud.revision=$REVISION", recipe)

    def test_go_tests_builds_and_runtime_are_preserved(self):
        web = self.builds["web"]
        builds = self.web[self.web.index("COPY cmd "):self.web.index("FROM debian:")]
        self.assertIn("COPY Dockerfile Dockerfile.gin ./", builds)
        self.assertIn("go test -p=1 ./...", builds)
        self.assertIn("-o /out/frontiercloud ./cmd/frontiercloud", builds)
        self.assertIn("-o /out/frontiercloud-host-security", builds)
        self.assertIn(builds, web)
        self.assertTrue(web.endswith("RUN " + self.web[self.web.index("groupadd "):]))

    def test_nginx_checks_archive_source_and_patch_before_compiling(self):
        edge = self.builds["nginx"]
        self.assertIn(self.edge[self.edge.index("COPY cmd/"):self.edge.index("FROM nginx:")], edge)
        checksum = re.search(r'echo "[a-f0-9]{64}  nginx\.tar\.gz" \| sha256sum -c -', self.edge)[0]
        self.assertIn(checksum, self.deps["nginx-build"])
        build = self.edge[self.edge.index(checksum):self.edge.rindex("FROM nginx:")]
        patch = (ROOT / "nginx/patches/0001-verified-ip-san.patch").read_bytes()
        self.assertIn(hashlib.sha256(patch).hexdigest() + "  /build/verified-ip-san.patch", build)
        self.assertIn("src/event/ngx_event_openssl.c", build)
        self.assertIn("patch --batch --forward --fuzz=0", build)
        self.assertIn("make -j2", build)
        self.assertIn("RUN " + build, edge)
        self.assertTrue(edge.endswith(self.edge[self.edge.index("ARG REVISION"):]))
        self.assertIn("objs/nginx /usr/sbin/nginx", edge)

    def test_missing_or_multiline_image_is_rejected(self):
        for tag in ("", "base:tag\nRUN false", "base:tag AS other"):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                offline_recipes(ROOT, {**self.images, "nginx-build": tag})

    def test_changed_inputs_cannot_silently_keep_an_old_recipe(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "nginx").mkdir()
            (root / "nginx/Dockerfile").write_text(self.edge, encoding="utf-8")
            new_web = self.web.replace("ca-certificates iptables", "ca-certificates iptables extra")
            (root / "Dockerfile").write_text(self.web, encoding="utf-8")
            (root / "Dockerfile.gin").write_text(new_web, encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "differ"):
                dependency_recipes(root)
            (root / "Dockerfile").write_text(new_web, encoding="utf-8")
            self.assertIn("iptables extra", dependency_recipes(root)["web-runtime"])
            (root / "nginx/Dockerfile").write_text(self.edge.replace("RUN apk add", "RUN custom"),
                                                 encoding="utf-8")
            with self.assertRaises(ValueError):
                offline_recipes(root, self.images)
