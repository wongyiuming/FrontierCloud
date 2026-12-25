"""Import a local music tree through authenticated Plain Admin uploads.

Preserves source files. A manifest allows resuming a verified upload to the
same destination. Use --storage-member-id for a cluster.
"""
from __future__ import annotations

import argparse
import hashlib
import http.client
import json
from pathlib import Path
import re
from urllib.parse import urlencode, urlsplit


ADMIN = "/api/v1/media/admin"


def origin_parts(origin, allow_local=False):
    url = urlsplit(origin)
    local = allow_local and url.scheme == "http" and url.hostname in {"localhost", "127.0.0.1", "::1"}
    if (not url.hostname or not (url.scheme == "https" or local) or url.path not in {"", "/"}
            or url.query or url.fragment or url.username is not None or url.password is not None):
        raise ValueError("Use an HTTPS origin or a local loopback preview")
    return url


class Importer:
    def __init__(self, endpoint, key, member_id=None):
        url = origin_parts(endpoint, allow_local=True)
        self.origin = endpoint.rstrip("/")
        kind = http.client.HTTPSConnection if url.scheme == "https" else http.client.HTTPConnection
        self.connection = kind(url.hostname, url.port, timeout=300)
        self.cookies = {}
        self.csrf_name = ""
        self.request("POST", "/elevate", urlencode({"token": key}).encode(),
                     {"Content-Type": "application/x-www-form-urlencoded"})
        status = self.request("GET", "/status")
        self.csrf_name = status["csrf_cookie_name"]
        if not self.cookies.get(self.csrf_name):
            raise RuntimeError("Admin authentication failed")
        pool = self.request("GET", "/storage-pool")
        self.standalone = pool["standalone"]
        if not self.standalone and not member_id:
            raise ValueError("Select the destination using --storage-member-id")
        available = [entry for entry in pool["upload_destinations"] if entry["writable"]
                     and (not member_id or entry["member_id"] == member_id)]
        if len(available) != 1 or not re.fullmatch("[a-f0-9]{32}", available[0]["member_id"]):
            raise RuntimeError("Selected storage member is not writable")
        self.destination = available[0]

    def response(self, connection):
        response = connection.getresponse()
        if connection is self.connection:
            for name, value in response.getheaders():
                if name.lower() == "set-cookie":
                    key, val = value.split(";", 1)[0].split("=", 1)
                    self.cookies[key] = val
        data = response.read()
        if response.status >= 300:
            raise RuntimeError(f"HTTP {response.status}: {data[:300].decode(errors='replace')}")
        return json.loads(data)

    def headers(self):
        result = {"Origin": self.origin, "Cookie": "; ".join(f"{k}={v}" for k, v in self.cookies.items())}
        if self.csrf_name:
            result["X-CSRF-Token"] = self.cookies[self.csrf_name]
        return result

    def request(self, method, route, body=None, headers=None):
        if isinstance(body, dict):
            body = json.dumps(body, ensure_ascii=False).encode()
            headers = {"Content-Type": "application/json"}
        self.connection.request(method, ADMIN + route, body, {**self.headers(), **(headers or {})})
        return self.response(self.connection)

    def send_file(self, connection, route, headers, path, length, digest):
        def chunks():
            actual = hashlib.sha256()
            with path.open("rb") as source:
                remaining = length
                while remaining:
                    data = source.read(min(remaining, 256 * 1024))
                    if not data:
                        raise RuntimeError("Source changed during upload")
                    remaining -= len(data)
                    actual.update(data)
                    yield data
                if source.read(1) or actual.hexdigest() != digest:
                    raise RuntimeError("Source changed during upload")

        headers.update({"Content-Type": "application/octet-stream", "Content-Length": str(length)})
        connection.request("PUT", route, chunks(), headers)
        return self.response(connection)

    def upload(self, path, relative):
        length = path.stat().st_size
        with path.open("rb") as source:
            digest = hashlib.file_digest(source, "sha256").hexdigest()
        info = {"storage_member_id": self.destination["member_id"], "path": "music/" + relative, "sha256": digest}
        if self.standalone:
            result = self.send_file(self.connection, ADMIN + "/upload/item?" + urlencode(info),
                                    self.headers(), path, length, digest)
            if result.get("sha256") != digest or result.get("size_bytes") != length:
                raise RuntimeError("Upload checksum or length mismatch")
            return result, digest, length

        ticket = self.request("POST", "/upload/session", {**info, "size_bytes": length})
        if (ticket.get("member_id") != self.destination["member_id"]
                or ticket.get("transport") != self.destination["transport"]
                or not re.fullmatch("[0-9a-f]{32}", ticket.get("upload_id", ""))
                or not re.fullmatch("[0-9a-f]{64}", ticket.get("media_id", ""))):
            raise RuntimeError("Upload reservation mismatch")
        session = "/upload/session/" + ticket["upload_id"]
        if ticket["transport"] == "Direct":
            destination = self.destination["address"].rstrip("/")
            url = origin_parts(destination)
            route = "/internal/v1/storage/" + ticket["media_id"]
            if ticket.get("upload_url") != destination + route or not ticket.get("capability"):
                raise RuntimeError("Unrecognized storage endpoint")
            # Only the one-object capability may leave the Admin origin.
            owner = http.client.HTTPSConnection(url.hostname, url.port, timeout=300)
            try:
                headers = {"Origin": self.origin, "X-Storage-Capability": ticket["capability"]}
                receipt = self.send_file(owner, route, headers, path, length, digest)
            finally:
                owner.close()
            if (receipt.get("object_id") != ticket["media_id"] or receipt.get("sha256") != digest
                    or receipt.get("size_bytes") != length):
                raise RuntimeError("Storage receipt mismatch")
            result = self.request("POST", session + "/finalize", {})
        elif ticket["transport"] in {"Local", "Relay"} and ticket["upload_url"] == ADMIN + session + "/bytes":
            result = self.send_file(self.connection, ticket["upload_url"], self.headers(), path, length, digest)
        else:
            raise RuntimeError("Unexpected storage transport")
        if result["media_id"] != ticket["media_id"] or result["path"] != ticket["path"]:
            raise RuntimeError("Upload result mismatch")
        return result, digest, length

    def recover_existing(self, path, relative):
        """A finalized upload can lose its HTTP reply. Verify this specific path."""
        remote = "music/" + relative.as_posix()
        folder = "music/" + relative.parent.as_posix()
        listing = self.request("GET", "/tree?" + urlencode({"path": folder}))
        if not any(item["path"] == remote and (self.standalone or
                   item.get("storage_member_id") == self.destination["member_id"]) for item in listing["items"]):
            raise RuntimeError("No matching file on the selected member")
        plan = self.request("POST", "/download/plan", {"paths": [remote]})
        self.connection.request("GET", ADMIN + "/download/bytes?" + urlencode({"plan": plan["plan"]}),
                                headers=self.headers())
        response = self.connection.getresponse()
        if response.status != 200:
            response.read()
            raise RuntimeError("Cannot verify existing upload")
        digest = hashlib.sha256()
        length = 0
        while data := response.read(256 * 1024):
            digest.update(data)
            length += len(data)
        with path.open("rb") as source:
            expected = hashlib.file_digest(source, "sha256").hexdigest()
        if length != path.stat().st_size or digest.hexdigest() != expected:
            raise RuntimeError("Existing file differs from source. No overwrite performed.")
        return {"path": remote}, expected, length


