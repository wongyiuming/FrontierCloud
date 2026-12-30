"""Four disposable storage projects for scripts/test-browser-security.sh.

The parent owns the CA, mock host status, Master and working directory. Only
the four storage web containers join its bridge, with distinct DNS aliases.
"""
import argparse
import http.client
import ipaddress
import json
import os
from pathlib import Path
import re
import signal
import socket
import ssl
import subprocess
import sys
import time
from http.cookies import SimpleCookie
from urllib.parse import urlencode
import uuid


ROOT = Path(__file__).resolve().parents[1]
MASTER = "business.fixture.test"
ADMIN = "/api/v1/media/admin"
NODES = ("s1", "s2", "s3", "s4")


class FleetError(Exception):
    """Only fixed diagnostics, never response bodies, keys or pairing data."""


def require(ok, message):
    if not ok:
        raise FleetError(message)


def run(*args, env=None, timeout=120):
    proc = subprocess.run(args, env=env, stdin=subprocess.DEVNULL, capture_output=True,
                          text=True, timeout=timeout)
    require(proc.returncode == 0, f"{args[0]} {args[1]} failed (exit {proc.returncode})")
    return proc.stdout.strip()


def save(path, value):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(value, indent=2) + "\n")
    tmp.replace(path)


def container(project, service):
    cid = run("docker", "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project=" + project,
              "--filter", "label=com.docker.compose.service=" + service)
    require(re.fullmatch("[a-f0-9]{64}", cid), f"expected one {service} for {project}")
    return cid


def bridge_ip(cid, network):
    networks = json.loads(run("docker", "inspect", "--format", "{{json .NetworkSettings.Networks}}", cid))
    ip = ipaddress.IPv4Address(networks[network]["IPAddress"])
    require(ip.is_private and not (ip.is_loopback or ip.is_link_local or ip.is_unspecified),
            "expected a private Docker bridge address")
    return str(ip)


class Master:
    def __init__(self, work, project, token):
        network = project + "_default"
        info = json.loads(run("docker", "network", "inspect", network))[0]
        require(info["Internal"] and info["Driver"] == "bridge"
                and info["Labels"]["com.docker.compose.project"] == project, "parent bridge is not isolated")
        self.ip = bridge_ip(container(project, "nginx"), network)
        self.tls = ssl.create_default_context(cafile=str(work / "ca.pem"))
        self.cookies = SimpleCookie()
        self.call("/elevate", urlencode({"token": token}).encode())
        require("__Host-admin_session" in self.cookies and "__Host-admin-csrf" in self.cookies,
                "Master did not issue Admin session and CSRF cookies")

    def call(self, route, body=None):
        headers = {"Origin": "https://" + MASTER}
        if self.cookies:
            headers["Cookie"] = "; ".join(k + "=" + v.value for k, v in self.cookies.items())
            headers["X-CSRF-Token"] = self.cookies["__Host-admin-csrf"].value
        if body is not None:
            if isinstance(body, bytes):
                headers["Content-Type"] = "application/x-www-form-urlencoded"
            else:
                headers["Content-Type"] = "application/json"
                body = json.dumps(body).encode()
        # Dial only the inspected parent Nginx IP. Preserve TLS verification,
        # SNI and the exact HTTP authority without using DNS or a proxy.
        conn = http.client.HTTPSConnection(MASTER, timeout=30, context=self.tls)
        try:
            with socket.create_connection((self.ip, 443), timeout=30) as sock:
                conn.sock = self.tls.wrap_socket(sock, server_hostname=MASTER)
                conn.request("GET" if body is None else "POST", ADMIN + route, body, headers)
                reply = conn.getresponse()
                require(reply.status == 200, f"Master {route} returned HTTP {reply.status}")
                for value in reply.headers.get_all("Set-Cookie", []):
                    self.cookies.load(value)
                return json.loads(reply.read())
        finally:
            conn.close()

    def pair(self, cid, endpoint, profile):
        package = json.loads(run("docker", "exec", cid, "/app/frontiercloud", "storage-pair"))
        payload = package["payload"]
        require(payload["endpoint"] == endpoint and payload["storage_transport"] == profile
                and re.fullmatch("[a-f0-9]{32}", payload["node_id"]), "unexpected storage identity")
        rid = self.call("/nodes/pair", {"package": package})["relationship_id"]
        require(re.fullmatch("[a-f0-9]{32}", rid), "invalid relationship id")
        self.call("/nodes/" + rid + "/resources", {"storage_enabled": True, "storage_capacity_gib": 1})
        return payload["node_id"]

    def await_admission(self, fleet):
        # Fresh bootstrap applies the signed deployment profile on heartbeat.
        # The actual Admin upload picker must independently admit every owner.
        deadline = time.monotonic() + 150
        while True:
            policies = {p["member_id"]: p for p in self.call("/nodes/public-routing")["native_transport_policies"]}
            writable = {d["member_id"]: d["transport"] for d in self.call("/storage-pool")["upload_destinations"]
                        if d["writable"]}
            pending = []
            for members in fleet.values():
                for item in members:
                    member, mode = item["member_id"], item["transport"]
                    p = policies.get(member, {})
                    if not (p.get("state") == "applied" and p["revision"] > 0
                            and mode == p["configured_transport"] == p["applied_transport"]
                            == p["effective_transport"] == writable.get(member)
                            and p.get("applied_origin", "") == (item["origin"] if mode == "Direct" else "")):
                        pending.append(item["host"] + "/" + p.get("state", "missing"))
            if not pending:
                return
            require(time.monotonic() < deadline, "storage admission timeout " + ", ".join(pending))
            time.sleep(3)


