"""Separate dependency acquisition from the existing native source builds."""

from __future__ import annotations

import re
from pathlib import Path


def _one(text: str, pattern: str) -> str:
    matches = re.findall(pattern, text, re.MULTILINE)
    if len(matches) != 1:
        raise ValueError(f"Expected one Dockerfile match for {pattern!r}")
    return matches[0]


def _replace(text: str, old: str, new: str) -> str:
    if text.count(old) != 1:
        raise ValueError(f"Expected one Dockerfile instruction containing {old!r}")
    return text.replace(old, new)


def _split(root: Path) -> tuple[dict[str, str], dict[str, str]]:
    web = (root / "Dockerfile.gin").read_text(encoding="utf-8")
    if web != (root / "Dockerfile").read_text(encoding="utf-8"):
        raise ValueError("Dockerfile and Dockerfile.gin differ")
    edge = (root / "nginx/Dockerfile").read_text(encoding="utf-8")

    rust = _one(web, r"^FROM (rust:\S+) AS festival-builder$")
    target = "RUN rustup target add wasm32-unknown-unknown\n"
    acquire = f"FROM {rust} AS festival-builder\n" + target
    web = _replace(web, acquire, "FROM rust AS festival-builder\n")
    edge = _replace(edge, acquire, "FROM rust AS festival-builder\n")

    # Both builders share a module cache. Never seed a Go build or test cache.
    go = _one(web, r"^FROM (golang:\S+) AS build$")
    web = _replace(web, f"FROM {go} AS build\n", "FROM go AS build\n")
    edge = _replace(edge, f"FROM {go} AS tls-edge-builder\n", "FROM go AS tls-edge-builder\n")
    offline = "ENV GOPROXY=off GOTOOLCHAIN=local\nRUN go mod verify\n"
    web = _replace(web, "RUN /usr/local/go/bin/go mod download\n", offline)
    edge = _replace(edge, "RUN go mod download\n", offline)

    # Split the package install from the original user and volume initialization.
    continuation = " && \\\n    "
    debian = _one(web, r"^FROM (debian:\S+)$")
    apt = _one(web, r"^    (apt-get install -y --no-install-recommends [a-z0-9.+ -]+) && \\$")
    packages = continuation.join(("RUN apt-get update", apt, "rm -rf /var/lib/apt/lists/*"))
    web = _replace(web, f"FROM {debian}\n", "FROM web-runtime\n")
    web = _replace(web, packages + continuation, "RUN ")

    # Fetch the pinned archive only. Repeat its checksum before offline extraction.
    nginx = _one(edge, r"^FROM (nginx:\S+)$")
    apk = _one(edge, r"^RUN apk add --no-cache [a-z0-9.+ -]+$")
    fetch = _one(edge, r"^RUN curl -fsSL https://nginx\.org/download/nginx-[0-9.]+\.tar\.gz -o nginx\.tar\.gz")
    check = _one(edge, r'^    (echo "[a-f0-9]{64}  nginx\.tar\.gz" \| sha256sum -c -) && \\$')
    edge = _replace(edge, f"FROM {nginx} AS verified-nginx-builder\n{apk}\n",
                    "FROM nginx-build AS verified-nginx-builder\n")
    edge = _replace(edge, f"FROM {nginx}\n", "FROM nginx-runtime\n")
    edge = _replace(edge, fetch + continuation + check, "RUN " + check)

    dependencies = {
        "rust": f"FROM {rust}\n" + target,
        "go": (f"FROM {go}\nWORKDIR /src\nCOPY go.mod go.sum ./\n"
               "ENV GOTOOLCHAIN=local\nRUN go mod download && go mod verify\n"),
        "web-runtime": f"FROM {debian}\n{packages}\n",
        "nginx-build": f"FROM {nginx}\n{apk}\nWORKDIR /build\n{fetch}{continuation}{check}\n",
        "nginx-runtime": f"FROM {nginx}\n",
    }
    return dependencies, {"web": web, "nginx": edge}


def dependency_recipes(root: Path) -> dict[str, str]:
    """Return standalone Dockerfiles for the connected preparation host."""
    return _split(root)[0]


def offline_recipes(root: Path, images: dict[str, str]) -> dict[str, str]:
    """Use the prepared local images for both builds with networking disabled."""
    dependencies, builds = _split(root)
    for name in dependencies:
        if not re.fullmatch(r"[a-z0-9][a-z0-9._:/-]*:[\w.-]+", images.get(name, ""), re.ASCII):
            raise ValueError(f"Missing or invalid local image tag for {name}")

    def resolve(match: re.Match[str]) -> str:
        name = match[1]
        if name not in dependencies:
            raise ValueError(f"Unknown offline base image {name}")
        return "FROM " + images[name]

    return {name: re.sub(r"^FROM (\S+)", resolve, text, flags=re.MULTILINE)
            for name, text in builds.items()}
