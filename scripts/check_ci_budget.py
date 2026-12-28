"""Check that hosted source checks stay short and read-only."""
from pathlib import Path
import re


HEAVY = re.compile(
    r"test-(?:native-api|go-business|native-default|storage-certificate-containers|browser-security)\.sh"
    r"|docker\s+(?:build|buildx|compose\s+up|push|login)|browser_ui_regression\.py"
    r"|runs-on:\s*.*self-hosted|\bnohup\b"
)


def inspect_workflow(text: str, name: str) -> list[str]:
    findings = []
    jobs = text.split("\njobs:\n", 1)
    if len(jobs) != 2:
        return [f"{name}: jobs block missing"]
    if re.search(r"permissions:\s*write-all|\b[\w-]+:\s*write\b|\bsecrets\.", text):
        findings.append(f"{name}: source checks must be read-only and use no deployment secrets")
    if HEAVY.search(jobs[1]):
        findings.append(f"{name}: run full acceptance on an isolated development host")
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
    if not (directory / "ci.yml").is_file():
        return ["Missing source and Go workflow ci.yml"]
    return [finding for path in sorted(directory.glob("*.y*ml"))
            for finding in inspect_workflow(path.read_text(encoding="utf-8"), path.name)]


if __name__ == "__main__":
    issues = check_workflows(Path(__file__).resolve().parents[1] / ".github/workflows")
    if issues:
        raise SystemExit("\n".join(issues))
    print("Hosted source and Go checks passed their time budgets")
