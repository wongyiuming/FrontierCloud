"""Black-box Python tests of a freshly launched Gin binary, never FastAPI.

The driver owns a temporary data/secrets directory and a loopback process.
It accepts no target URL and cannot log in to an existing production service.
Database/Redis arguments must point to disposable fixtures supplied by the
development-host runner; the caller must never supply production credentials.
"""
from __future__ import annotations

import argparse
import base64
import copy
import hmac
import http.cookiejar
import json
import os
import re
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import unittest
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
OPTIONS = None


def registration_answer(challenge):
    """Read only the synthetic registration challenge from this loopback fixture."""
    redis = urllib.parse.urlsplit(OPTIONS.redis_url)
    if (redis.scheme != "redis" or redis.hostname != "127.0.0.1" or not redis.port
            or redis.username is not None or not re.fullmatch(r"/[0-9]+", redis.path)
            or not re.fullmatch(r"[a-f0-9]{32}", challenge)):
        raise AssertionError("expected the isolated native API Redis fixture")
    # Redis inline commands keep this driver independent of redis-cli and pip.
    with socket.create_connection((redis.hostname, redis.port), timeout=5) as conn:
        with conn.makefile("rb") as response:
            conn.sendall(f"SELECT {redis.path[1:]}\r\nGET karaoke:v3:captcha:{challenge}:image\r\n".encode())
            if response.readline(32) != b"+OK\r\n" or response.readline(32) != b"$6\r\n":
                raise AssertionError("missing registration challenge")
            answer = response.read(8)
            if not re.fullmatch(rb"[0-9]{6}\r\n", answer):
                raise AssertionError("invalid registration challenge")
            return answer[:6].decode("ascii")


