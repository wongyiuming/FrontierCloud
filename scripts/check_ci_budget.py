"""Keep hosted checks read-only and confine package writes to the release job."""
from pathlib import Path
import re


HEAVY = re.compile(
    r"test-(?:native-api|go-business|native-default|storage-certificate-containers|browser-security)\.sh"
    r"|docker\s+(?:build|buildx|compose\s+up|push|login)|browser_ui_regression\.py|publish-images\.sh"
    r"|runs-on:\s*.*self-hosted|\bnohup\b"
)

# This checker has no YAML dependency. Only the complete, reviewed job may
# be exempted from the write, dependency and timeout rules below.
PUBLISH_JOB = """
  publish:
    needs: [source, go]
    if: >-
      github.event_name == 'push' && !github.event.deleted &&
      github.repository_id == '1511553285' && github.repository_owner == 'wongyiuming' &&
      needs.source.outputs.release_branch == 'true'
    permissions:
      contents: read
      packages: write
    concurrency:
      group: plain-ghcr
      queue: max
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - uses: actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5 # v4.3.1
        with:
          persist-credentials: false
      - name: Build, publish and verify Web and Nginx
        env:
          GH_TOKEN: ${{ github.token }}
        run: bash scripts/publish-images.sh
"""

BRANCH_CHECK = """    outputs:
      release_branch: ${{ steps.branch.outputs.release_branch }}
    steps:
      # Actions expressions compare strings without regard to case.
      - id: branch
        run: |
          case "$GITHUB_REF" in
            refs/heads/pre-release|refs/heads/main) echo 'release_branch=true' >> "$GITHUB_OUTPUT" ;;
          esac
"""


def inspect_workflow(text: str, name: str) -> list[str]:
    findings = []
    if name == "ci.yml" and text.endswith(PUBLISH_JOB):
        text = text.removesuffix(PUBLISH_JOB)
        if "\npermissions:\n  contents: read\n\njobs:\n" not in text:
            findings.append(f"{name}: explicit read-only workflow permissions required")
        if BRANCH_CHECK not in text.partition("\n  go:\n")[0]:
            findings.append(f"{name}: exact release branch check required")
    jobs = text.split("\njobs:\n", 1)
    if len(jobs) != 2:
        return [f"{name}: jobs block missing"]
    if name == "ci.yml" and re.findall(r"(?m)^  [^\s#].*$", jobs[1]) != ["  source:", "  go:"]:
        findings.append(f"{name}: only source, go and the approved publish job are allowed")
    if re.search(r"\bpermissions\b", jobs[1], re.I) or re.search(
        r"""permissions:\s*write-all|\b[\w-]+['"]?:\s*['"]?write\b|\bsecrets\b|\bgithub\.token\b""", text, re.I
    ):
        findings.append(f"{name}: source checks must be read-only and use no deployment secrets")
    if HEAVY.search(jobs[1]):
        findings.append(f"{name}: run full acceptance on an isolated development host")
    if re.search(r"\bcontinue-on-error\b", jobs[1], re.I):
        findings.append(f"{name}: source and Go failures must block publication")
    blocks = re.split(r"(?m)^  ([a-zA-Z0-9_-]+):\s*$", jobs[1])
    if len(blocks) == 1:
        findings.append(f"{name}: expected at least one source check")
    for index in range(1, len(blocks), 2):
        job, block = blocks[index:index + 2]
        limits = re.findall(r"(?m)^    timeout-minutes:\s*(\d+)\s*$", block)
        maximum = 15 if job == "go" else 3
        if len(limits) != 1 or not 1 <= int(limits[0]) <= maximum:
            findings.append(f"{name}/{job}: explicit timeout-minutes from 1 through {maximum} required")
        if re.search(r"(?m)^    needs:", block):
            findings.append(f"{name}/{job}: serial job chains can exceed the workflow budget")
    return findings


def check_workflows(directory: Path) -> list[str]:
    ci = directory / "ci.yml"
    if not ci.is_file():
        return ["Missing source and Go workflow ci.yml"]
    if list(directory.glob("*.y*ml")) != [ci]:
        return ["Only ci.yml is allowed in the workflows directory"]
    text = ci.read_text(encoding="utf-8")
    if not text.endswith(PUBLISH_JOB):
        return ["ci.yml: missing or modified publish job"]
    return inspect_workflow(text, ci.name)


if __name__ == "__main__":
    issues = check_workflows(Path(__file__).resolve().parents[1] / ".github/workflows")
    if issues:
        raise SystemExit("\n".join(issues))
    print("Hosted source and Go checks passed their time budgets")
