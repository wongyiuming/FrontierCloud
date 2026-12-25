"""Exercise the Plain operator client in memory, with no real Admin or owner."""
import hashlib
from io import BytesIO
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

from scripts.ops.import_music import ADMIN, Importer


class Response(BytesIO):
    status = 200

    def __init__(self, value, headers=()):
        super().__init__(value if isinstance(value, bytes) else json.dumps(value).encode())
        self.headers = headers

    def getheaders(self):
        return self.headers


class ImportTests(unittest.TestCase):
    def test_plain_file_members_and_verified_recovery(self):
        payload = b"ID3" + b"original bytes" * 26000
        digest = hashlib.sha256(payload).hexdigest()
        member, upload, media = "a" * 32, "b" * 32, "c" * 64
        relative = Path("artist", "album", "song.mp3")
        remote = "music/" + relative.as_posix()
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory, relative.name)
            source.write_bytes(payload)
            for mode in ("Standalone", "Local", "Direct", "Relay"):
                with self.subTest(mode=mode):
                    def execute(host, method, route, body, headers):
                        if host == "owner.test":
                            self.assertEqual(mode, "Direct")
                            self.assertNotIn("Cookie", headers)
                            self.assertNotIn("X-CSRF-Token", headers)
                            self.assertEqual(headers["X-Storage-Capability"], "ticket")
                            self.assertEqual(route, "/internal/v1/storage/" + media)
                            self.assertEqual(b"".join(body), payload)
                            return Response({"object_id": media, "sha256": digest, "size_bytes": len(payload)})
                        self.assertEqual(host, "admin.test")
                        self.assertEqual(headers["Origin"], "https://admin.test")
                        url = urlsplit(route)
                        path = url.path.removeprefix(ADMIN)
                        if path == "/elevate":
                            return Response({"status": "ok"}, [("Set-Cookie", "csrf=secret")])
                        if path == "/status":
                            return Response({"csrf_cookie_name": "csrf"})
                        self.assertEqual(headers["X-CSRF-Token"], "secret")
                        if path == "/storage-pool":
                            return Response({"standalone": mode == "Standalone", "upload_destinations": [
                                {"member_id": member, "writable": True, "transport": mode,
                                 "address": "https://owner.test"}]})
                        if path == "/upload/item":
                            self.assertEqual(mode, "Standalone")
                            self.assertEqual(method, "PUT")
                            self.assertEqual(parse_qs(url.query)["sha256"], [digest])
                            self.assertEqual(b"".join(body), payload)
                            return Response({"sha256": digest, "size_bytes": len(payload), "path": remote})
                        if path == "/upload/session":
                            self.assertEqual(json.loads(body), {"storage_member_id": member, "path": remote,
                                                                "size_bytes": len(payload), "sha256": digest})
                            direct = "https://owner.test/internal/v1/storage/" + media
                            local = ADMIN + "/upload/session/" + upload + "/bytes"
                            return Response({"member_id": member, "path": remote, "upload_id": upload,
                                             "media_id": media, "transport": mode, "capability": "ticket",
                                             "upload_url": direct if mode == "Direct" else local})
                        if path.endswith("/bytes") and path.startswith("/upload/"):
                            self.assertIn(mode, {"Local", "Relay"})
                            self.assertEqual(b"".join(body), payload)
                            return Response({"media_id": media, "path": remote})
                        if path.endswith("/finalize"):
                            self.assertEqual(mode, "Direct")
                            return Response({"media_id": media, "path": remote})
                        if path == "/tree":
                            return Response({"items": [{"path": remote, "storage_member_id": member}]})
                        if path == "/download/plan":
                            self.assertEqual(json.loads(body), {"paths": [remote]})
                            return Response({"plan": "d" * 32})
                        if path == "/download/bytes":
                            self.assertEqual(parse_qs(url.query)["plan"], ["d" * 32])
                            return Response(payload)
                        self.fail(route)

                    class Connection:
                        def __init__(self, host, port, timeout):
                            self.host = host

                        def request(self, method, route, body=None, headers=None):
                            self.response = execute(self.host, method, route, body, headers)

                        def getresponse(self):
                            return self.response

                        def close(self):
                            pass

                    with patch("http.client.HTTPSConnection", Connection):
                        client = Importer("https://admin.test", "admin-key", member)
                        result, checksum, size = client.upload(source, relative.as_posix())
                        self.assertEqual((result["path"], checksum, size), (remote, digest, len(payload)))
                        self.assertEqual(client.recover_existing(source, relative),
                                         ({"path": remote}, digest, len(payload)))