def import_tree(source, manifest, endpoint, key, member_id=None):
    source = Path(source).resolve()
    files = sorted(source.rglob("*.mp3"))
    client = Importer(endpoint, key, member_id)
    target = {"origin": client.origin, "storage_member_id": client.destination["member_id"]}
    done = {}
    if manifest.exists():
        for line in manifest.read_text(encoding="utf-8").splitlines():
            row = json.loads(line)
            if row.get("result") == "uploaded" and all(row.get(k) == v for k, v in target.items()):
                done[row["source"]] = row
    uploaded = skipped = failed = 0
    manifest.parent.mkdir(parents=True, exist_ok=True)
    with manifest.open("a", encoding="utf-8", buffering=1) as log:
        for index, file in enumerate(files):
            relative = file.relative_to(source)
            if len(relative.parts) != 3:
                raise ValueError(f"Expected artist/album/song.mp3: {relative}")
            previous = done.get(relative.as_posix())
            if previous:
                with file.open("rb") as stream:
                    digest = hashlib.file_digest(stream, "sha256").hexdigest()
                if previous["sha256"] == digest and previous["bytes"] == file.stat().st_size:
                    skipped += 1
                    continue
                raise RuntimeError(f"Previously imported source changed: {relative}")
            row = {"source": relative.as_posix(), **target}
            try:
                try:
                    result, digest, length = client.upload(file, relative.as_posix())
                except RuntimeError as error:
                    if not str(error).startswith("HTTP 409:"):
                        raise
                    result, digest, length = client.recover_existing(file, relative)
                row.update(result="uploaded", path=result["path"], bytes=length, sha256=digest)
                uploaded += 1
            except Exception as error:
                row.update(result="failed", error=str(error))
                failed += 1
                # A broken HTTP body cannot be reused safely.
                client.connection.close()
            log.write(json.dumps(row, ensure_ascii=False) + "\n")
            if row["result"] == "failed":
                raise RuntimeError(f"Upload failed: {relative}: {row['error']}")
            if index % 25 == 0 or row["result"] == "failed":
                print(json.dumps({"completed": index + 1, "total": len(files), "uploaded": uploaded,
                                  "failed": failed}, ensure_ascii=False), flush=True)
    print(json.dumps({"total": len(files), "uploaded": uploaded, "skipped": skipped, "failed": failed}), flush=True)
    if failed:
        raise RuntimeError("Some music uploads failed; inspect the manifest")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, required=True)
    parser.add_argument("--manifest", type=Path, required=True)
    parser.add_argument("--url", required=True)
    parser.add_argument("--admin-key-file", type=Path, required=True)
    parser.add_argument("--storage-member-id", help="Required when importing through Master")
    args = parser.parse_args()
    import_tree(args.source, args.manifest, args.url, args.admin_key_file.read_text().strip(), args.storage_member_id)
