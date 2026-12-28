"""Keep hosted CI lightweight, even when acceptance scripts evolve."""
from pathlib import Path
import unittest

from scripts.check_ci_budget import check_workflows, inspect_workflow


class CIBudgetTests(unittest.TestCase):
    def test_all_actual_workflows_fit_budget(self):
        directory = Path(__file__).resolve().parents[1] / ".github/workflows"
        self.assertEqual(check_workflows(directory), [])
        workflow = (directory / "ci.yml").read_text(encoding="utf-8")
        self.assertIn("permissions:\n  contents: read", workflow)
        self.assertIn("\n  source:\n", workflow)
        self.assertIn("\n  go:\n", workflow)
        self.assertEqual(workflow.count("runs-on: ubuntu-latest"), 2)
        self.assertEqual(workflow.count("persist-credentials: false"), 2)
        self.assertIn("on: [push, pull_request, merge_group, workflow_dispatch]", workflow)
        self.assertIn("timeout --signal=TERM --kill-after=5s 150s bash scripts/test-ci-source.sh", workflow)
        source = (directory.parents[1] / "scripts/test-ci-source.sh").read_text(encoding="utf-8")
        self.assertIn("python3 scripts/check_english_comments.py", source.splitlines())
        self.assertIn("go test ", workflow)
        go_mod = (directory.parents[1] / "go.mod").read_text(encoding="utf-8")
        go = next(line.split()[1] for line in go_mod.splitlines() if line.startswith("go "))
        versions = {"go": go, "python": "3.12", "node": "22"}
        for runtime, version in versions.items():
            self.assertIn(f"{runtime}-version: '{version}'", workflow)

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
