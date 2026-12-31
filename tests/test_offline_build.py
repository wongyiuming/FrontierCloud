"""Build local source kits without Git or a Docker daemon."""
from __future__ import annotations

import json
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

from scripts import offline_build as offline

ROOT = Path(__file__).resolve().parents[1]


class OfflineKitTests(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.repo = Path(work.name) / "repo"
        self.kit = Path(work.name) / "kit"
        self.repo.mkdir()
        self.files = {name: (ROOT / name).read_bytes() for name in (
            "Dockerfile", "Dockerfile.gin", "nginx/Dockerfile", ".dockerignore", "go.mod", "go.sum",
            "docker-compose.yaml", "docker-compose.storage.yaml", ".env.example", ".env.storage.example",
            *("scripts/" + driver for driver in offline.DRIVERS))}
        self.files.update({"cmd/main.go": b"package main\n", "internal/service.go": b"package service\n",
                           "migrations/schema.go": b"package migrations\n", "protocol/contract.json": b"{}",
                           "festival/src/main.rs": b"fn main() {}",
                           "festival/Cargo.lock": b"version = 3",
                           "static/index.html": b"current working tree\n"})
        excluded = {name: b"private fixture" for name in (
            ".env", ".git/config", "plain-data/key", "plain-storage-data/session", "scripts/unrelated.py",
            "festival/target/cache.js", "static/festival/portal.js", "static/.env", "static/sound.mp3", "nginx/cert.pem", "internal/server.key",
            "internal/patient.txt", "internal/backup.gz")}
        for name, data in {**self.files, **excluded}.items():
            path = self.repo / name
            path.parent.mkdir(exist_ok=True, parents=True)
            path.write_bytes(data)

        self.built, self.tagged, self.saved, self.plans = {}, {}, [], []
        self.pulled = []
        commands = patch.object(subprocess, "run", self.capture)
        commands.start()
        self.addCleanup(commands.stop)
        silent = patch("builtins.print")
        silent.start()
        self.addCleanup(silent.stop)
        offline.prepare(self.repo, self.kit)
        self.revision = offline.sha256(self.kit / "source.tar")

    def capture(self, command, **options):
        self.assertEqual(command[0], "docker")
        output = b""
        if command[1] == "build":
            context = Path(command[-1])
            self.assertEqual({p.name for p in context.iterdir()}, {"go.mod", "go.sum"})
            for path in context.iterdir():
                self.assertEqual(path.read_bytes(), self.files[path.name])
            self.built[command[command.index("-t") + 1]] = options["input"]
        elif command[1] == "compose" and "config" in command:
            path = Path(command[command.index("-f") + 1])
            self.assertEqual(path.read_bytes(), self.files["docker-compose.yaml"])
            self.assertEqual(options["cwd"], path.parent)
            output = json.dumps({"services": {"redis": {"image": "fixture-redis:1"},
                                              "stun": {"image": "fixture-stun:2"}}}).encode()
        elif command[1] == "pull":
            self.pulled.append(command[-1])
        elif command[1] == "tag":
            self.tagged[command[-1]] = command[-2]
        elif command[1:3] == ["image", "save"]:
            index = command.index("-o") + 1
            with tarfile.open(command[index], "w"):
                pass
            self.saved = command[index + 1:]
        elif command[1:3] in (["image", "load"], ["image", "inspect"]):
            pass
        elif command[1] == "compose" and "build" in command:
            spec = json.loads(Path(command[command.index("-f") + 1]).read_bytes())
            service = spec["services"][command[-1]]
            self.assertEqual(service["pull_policy"], "never")
            plan = service["build"]
            self.assertFalse(plan["pull"])
            self.assertEqual(plan["network"], "none")
            self.assertEqual(plan["args"]["REVISION"], self.revision)
            source = Path(options["cwd"])
            self.assertFalse((source / ".env").exists())
            recipe = (source / plan["dockerfile"]).read_text(encoding="utf-8")
            self.assertIn("ENV GOPROXY=off GOTOOLCHAIN=local", recipe)
            self.assertNotRegex(recipe, r"go mod download|curl |apt-get|apk add")
            self.plans.append(service["image"])
        else:
            self.fail(f"Unexpected process {command}")
        return subprocess.CompletedProcess(command, 0, stdout=output)

    def test_only_native_sources_and_dependency_images_are_packaged(self):
        with tarfile.open(self.kit / "source.tar") as snapshot:
            self.assertEqual({f.name: snapshot.extractfile(f).read() for f in snapshot}, self.files)
        dependencies = offline.dependency_recipes(ROOT)
        tags = offline.input_tags(self.revision)
        self.assertEqual(self.built, {tags[k]: v for k, v in dependencies.items()})
        self.assertEqual(self.tagged, {tags["redis"]: "fixture-redis:1", tags["stun"]: "fixture-stun:2"})
        self.assertCountEqual(self.saved, [*self.built, *self.tagged])
        for name in offline.DRIVERS:
            self.assertEqual((self.kit / "scripts" / name).read_bytes(), self.files["scripts/" + name])

    def test_shipping_source_includes_compiled_contract_and_embedded_inputs(self):
        archive = self.repo.parent / "shipping.tar"
        offline.write_source(ROOT, archive)
        with tarfile.open(archive) as snapshot:
            names = set(snapshot.getnames())
        for folder in ("cmd", "protocol", "internal", "migrations"):
            for source in (ROOT / folder).rglob("*.go"):
                relative = source.relative_to(ROOT)
                if not any(part.startswith(".") for part in relative.parts):
                    self.assertIn(relative.as_posix(), names)
        self.assertFalse({"protocol/v2/openapi.json", "migrations/sqlite/0019-schema.json",
                          "internal/search/data/pinyin.json.gz"} - names)

    def test_repeatable_source_archive_tracks_real_changes(self):
        archive = self.repo.parent / "again.tar"
        offline.write_source(self.repo, archive)
        self.assertEqual(offline.sha256(archive), self.revision)
        (self.repo / "static/index.html").write_bytes(b"new HTML")
        archive = self.repo.parent / "changed.tar"
        offline.write_source(self.repo, archive)
        self.assertNotEqual(offline.sha256(archive), self.revision)

    def test_directory_cannot_replace_an_allowlisted_file(self):
        path = self.repo / "scripts/offline_recipes.py"
        path.unlink()
        path.mkdir()
        (path / "operator-secret.txt").write_bytes(b"private")
        with self.assertRaisesRegex(ValueError, "single source file"):
            offline.write_source(self.repo, self.repo.parent / "invalid.tar")

    def test_verify_both_archives_before_loading_images(self):
        self.assertEqual(offline.verify_kit(self.kit), self.revision)
        for name in ("source", "inputs"):
            path = self.kit / (name + ".tar")
            original = path.read_bytes()
            path.write_bytes(original + b"changed")
            with self.subTest(name=name), self.assertRaises(ValueError):
                offline.build(self.kit, self.repo.parent / "out")
            path.write_bytes(original)
        with self.assertRaises(ValueError):
            offline.verify_kit(self.kit, "0" * 64)
        self.assertEqual(self.plans, [])

    def test_reject_replaced_driver_even_when_archives_match(self):
        for name in offline.DRIVERS:
            path = self.kit / "scripts" / name
            original = path.read_bytes()
            path.write_bytes(original + b"\n# changed\n")
            with self.subTest(driver=name), self.assertRaises(ValueError):
                offline.verify_kit(self.kit)
            path.write_bytes(original)

    def test_existing_destination_is_never_replaced(self):
        original = (self.kit / "kit.json").read_bytes()
        with self.assertRaises(ValueError):
            offline.prepare(self.repo, self.kit)
        with self.assertRaises(ValueError):
            offline.build(self.kit, self.repo)
        self.assertEqual((self.kit / "kit.json").read_bytes(), original)

    def test_offline_profiles_retain_compose_isolation_and_use_local_images(self):
        before = self.pulled.copy()
        for storage in (True, False):
            suffix = ".storage" if storage else ""
            destination = self.repo.parent / ("destination" + suffix)
            offline.build(self.kit, destination, storage)
            example = ".env" + suffix + ".example"
            self.assertEqual((destination / example).read_bytes(), self.files[example])
            contents = (destination / ("docker-compose" + suffix + ".yaml")).read_text(encoding="utf-8")
            self.assertNotIn("    build:", contents)
            self.assertNotIn("FRONTIERCLOUD_WEB_IMAGE", contents)
            self.assertNotIn("FRONTIERCLOUD_NGINX_IMAGE", contents)
            self.assertNotIn("docker.sock", contents)
            self.assertNotIn("image: redis:", contents)
            self.assertNotIn("image: coturn/", contents)
            self.assertIn("no-new-privileges:true", contents)
            self.assertIn("./plain-storage-data" if storage else "./plain-data", contents)
            self.assertIn(self.plans[-1], contents)
            self.assertEqual(contents.count("frontiercloud-plain-local-"), 1 if storage else 4)
            self.assertFalse((destination / ".env").exists())
        self.assertEqual(len(self.plans), 3)
        self.assertEqual(len(set(self.plans)), 3)
        self.assertEqual(self.pulled, before)