def certificates(work, case, host):
    key, csr, cert = case / "key.pem", case / "request.pem", case / "cert.pem"
    run("openssl", "req", "-new", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1",
        "-nodes", "-keyout", key, "-out", csr, "-subj", "/CN=" + host)
    extensions = case / "extensions"
    extensions.write_text(f"subjectAltName=DNS:{host}\nbasicConstraints=critical,CA:FALSE\n"
                          "keyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\n")
    run("openssl", "x509", "-req", "-in", csr, "-CA", work / "ca.pem", "-CAkey", work / "ca.key",
        "-set_serial", "0x" + uuid.uuid4().hex, "-days", "1", "-extfile", extensions, "-out", cert)
    generation = uuid.uuid4().hex
    for name in ("private", "published"):
        directory = case / name
        current = directory / generation
        current.mkdir(parents=True)
        for folder in (directory, current):
            os.chown(folder, 0, 10001)
            folder.chmod(0o750)
        for src, dest in ((cert, "fullchain.pem"), (key, "privkey.pem")):
            (current / dest).write_bytes(src.read_bytes())
        save(directory / "current.json", {"generation": generation})
        for path in (current / "privkey.pem", current / "fullchain.pem", directory / "current.json"):
            os.chown(path, 0, 10001)
            path.chmod(0o640)
    key.unlink()


class Storage:
    def __init__(self, work, project, name):
        self.work = work
        self.case = work / name
        self.config = self.case / "compose.json"
        self.project = project + "-" + name
        self.network = project + "_default"
        self.host = name + ".fixture.test"
        self.profile = "direct" if name in NODES[:2] else "relay"
        self.port = "443" if self.profile == "direct" else "8443"
        self.origin = "https://" + self.host + ("" if self.port == "443" else ":" + self.port)

    def compose(self, *args, config=None, env=None):
        return run("docker", "compose", "--project-directory", self.case, "--env-file", "/dev/null",
                   "-p", self.project, "-f", config or self.config, *args, env=env, timeout=180)

    def prepare(self, revision):
        self.case.mkdir()
        certificates(self.work, self.case, self.host)
        env = dict(os.environ, COMPOSE_PROJECT_NAME=self.project, DATA_DIRECTORY=str(self.case / "data"),
                   SERVER_NAME=self.host, STORAGE_TRANSPORT=self.profile, STORAGE_ENDPOINT=self.origin,
                   STORAGE_PORT=self.port, TLS_ENABLED="true", DB_TYPE="sqlite")
        model = json.loads(self.compose("config", "--format", "json",
                                        config=ROOT / "docker-compose.storage.yaml", env=env))
        services = model["services"]
        del services["web"]["depends_on"]["host-port-monitor"]
        del services["host-port-monitor"]
        model["networks"]["default"]["internal"] = True
        agent = services["certificate-agent"]
        del agent["network_mode"]
        agent["networks"] = {"default": None}
        agent["entrypoint"] = ["/certificate.test"]
        agent["command"] = ["-test.run=^TestCertificateFleetObserver$", "-test.timeout=30m"]
        agent["environment"].update(FRONTIERCLOUD_TEST_CERTIFICATE_FLEET_HOST=self.host,
                                    FRONTIERCLOUD_TEST_CERTIFICATE_FLEET_PROFILE=self.profile,
                                    FRONTIERCLOUD_TEST_CERTIFICATE_FLEET_SERVING="web:" + self.port)
        agent["volumes"].extend([f"{self.work}/ca.pem:/certs/ca.pem:ro",
                                 f"{self.work}/certificate.test:/certificate.test:ro"])
        web = services["web"]
        del web["ports"]
        web.update(cpus="0.5", mem_limit="160m", memswap_limit="160m")
        web["environment"].update(GOMAXPROCS="1", GOMEMLIMIT="96MiB", SSL_CERT_FILE="/certs/ca.pem")
        if self.host == "s1.fixture.test":
            web["environment"]["FOLLOWER_INGRESS_ORIGIN"] = self.origin
        web["volumes"].append(f"{self.work}/ca.pem:/certs/ca.pem:ro")
        targets = {"/var/lib/frontiercloud-certificate": "private", "/run/frontiercloud-tls": "published",
                   "/run/frontiercloud-host-security": "../monitor"}
        for service in services.values():
            service.pop("build", None)
            service.update(image="frontiercloud-plain-test-web:" + revision, restart="no")
            for i, mount in enumerate(service.get("volumes", [])):
                if isinstance(mount, dict) and mount["target"] in targets:
                    path = (self.case / targets[mount["target"]]).resolve()
                    service["volumes"][i] = f"{path}:{mount['target']}" + (":ro" if service is web else "")
        save(self.config, model)
        rendered = json.loads(self.compose("config", "--format", "json"))
        require(all(n.get("internal") for n in rendered["networks"].values()), "non-private storage network")
        for service in rendered["services"].values():
            require(not service.get("ports") and not service.get("privileged")
                    and not service.get("network_mode") and "NET_ADMIN" not in service.get("cap_add", []),
                    "unexpected storage host access")

    def up(self, master, revision):
        self.prepare(revision)
        self.compose("up", "-d", "--no-build", "--pull", "never", "--wait", "--wait-timeout", "120", "web")
        cid = container(self.project, "web")
        run("docker", "network", "connect", "--alias", self.host, self.network, cid)
        ip = bridge_ip(cid, self.network)
        member = master.pair(cid, self.origin, self.profile)
        return dict(member_id=member, host=self.host, origin=self.origin, transport=self.profile.title(), ip=ip)

    def down(self):
        if not self.config.exists():
            return
        self.compose("down", "--volumes", "--remove-orphans", "--timeout", "10")
        for kind in ("container", "network", "volume"):
            remaining = run("docker", kind, "ls", "-q", *(["-a"] if kind == "container" else []),
                            "--filter", "label=com.docker.compose.project=" + self.project)
            require(not remaining, f"residual storage {kind} in {self.project}")

    def switch(self, start, public):
        fleet = json.loads(public.read_text())
        first = fleet[self.profile][0]
        require(first["host"] == self.host, "unexpected fault target")
        cid = container(self.project, "web")
        if not start:
            run("docker", "stop", "--time", "10", cid)
            return
        run("docker", "start", cid)
        deadline = time.monotonic() + 90
        while run("docker", "inspect", "--format", "{{.State.Health.Status}}", cid) != "healthy":
            require(time.monotonic() < deadline, self.host + " storage restart timed out")
            time.sleep(1)
        first["ip"] = bridge_ip(cid, self.network)
        save(public, fleet)