def authenticator_code(seed):
    """RFC 6238 standard six-digit, 30-second proof for the temporary account."""
    counter = (int(time.time()) // 30).to_bytes(8, "big")
    mac = hmac.digest(base64.b32decode(seed), counter, "sha1")
    offset = mac[-1] & 15
    value = int.from_bytes(mac[offset:offset + 4], "big") & 0x7fffffff
    return f"{value % 1000000:06d}"


class GinHTTPTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if OPTIONS is None:
            raise unittest.SkipTest("development-host native binary fixture required")
        cls.directory = tempfile.TemporaryDirectory(prefix="fc-gin-http-")
        cls.work = Path(cls.directory.name)
        cls.log = (cls.work / "runtime.log").open("w+", encoding="utf-8")
        cls.addClassCleanup(cls.cleanup)
        with socket.socket() as reserve:
            reserve.bind(("127.0.0.1", 0))
            port = reserve.getsockname()[1]
        cls.base = f"http://127.0.0.1:{port}"
        cls.env = {key: value for key, value in os.environ.items()
                   if key in {"PATH", "SYSTEMROOT", "TEMP", "TMP", "LANG"}}
        cls.env.update(DATA_ROOT=str(cls.work / "data"),
                       STATIC_ROOT=str(ROOT / "static"),
                       SECRETS_DIR=str(cls.work / "secrets"),
                       SQLITE_PATH=str(cls.work / "data/frontiercloud.db"),
                       HTTP_ADDR=f"127.0.0.1:{port}", DB_TYPE=OPTIONS.database,
                       REDIS_URL=OPTIONS.redis_url, NGINX_MEDIA_ACCEL="false",
                       TLS_ENABLED="false", SERVER_NAME="localhost",
                       SECURITY_CONTACT="https://reports.example.test/security")
        cls.binary = str(Path(OPTIONS.binary).resolve(strict=True))
        for command in ("init-secrets", "init-media"):
            try:
                subprocess.run([cls.binary, command], env=cls.env, cwd=cls.work,
                               stdout=cls.log, stderr=cls.log, timeout=90, check=True)
            except subprocess.CalledProcessError as error:
                cls.log.flush()
                cls.log.seek(0)
                raise AssertionError(f"Gin fixture {command} failed: " + cls.log.read()[-4000:]) from error
        folder = cls.work / "data/media/music/fixture"
        folder.mkdir()
        cls.payload = b"ID3" + bytes(125)
        (folder / "song.mp3").write_bytes(cls.payload)
        (cls.work / "data/media/lyrics/fixture").mkdir()
        (cls.work / "data/media/lyrics/fixture/song.lrc").write_text(
            "[00:00.00]native fixture\n", encoding="utf-8")
        cls.key = (cls.work / "secrets/admin_key").read_text().strip()
        cls.start()
        # Enroll once per isolated database, including when tests restart Gin.
        fixture = cls()
        fixture.reset_client()
        cls.public_cookies = fixture.enroll_public_account()

    @classmethod
    def cleanup(cls):
        cls.stop()
        cls.log.close()
        cls.directory.cleanup()

    @classmethod
    def start(cls):
        cls.process = subprocess.Popen([cls.binary, "serve"], env=cls.env, cwd=cls.work,
                                       stdout=cls.log, stderr=cls.log)
        for _ in range(100):
            try:
                with urllib.request.urlopen(cls.base + "/health", timeout=1) as response:
                    if response.status == 200:
                        return
            except (OSError, urllib.error.HTTPError):
                pass
            if cls.process.poll() is not None:
                break
            time.sleep(0.1)
        cls.log.flush()
        cls.log.seek(0)
        raise AssertionError("Gin readiness failed: " + cls.log.read()[-4000:])

    @classmethod
    def stop(cls):
        if getattr(cls, "process", None) and cls.process.poll() is None:
            cls.process.terminate()
            try:
                cls.process.wait(timeout=15)
            except subprocess.TimeoutExpired:
                cls.process.kill()
                cls.process.wait(timeout=5)

    def reset_client(self):
        self.jar = http.cookiejar.CookieJar()
        self.client = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                                                  urllib.request.HTTPCookieProcessor(self.jar))

    def enroll_public_account(self):
        account = "/api/v1/karaoke/account"

        def call(path, payload=None, csrf=None):
            headers = {"Origin": self.base, "X-Karaoke-CSRF": csrf} if csrf else {}
            method = "GET" if payload is None else "POST"
            status, _, body = self.request(method, account + path, payload, headers)
            self.assertEqual(status, 200, path)
            return json.loads(body)

        flow = call("/flow")
        challenge = call("/captcha?purpose=register")["challenge"]
        credentials = {"username": "fixture_" + secrets.token_hex(8),
                       "password": secrets.token_hex(16) + "Aa9!"}
        registered = call("/register", {**credentials, "confirm_password": credentials["password"],
                                        "challenge": challenge, "captcha": registration_answer(challenge)},
                          flow["csrf"])
        self.assertEqual(registered["step"], "login")
        self.assertFalse(call("/status")["authenticated"])
        pending = call("/login", credentials, registered["csrf"])
        self.assertEqual(pending["step"], "bind")
        self.assertEqual(self.request("GET", account + "/profile")[0], 401)
        self.assertFalse(any(cookie.name == "karaoke_session" for cookie in self.jar))
        verified = call("/verify", {"code": authenticator_code(pending["secret"])}, pending["csrf"])
        self.assertEqual(verified["step"], "complete")
        self.assertEqual(len(verified["recovery_codes"]), 8)
        self.assertEqual(call("/profile")["user"]["username"], credentials["username"])
        self.assertEqual(self.request("GET", "/api/v1/media/admin/status")[0], 401)
        names = {"karaoke_session", "karaoke_csrf"}
        cookies = [cookie for cookie in self.jar if cookie.name in names]
        self.assertEqual({cookie.name for cookie in cookies}, names)
        return cookies

    def use_public_session(self):
        for cookie in self.public_cookies:
            self.jar.set_cookie(copy.copy(cookie))

    def setUp(self):
        self.reset_client()
        status, _, body = self.request("POST", "/api/v1/media/admin/elevate",
                                      urllib.parse.urlencode({"token": self.key}).encode(),
                                      {"Content-Type": "application/x-www-form-urlencoded"})
        self.assertEqual(status, 200, body)
        status, _, body = self.request("GET", "/api/v1/media/admin/status")
        self.assertEqual(status, 200, body)
        name = json.loads(body)["csrf_cookie_name"]
        self.csrf = next(cookie.value for cookie in self.jar if cookie.name == name)

    def request(self, method, route, data=None, headers=None, csrf=False):
        fields = {"X-Admin-Activity": "passive", **(headers or {})}
        if csrf:
            fields["X-CSRF-Token"] = self.csrf
        if isinstance(data, dict):
            data = json.dumps(data).encode()
            fields["Content-Type"] = "application/json"
        request = urllib.request.Request(self.base + route, data=data, headers=fields, method=method)
        try:
            response = self.client.open(request, timeout=10)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            return response.status, response.headers, response.read()

    def test_public_shell_and_versioned_assets(self):
        self.use_public_session()
        status, _, body = self.request("GET", "/api/v1/media/music/category?path=music%2Ffixture")
        self.assertEqual(status, 200)
        self.assertNotIn(b"{{", body)
        self.assertRegex(body.decode(), r"audio-continuous-stream\.js\?v=[0-9a-f]{16}")
        self.assertRegex(body.decode(), r"player-directory-label\.js\?v=[0-9a-f]{16}")

    def test_real_gin_nonce_pages_admin_docs_and_microphone_scope(self):
        self.use_public_session()
        seen = set()
        for route in ("/api/v1/media", "/api/v1/media", "/api/v1/media/music",
                      "/api/v1/media/music/category?path=music%2Ffixture",
                      "/api/v1/media/admin", "/docs", "/redoc", "/karaoke/"):
            status, headers, body = self.request("GET", route)
            self.assertEqual(status, 200, (route, body))
            policy = headers['Content-Security-Policy']
            nonce = re.search(r"script-src 'self' 'nonce-([^']+)'", policy).group(1)
            self.assertNotIn(nonce, seen)
            seen.add(nonce)
            self.assertIn("script-src-attr 'none'", policy)
            self.assertNotIn('unsafe-eval', policy)
            self.assertIn('no-store', headers['Cache-Control'])
            for tag in re.findall(rb'<script\b[^>]*>', body):
                self.assertIn(f'nonce="{nonce}"'.encode(), tag)
            self.assertEqual('microphone=(self)' in headers['Permissions-Policy'], route == '/karaoke/')

    def test_real_gin_public_standards_and_error_headers(self):
        for route in ('/robots.txt', '/sitemap.xml', '/.well-known/security.txt'):
            status, headers, body = self.request('GET', route, headers={'Host': 'attacker.test'})
            self.assertEqual(status, 200)
            self.assertNotIn(b'attacker.test', body)
            self.assertNotIn(b'song.mp3', body)
            self.assertEqual(headers['X-Content-Type-Options'], 'nosniff')
        status, headers, body = self.request('GET', '/missing-security-fixture')
        self.assertEqual(status, 404)
        self.assertIn("default-src 'none'", headers['Content-Security-Policy'])
        status, headers, _ = self.request('TRACE', '/health')
        self.assertEqual(status, 405)
        self.assertIn("frame-ancestors 'none'", headers['Content-Security-Policy'])

    def test_stream_range_and_path_fence(self):
        # setUp authenticated only the administrator. Neither the body nor
        # validators may be returned before a separate public sign-in.
        status, headers, body = self.request(
            "GET", "/api/v1/media/stream?file_path=music%2Ffixture%2Fsong.mp3",
            headers={"Range": "bytes=3-9"})
        self.assertEqual(status, 401)
        self.assertIsNone(headers.get("Content-Range"))
        self.assertIsNone(headers.get("ETag"))
        self.assertNotIn(self.payload[3:10], body)
        self.use_public_session()
        status, headers, body = self.request(
            "GET", "/api/v1/media/stream?file_path=music%2Ffixture%2Fsong.mp3",
            headers={"Range": "bytes=3-9"})
        self.assertEqual(status, 206)
        self.assertEqual(headers["Content-Range"], f"bytes 3-9/{len(self.payload)}")
        self.assertEqual(body, self.payload[3:10])
        status, _, _ = self.request("GET", "/api/v1/media/stream?file_path=..%2Fsecrets%2Fadmin_key")
        self.assertEqual(status, 403)

    def test_anonymous_and_csrf_rejected_before_mutation(self):
        status, _, body = self.request("POST", "/api/v1/media/admin/hide",
                                      {"paths": ["music/fixture/song.mp3"], "hidden": True})
        self.assertEqual(status, 403, body)
        self.jar.clear()
        status, _, _ = self.request("GET", "/api/v1/media/admin/status")
        self.assertEqual(status, 401)

    def test_priority_is_native_durable_state(self):
        status, _, body = self.request("POST", "/api/v1/media/admin/directory-priority",
                                      {"path": "music/fixture", "value": 77}, csrf=True)
        self.assertEqual(status, 200, body)
        self.assertEqual(json.loads(body)["preference"], 77)
        self.stop()
        self.start()
        self.setUp()
        status, _, body = self.request("GET", "/api/v1/media/admin/directory-priorities?scope=music")
        self.assertEqual(status, 200, body)
        self.assertIn(b'"preference":77', body)
        self.assertEqual((self.work / "secrets/admin_key").read_text().strip(), self.key)

    def test_visibility_round_trip_and_reserved_lyric_protection(self):
        route = ("/api/v1/media/catalog/media?media_type=music&path=music%2Ffixture"
                 "&playback_session_id=20512c3b-5340-4185-b76d-20402279482a")
        self.assertEqual(self.request("GET", route)[0], 401)
        self.use_public_session()
        for _ in range(2):
            status, _, body = self.request("GET", route)
            self.assertEqual(status, 200, body)
            self.assertEqual([row["media_path"] for row in json.loads(body)["entries"]],
                             ["music/fixture/song.mp3"])
        for hidden in (True, False):
            status, _, body = self.request("POST", "/api/v1/media/admin/hide",
                                          {"paths": ["music/fixture"], "hidden": hidden}, csrf=True)
            self.assertEqual(status, 200, body)
            status, _, body = self.request("GET", route)
            self.assertEqual(status, 200, body)
            self.assertEqual([row["media_path"] for row in json.loads(body)["entries"]],
                             [] if hidden else ["music/fixture/song.mp3"])
        status, _, body = self.request("POST", "/api/v1/media/admin/delete",
                                      {"paths": ["lyrics/default.lrc"]}, csrf=True)
        self.assertEqual(status, 400, body)
        self.assertTrue((self.work / "data/media/lyrics/default.lrc").is_file())

    def test_brand_upload_download_delete(self):
        png = b"\x89PNG\r\n\x1a\n" + bytes(20)
        boundary = "fc-native-test-boundary"
        multipart = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; "
                     'filename="fixture.png"\r\nContent-Type: image/png\r\n\r\n').encode()
        multipart += png + f"\r\n--{boundary}--\r\n".encode()
        status, _, body = self.request("POST", "/api/v1/media/admin/upload/brand/music", multipart,
                                      {"Content-Type": f"multipart/form-data; boundary={boundary}"}, csrf=True)
        self.assertEqual(status, 200, body)
        self.assertIn(b'"custom":true', body)
        status, _, body = self.request("GET", "/api/v1/media/admin/brand/music/download")
        self.assertEqual(status, 200)
        self.assertEqual(body, png)
        status, _, body = self.request("DELETE", "/api/v1/media/admin/brand/music", csrf=True)
        self.assertEqual(status, 200, body)
        self.assertIn(b'"custom":false', body)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", required=True)
    parser.add_argument("--database", choices=("sqlite",), required=True)
    parser.add_argument("--redis-url", required=True)



    OPTIONS = parser.parse_args()
    unittest.main(argv=["test_gin_http"], verbosity=2)
