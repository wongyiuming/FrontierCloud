"""Prepare build inputs while connected. Compile the frozen source without a network."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile

from scripts.offline_recipes import dependency_recipes, offline_recipes


SOURCE = (".dockerignore", "Dockerfile", "Dockerfile.gin", "go.mod", "go.sum", "cmd", "internal",
          "migrations", "protocol", "static", "festival", "nginx", "docker-compose.yaml",
          "docker-compose.storage.yaml", ".env.example", ".env.storage.example")
DRIVERS = ("offline_build.py", "offline_recipes.py", "__init__.py")
SOURCES = {
    "cmd": {".go"}, "internal": {".go"},
    "migrations": {".go", ".json"}, "protocol": {".go", ".json"},
    "static": {".js", ".html", ".css", ".webp"},
    "festival": {".rs", ".frag", ".vert", ".toml", ".lock", ".sh", ".js", ".css", ".webp"},
    "nginx": {".conf", ".html", ".sh", ".awk", ".patch"},
}
EXTRA_FILES = {"nginx/Dockerfile", "internal/search/data/LICENSE.pypinyin.txt",
               "internal/search/data/LICENSE.opencc.txt", "internal/search/data/pinyin.json.gz"}


def is_link(path: Path) -> bool:
    return path.is_symlink() or (hasattr(path, "is_junction") and path.is_junction())


def write_source(root: Path, archive: Path) -> None:
    """Freeze the current source tree. Never traverse operator data or hidden directories."""
    def add(snapshot: tarfile.TarFile, path: Path) -> None:
        if is_link(path):
            raise ValueError("Links are not source inputs: " + str(path))
        relative = path.relative_to(root)
        group = relative.parts[0]
        if relative.as_posix() in {"static/festival", "festival/target"}:
            return
        if path.is_dir():
            if group not in SOURCES:
                raise ValueError("Expected a single source file: " + str(path))
            for child in sorted(path.iterdir()):
                if not child.name.startswith("."):
                    add(snapshot, child)
            return
        if not path.is_file():
            raise ValueError("Regular source files required: " + str(path))
        if group in SOURCES and path.suffix not in SOURCES[group] and relative.as_posix() not in EXTRA_FILES:
            return
        info = tarfile.TarInfo(relative.as_posix())
        info.size = path.stat().st_size
        info.mode = 0o755 if path.suffix == ".sh" else 0o644
        with path.open("rb") as stream:
            snapshot.addfile(info, stream)

    if is_link(root / "scripts"):
        raise ValueError("Script directory must belong to this project")
    with tarfile.open(archive, "x") as snapshot:
        for name in (*SOURCE, *("scripts/" + name for name in DRIVERS)):
            add(snapshot, root / name)


def sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def extract(archive: Path, directory: Path) -> None:
    with tarfile.open(archive) as snapshot:
        if any(not member.isfile() for member in snapshot):
            raise ValueError("Only regular source files are allowed")
        snapshot.extractall(directory, filter="data")


def input_tags(revision: str) -> dict[str, str]:
    return {key: f"frontiercloud-plain-input-{key}:{revision}" for key in
            ("go", "rust", "web-runtime", "nginx-build", "nginx-runtime", "redis", "stun")}


def prepare(root: Path, destination: Path) -> None:
    """Collect native source, build dependencies and infrastructure images only."""
    if is_link(destination) or destination.exists():
        raise ValueError("Choose a new directory for the offline kit")
    destination = destination.resolve()
    with tempfile.TemporaryDirectory(dir=destination.parent) as work:
        stage = Path(work)
        kit = stage / "kit"
        kit.mkdir()
        archive = kit / "source.tar"
        write_source(root, archive)
        revision = sha256(archive)
        source = stage / "source"
        extract(archive, source)
        shutil.copytree(source / "scripts", kit / "scripts")
        for example in (".env.example", ".env.storage.example"):
            shutil.copyfile(source / example, kit / example)
        context = stage / "modules"
        context.mkdir()
        for name in ("go.mod", "go.sum"):
            shutil.copyfile(source / name, context / name)

        tags = input_tags(revision)
        for key, recipe in dependency_recipes(source).items():
            subprocess.run(["docker", "build", "-t", tags[key], "-f", "-", str(context)],
                           input=recipe, text=True, check=True)
        # Get infrastructure versions from the same snapshot as the source.
        model = json.loads(subprocess.check_output(
            ["docker", "compose", "-f", str(source / "docker-compose.yaml"),
             "config", "--format", "json"], cwd=source))
        for key in ("redis", "stun"):
            image = model["services"][key]["image"]
            subprocess.run(["docker", "pull", image], check=True)
            subprocess.run(["docker", "tag", image, tags[key]], check=True)
        inputs = kit / "inputs.tar"
        subprocess.run(["docker", "image", "save", "-o", str(inputs), *tags.values()], check=True)
        (kit / "kit.json").write_text(json.dumps(
            {"format": "frontiercloud-plain-offline-v1", "source": revision, "inputs": sha256(inputs)},
            indent=2) + "\n", encoding="utf-8")
        kit.rename(destination)
    print(f"Offline kit {revision} is ready in {destination}")


def verify_kit(kit: Path, requested: str = "") -> str:
    manifest = json.loads((kit / "kit.json").read_text(encoding="utf-8"))
    if manifest.get("format") != "frontiercloud-plain-offline-v1":
        raise ValueError("Unknown offline kit format")
    revision = manifest["source"]
    if not re.fullmatch("[a-f0-9]{64}", revision) or (requested and requested != revision):
        raise ValueError("Offline source does not match the requested revision")
    for name in ("source", "inputs"):
        if sha256(kit / (name + ".tar")) != manifest[name]:
            raise ValueError(f"Corrupt offline {name} archive")
    with tarfile.open(kit / "source.tar") as source:
        for driver in DRIVERS:
            name = "scripts/" + driver
            if source.extractfile(name).read() != (kit / name).read_bytes():
                raise ValueError("Build scripts are not from this kit")
    return revision


def build_service(ref: str, dockerfile: str, revision: str) -> dict:
    return {"image": ref, "pull_policy": "never",
            "build": {"context": ".", "dockerfile": dockerfile, "network": "none",
                      "args": {"REVISION": revision}, "pull": False}}


def source_yaml(kit: Path, storage: bool) -> bytes:
    name = "docker-compose.storage.yaml" if storage else "docker-compose.yaml"
    with tarfile.open(kit / "source.tar") as source:
        return source.extractfile(name).read()


def build_images(kit: Path, revision: str, storage: bool) -> dict[str, str]:
    tags = input_tags(revision)
    subprocess.run(["docker", "image", "load", "-i", str(kit / "inputs.tar")], check=True)
    subprocess.run(["docker", "image", "inspect", *tags.values()],
                   stdout=subprocess.DEVNULL, check=True)
    with tempfile.TemporaryDirectory() as work:
        source = Path(work)
        extract(kit / "source.tar", source)
        recipes = offline_recipes(source, tags)
        # A second install must not retag images used by the first one.
        suffix = revision + "-" + os.urandom(6).hex()
        refs = {}
        if not storage:
            for key in ("redis", "stun"):
                refs[key] = f"frontiercloud-plain-local-{key}:{suffix}"
                subprocess.run(["docker", "tag", tags[key], refs[key]], check=True)
        for name in (("web",) if storage else ("web", "nginx")):
            # Build one service at a time. No .env or deployed data in this context.
            ref = f"frontiercloud-plain-local-{name}:{suffix}"
            dockerfile = f"Dockerfile.offline-{name}"
            (source / dockerfile).write_text(recipes[name], encoding="utf-8")
            service = build_service(ref, dockerfile, revision)
            plan = source / "build.json"
            plan.write_text(json.dumps({"services": {name: service}}), encoding="utf-8")
            subprocess.run(["docker", "compose", "-p", "frontiercloud-plain-offline-build",
                            "-f", str(plan), "build", "--no-cache", name],
                           cwd=source, check=True)
            refs[name] = ref
        return refs


def local_compose(template: str, refs: dict[str, str]) -> str:
    """Use the original Compose security and volume settings with local images."""
    def replace(pattern: str, replacement: str) -> None:
        nonlocal template
        template, count = re.subn(pattern, replacement, template, flags=re.MULTILINE)
        if count != 1:
            raise ValueError("Unexpected Compose image or build declaration: " + pattern)

    for name, image in refs.items():
        if name in ("web", "nginx"):
            selector = "${FRONTIERCLOUD_" + name.upper() + "_IMAGE:-frontiercloud-plain-" + name + ":local}"
            replace(re.escape(selector) + "$", image)
            dockerfile = "Dockerfile" if name == "web" else "nginx/Dockerfile"
            replace(r"^    build:\n      context: \.\n      dockerfile: " + dockerfile
                    + r"\n      args: \{REVISION: [^\n]+\}\n", "")
        else:
            replace(r"^  " + name + r":\n    image: \S+$",
                    f"  {name}:\n    image: {image}\n    pull_policy: never")
    if re.search(r"^    build:", template, re.MULTILINE):
        raise ValueError("Unexpected remaining build step in offline Compose")
    return template


def build(kit: Path, destination: Path, storage: bool = False) -> None:
    """Build from verified inputs and create a new deployment directory without starting services."""
    if is_link(destination) or destination.exists():
        raise ValueError("Choose a new directory for the offline build")
    revision = verify_kit(kit)
    refs = build_images(kit, revision, storage)
    template = source_yaml(kit, storage).decode("utf-8").replace("\r\n", "\n")
    rendered = local_compose(template, refs)
    compose = "docker-compose.storage.yaml" if storage else "docker-compose.yaml"
    example = ".env.storage.example" if storage else ".env.example"
    destination = destination.resolve()
    with tempfile.TemporaryDirectory(dir=destination.parent) as work:
        output = Path(work) / "deployment"
        output.mkdir()
        (output / compose).write_text(rendered, encoding="utf-8", newline="\n")
        with tarfile.open(kit / "source.tar") as source:
            (output / example).write_bytes(source.extractfile(example).read())
        output.rename(destination)
    print(f"Prepared {destination}. Copy {example} to .env and configure a fresh data directory.")
    print(f"docker compose -f {compose} up -d --pull never --no-build")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    prepare_command = commands.add_parser("prepare", help="Create an offline kit from this checkout")
    prepare_command.add_argument("destination", type=Path)
    build_command = commands.add_parser("build", help="Compile inside the transferred kit")
    build_command.add_argument("destination", type=Path)
    build_command.add_argument("--storage", action="store_true", help="Build the storage profile only")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    if args.command == "prepare":
        prepare(root, args.destination)
    else:
        build(root, args.destination, args.storage)


if __name__ == "__main__":
    main()
