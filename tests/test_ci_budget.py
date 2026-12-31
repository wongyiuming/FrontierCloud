"""Keep source CI lightweight and constrain publication to approved pushes."""
import os
from pathlib import Path
import subprocess
import unittest

from scripts.check_ci_budget import check_workflows, inspect_workflow

ROOT = Path(__file__).resolve().parents[1]
WORKFLOWS = ROOT / ".github/workflows"


class CIBudgetTests(unittest.TestCase):
    def test_all_actual_workflows_fit_budget(self):
        self.assertEqual(check_workflows(WORKFLOWS), [])
        workflow, publish = (WORKFLOWS / "ci.yml").read_text(encoding="utf-8").split("\n  publish:\n")
        self.assertIn("permissions:\n  contents: read", workflow)
        self.assertIn("\n  source:\n", workflow)
        self.assertIn("\n  go:\n", workflow)
        self.assertEqual(workflow.count("runs-on: ubuntu-latest"), 2)
        self.assertEqual(workflow.count("persist-credentials: false"), 2)
        self.assertNotIn("write", workflow)
        self.assertIn("runs-on: ubuntu-latest", publish)
        self.assertIn("persist-credentials: false", publish)
        self.assertIn("needs: [source, go]", publish)
        self.assertIn("contents: read\n      packages: write", publish)
        self.assertIn("on: [push, pull_request, merge_group, workflow_dispatch]", workflow)
        self.assertIn("timeout --signal=TERM --kill-after=5s 150s bash scripts/test-ci-source.sh", workflow)
        source = (ROOT / "scripts/test-ci-source.sh").read_text(encoding="utf-8")
        self.assertIn("python3 scripts/check_english_comments.py", source.splitlines())
        self.assertIn("go test ", workflow)
        go_mod = (ROOT / "go.mod").read_text(encoding="utf-8")
        go = next(line.split()[1] for line in go_mod.splitlines() if line.startswith("go "))
        versions = {"go": go, "python": "3.12", "node": "22"}
        for runtime, version in versions.items():
            self.assertIn(f"{runtime}-version: '{version}'", workflow)

    def test_publish_exception_cannot_be_extended(self):
        workflow = (WORKFLOWS / "ci.yml").read_text(encoding="utf-8")
        self.assertTrue(inspect_workflow(workflow, "other.yml"))
        for original, replacement in (
            ("permissions:\n  contents: read", ""),
            ("  source:", "  extra:\n    timeout-minutes: 3\n  source:"),
            ("  go:", "  go:\n    permissions: {packages: write}"),
            ("  go:", "  go:\n    needs: source"),
            ("  go:", "  go:\n    continue-on-error: true"),
            ("  go:", "  go:\n    run: bash scripts/publish-images.sh"),
            ("refs/heads/main", "refs/heads/*"),
            ("needs: [source, go]", "needs: source"),
            ("'push'", "'pull_request'"),
            ("!github.event.deleted", "true"),
            ("github.repository_id", "github.actor"),
            ("queue: max", "cancel-in-progress: true"),
            ("timeout-minutes: 30", "timeout-minutes: 31"),
            ("packages: write", "packages: write\n      deployments: write"),
            ("github.token", "secrets.PAT"),
            ("bash scripts/publish-images.sh", "docker push arbitrary"),
        ):
            with self.subTest(original=original):
                self.assertIn(original, workflow)
                self.assertTrue(inspect_workflow(workflow.replace(original, replacement), "ci.yml"))

    def test_source_and_go_checks_have_independent_limits(self):
        workflow = "name: CI\njobs:\n  source:\n    timeout-minutes: 3\n  go:\n    timeout-minutes: 15\n"
        self.assertEqual(inspect_workflow(workflow, 'ci.yml'), [])
        for candidate in (workflow.replace(': 3', ': 4'), workflow.replace(': 15', ': 16')):
            self.assertTrue(inspect_workflow(candidate, 'ci.yml'))

    def test_missing_extended_or_dynamic_timeout_fails(self):
        for value in ("", "    timeout-minutes: 65\n", "    timeout-minutes: ${{ inputs.limit }}\n"):
            self.assertTrue(inspect_workflow("name: test\njobs:\n  check:\n" + value, "fixture"))

    def test_credentials_and_write_permissions_are_excluded(self):
        for directive in ('packages: write', 'permissions: write-all', 'TOKEN: ${{ secrets.TEST }}'):
            with self.subTest(directive=directive):
                workflow = "name: test\njobs:\n  check:\n    timeout-minutes: 2\n    " + directive + "\n"
                self.assertTrue(inspect_workflow(workflow, 'source.yml'))

    def test_heavywork_and_chains_cannot_hide_behind_short_timeout(self):
        for step in ("bash scripts/test-native-api.sh", "docker build .", "nohup test &",
                     "bash scripts/test-browser-security.sh", "docker compose up"):
            self.assertTrue(inspect_workflow("name: test\njobs:\n  check:\n    timeout-minutes: 3\n    run: " + step, "fixture"))
        self.assertTrue(inspect_workflow("name: test\njobs:\n  check:\n    timeout-minutes: 3\n    needs: previous\n", "fixture"))


