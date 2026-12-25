"""Count current test definitions independently from recorded pass events."""
from __future__ import annotations

import ast
import json
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[1]


def methods(source: str) -> list[str]:
    tree = ast.parse(source)
    class_methods = [f"{node.name}.{child.name}" for node in ast.walk(tree)
            if isinstance(node, ast.ClassDef) for child in node.body
            if isinstance(child, (ast.FunctionDef, ast.AsyncFunctionDef))
            and child.name.startswith("test_")]
    return class_methods + [node.name for node in tree.body
                            if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef))
                            and node.name.startswith("test_")]


def inventory() -> dict:
    python = {p.relative_to(ROOT).as_posix(): methods(p.read_text(encoding="utf-8"))
              for p in sorted((ROOT / "tests").glob("test_*.py"))}
    go = {p.relative_to(ROOT).as_posix(): re.findall(
        r"(?m)^func (Test\w+)\(t \*testing\.T\)", p.read_text(encoding="utf-8"))
        for directory in ("cmd", "internal") for p in sorted((ROOT / directory).rglob("*_test.go"))}
    return {"definition_counts_only": True, "python": python, "go": go,
            "python_files": len(python), "go_files": len(go),
            "python_definitions": sum(map(len, python.values())),
            "python_class_methods": sum("." in name for names in python.values() for name in names),
            "python_module_functions": sum("." not in name for names in python.values() for name in names),
            "go_top_level_tests": sum(map(len, go.values())),
            "js_smoke": [p.relative_to(ROOT).as_posix() for p in sorted((ROOT / "tests").glob("*smoke.mjs"))]}


if __name__ == "__main__":
    print(json.dumps(inventory(), ensure_ascii=False, indent=2))
