# Development and validation

Read the [architecture](ARCHITECTURE.md) first. This repository maintains
Plain only. Use fresh volumes and separate test identities. Keep deployment
data, certificates, private keys, logs, `.env` files, media samples and the
original repository's history out of this repository. Use placeholder domains
in documentation and examples. When changing behavior, update the affected
interfaces, deployment instructions and regression tests together.

All frontend work MUST use HTML, CSS and native JavaScript. Keep native DOM rendering and Web APIs on every public and administrative page. Do not ship JSX, TSX, frontend frameworks or rendering engines.

The sole exception is optional Rust compiled to WebAssembly for the three
festival scenes on the public authentication and account portal. Forms,
navigation and all other pages remain native. The default lightweight
portal loads no festival code. No third-party scene engine is allowed.

## Documentation and source language

Write engineering documentation, source comments and docstrings in English.
Keep the Chinese interface, required test data and third-party license
attributions intact. Use inline code for literal UI labels and fenced code
blocks for examples. Write the surrounding explanation in English.

Run `python3 scripts/check_english_comments.py` to check tracked files.
The source CI job runs the checker for pushes, pull requests, merge groups
and manual runs. The checker flags Han characters in comments, docstrings
and Markdown prose, including headings. It skips inline code and fenced
code blocks in Markdown.

The hosted source job has a three-minute limit, including 150 seconds for
`scripts/test-ci-source.sh`. Go tests run in parallel in a separate job
with a 15-minute limit. Both checks have read-only repository access.

Only the separate 30-minute publish job can write packages. It requires
both checks to pass on a push to the upstream `pre-release` or `main`
branch. Pull requests, merge groups, forks and manual runs cannot publish.
The job checks the branch head, verifies the Linux amd64 Web and Nginx
images at `sha-<full-commit>`, then updates the branch tags in Nginx-first
order. A superseded run can exit successfully without updating the tags.
Check the published revision and digests before deploying. CI has no
deployment step.

## Local checks

Use a dedicated Linux development host with Go 1.26.12, Python 3.12,
Node.js 22, Bash, Git, Docker and Compose v2. Allow more than 1 GiB of free
space in the test temporary directory. Run permission, mount, file locking
and certificate tests on Linux. Use a disposable Redis instance for tests.
Never point tests at a live Redis instance.

```bash
(
  set -euo pipefail
  bash scripts/test-ci-source.sh
  work=$(mktemp -d "$PWD/.plain-test.XXXXXXXX")
  export TMPDIR="$work"
  cid=$(docker run -d --rm -p 127.0.0.1::6379 redis:7.4.11-alpine)
  trap 'docker stop "$cid" >/dev/null; rm -rf -- "$work"' EXIT
  port=$(docker port "$cid" 6379/tcp | cut -d: -f2)
  export FRONTIERCLOUD_TEST_REDIS_URL="redis://127.0.0.1:$port/14"
  docker compose config --format json >"$work/sqlite.json"
  STORAGE_ENDPOINT=https://storage.example.org SERVER_NAME=storage.example.org docker compose -f docker-compose.storage.yaml config -q
  export FRONTIERCLOUD_TEST_COMPOSE_JSON_DIR="$work"
  CGO_ENABLED=0 go test -p 1 -count=1 -timeout 5m -exec 'sudo --preserve-env=TMPDIR,FRONTIERCLOUD_TEST_REDIS_URL,FRONTIERCLOUD_TEST_COMPOSE_JSON_DIR' ./...
)
```

Start from a clean checkout without a `.env` file. The first run downloads
dependencies. See `scripts/build-fixture-images.sh` and
`scripts/test-storage-certificate-containers.sh` for container builds and
private CA verification.

Limit network fault injection to isolated browsers and test networks.
Exercise local, Direct and Relay reads with different accounts. Check
denials, compare the returned bytes with the originals and verify that
the player makes no media key requests. Record the environment, skipped
tests and gaps in coverage. Keep temporary credentials, build artifacts
and unredacted test logs out of commits.

For changes to public identity, use the [acceptance matrix](docs/portal-acceptance.md)
and run both disabled and enabled portal paths. Build optional scenes with
`sh festival/build.sh` before the enabled tests. Confirm the lightweight
path separately without the optional bundle. Use a disposable same-origin
client and a different browser context for copied-link checks. Never place
usable QR codes, recovery codes, session cookies or transfer URLs in evidence.