def cleanup(nodes):
    failed = []
    for node in reversed(nodes):
        try:
            node.down()
        except Exception:
            failed.append(node.host)
    require(not failed, "storage cleanup incomplete for " + ", ".join(failed))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("up", "down", "verify", "stop-direct", "start-direct",
                                            "stop-relay", "start-relay"))
    command = parser.parse_args().command
    os.umask(0o077)
    token = os.environ.pop("ADMIN_KEY", "")
    project = os.environ["COMPOSE_PROJECT_NAME"]
    work = Path(os.environ["FRONTIERCLOUD_TEST_WORK"])
    require(re.fullmatch(r"fc-browser-security-[a-f0-9-]{36}", project)
            and re.fullmatch(r"/var/tmp/fc-browser-security-[a-zA-Z0-9]{8}", str(work))
            and work.is_dir() and work.resolve() == work, "expected a disposable browser project")
    public = work / "fleet-public.json"
    nodes = [Storage(work, project, name) for name in NODES]
    if command == "down":
        cleanup(nodes)
    elif command == "up":
        revision = os.environ["FRONTIERCLOUD_REVISION"]
        require(token and re.fullmatch("local|[0-9a-f]{40}", revision), "missing fixture token or revision")
        master = Master(work, project, token)
        fleet = {"direct": [], "relay": []}
        try:
            for node in nodes:
                print("Starting isolated storage", node.host, file=sys.stderr, flush=True)
                fleet[node.profile].append(node.up(master, revision))
            master.await_admission(fleet)
            save(public, fleet)
            save(work / "storage-containers.json", [container(n.project, "web") for n in nodes])
        except BaseException:
            cleanup(nodes)
            raise
    elif command == "verify":
        require(json.loads((work / "storage-containers.json").read_text()) ==
                [container(n.project, "web") for n in nodes], "Master recreation replaced a storage container")
        Master(work, project, token).await_admission(json.loads(public.read_text()))
        print("PASS: original storage containers, owner identities and policies after Master recreation")
    else:
        action, profile = command.split("-")
        next(n for n in nodes if n.profile == profile).switch(action == "start", public)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    try:
        main()
    except FleetError as error:
        sys.exit(str(error))
    except Exception as error:
        sys.exit("Storage fixture failed (" + type(error).__name__ + ")")