class PublishImageTests(unittest.TestCase):
    sha = "a1" * 20
    registry = "ghcr.io/example/renamed"

    # Shadow every external publishing command. No daemon, credentials or network.
    mocks = r"""
git() { echo "$GITHUB_SHA"; }
gh() {
  if [[ "$2" == --silent && "$*" == "api --silent users/example/packages/container/renamed-$component" ]]; then
    if [[ "$mode" == denied ]]; then return 0; fi
    if [[ "$mode" == bootstrap ]]; then echo 'gh: missing (HTTP 404)' >&2; else echo 'gh: denied (HTTP 403)' >&2; fi
    return 1
  fi
  [[ "$*" == "api repos/$GITHUB_REPOSITORY/git/ref/heads/${GITHUB_REF#refs/heads/} --jq .object.sha" ]] || return 1
  echo "${remote_head:-$GITHUB_SHA}"
}
docker() {
  local component=web
  if [[ "$*" == *-nginx:* ]]; then component=nginx; fi
  case "$1" in
    manifest)
      if [[ "$mode" == reuse ]]; then return 0; fi
      case "$mode" in
        denied|bootstrap|forbidden) echo 'denied: private detail' >&2 ;;
        *) echo "manifest unknown" >&2 ;;
      esac
      return 1 ;;
    image)
      case "$4" in
        *Architecture*)
          if [[ "$mode" == bad_label ]]; then component=wrong; fi
          echo "linux/amd64 https://github.com/$GITHUB_REPOSITORY $GITHUB_SHA $GITHUB_SHA $component" ;;
        *Id*) echo "${id_override:-$component}" ;;
      esac ;;
    login)
      [[ "$*" == "login ghcr.io --username test --password-stdin" && "$(cat)" == "$GH_TOKEN" ]] ;;
    push|pull|build|tag|logout)
      echo "$*"
      if [[ "$mode" == stale && "$1" == push ]]; then remote_head=changed; fi
      if [[ "$mode" == mismatch && "$1" == pull ]]; then id_override=wrong; fi ;;
    *) return 1 ;;
  esac
}
source "$0"
"""

    def publish(self, mode="new", **context):
        env = dict(os.environ, GH_TOKEN="fake-token", GITHUB_ACTOR="test",
                   GITHUB_REPOSITORY="Example/Renamed", GITHUB_SHA=self.sha,
                   GITHUB_EVENT_NAME="push", GITHUB_REF="refs/heads/pre-release", mode=mode)
        env.update(context)
        return subprocess.run(["bash", "-c", self.mocks, "scripts/publish-images.sh"],
                              cwd=ROOT, env=env, text=True, capture_output=True, timeout=10)

    def test_both_images_are_verified_before_advancing_branch(self):
        result = self.publish()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("fake-token", result.stdout + result.stderr)
        for file in ("Dockerfile", "nginx/Dockerfile"):
            self.assertIn(f"--file {file} --build-arg REVISION={self.sha}", result.stdout)
        self.assertEqual(result.stdout.count("build --platform linux/amd64"), 2)
        self.assertEqual(result.stdout.count("--label org.opencontainers.image.source=https://github.com/Example/Renamed"), 2)
        self.assertEqual(result.stdout.count(f"--label org.opencontainers.image.revision={self.sha}"), 2)
        operations = [line for line in result.stdout.splitlines() if line.startswith(("push ", "pull "))]
        self.assertEqual(operations, [
            f"{action} {self.registry}-{component}:{tag}"
            for tag in (f"sha-{self.sha}", "pre-release")
            for component in ("nginx", "web") for action in ("push", "pull")
        ])

    def test_existing_revision_is_reused_for_main(self):
        result = self.publish("reuse", GITHUB_REF="refs/heads/main")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("build ", result.stdout)
        for component in ("nginx", "web"):
            self.assertNotIn(f"push {self.registry}-{component}:sha-", result.stdout)
            self.assertIn(f"push {self.registry}-{component}:main", result.stdout)

    def test_first_push_requires_missing_package_when_inspection_is_denied(self):
        for mode in ("bootstrap", "denied", "forbidden"):
            with self.subTest(mode=mode):
                result = self.publish(mode)
                self.assertEqual(result.returncode == 0, mode == "bootstrap", result.stderr)
                self.assertNotIn("private detail", result.stdout + result.stderr)
                if mode == "bootstrap":
                    self.assertIn(f"push {self.registry}-web:pre-release", result.stdout)
                else:
                    self.assertNotIn("build ", result.stdout)
                    self.assertNotIn("push ", result.stdout)

    def test_stale_or_invalid_images_do_not_advance_branch(self):
        for mode in ("stale", "bad_label", "mismatch"):
            with self.subTest(mode=mode):
                result = self.publish(mode)
                self.assertEqual(result.returncode == 0, mode == "stale", result.stderr)
                self.assertNotIn(":pre-release", result.stdout)

    def test_untrusted_context_fails_before_building(self):
        for context in (dict(GITHUB_EVENT_NAME="pull_request"), dict(GITHUB_REF="refs/heads/MAIN"),
                        dict(GITHUB_REF="refs/heads/dev"), dict(GITHUB_SHA=self.sha.upper())):
            with self.subTest(context=context):
                result = self.publish(**context)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, "")
