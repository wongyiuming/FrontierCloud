"""Keep engineering prose in English and allow localized UI text and examples."""
from pathlib import Path
import tempfile
import unittest

from scripts.check_english_comments import python_violations, text_violations


class SourceComments(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)

    def findings(self, name, content):
        path = self.root / name
        path.write_text(content, encoding="utf-8")
        check = python_violations if path.suffix == ".py" else text_violations
        return [number for number, _ in check(path)]

    def test_english_markdown_headings_and_prose(self):
        for name in ("README.md", "ARCHITECTURE.md", "CONTRIBUTING.md", "manual.md"):
            with self.subTest(name=name):
                self.assertEqual(self.findings(name, "# 操作手册\n部署步骤"), [1, 2])

    def test_markdown_code_examples_preserve_localized_data(self):
        for fence in ("```", "~~~"):
            with self.subTest(fence=fence):
                guide = (
                    "Select `中文界面`.\n"
                    f"{fence}js\n"
                    'const title = "中文界面";\n'
                    f"{fence}\n"
                    "部署步骤 `中文界面`"
                )
                self.assertEqual(self.findings("manual.md", guide), [5])

    def test_localized_ui_literals(self):
        self.assertEqual(self.findings("ui.js", 'const title = "中文界面" + "//说明";'), [])
        self.assertEqual(self.findings("page.html", "<h1>中文界面</h1>"), [])
        go = "const page = `\n// 这里是示例数据\n` // 中文注释"
        self.assertEqual(self.findings("page.go", go), [3])

    def test_comments_in_sources_and_container_configuration(self):
        for name in ("app.go", "ui.js", "check.mjs", "check.cjs"):
            with self.subTest(name=name):
                self.assertEqual(self.findings(name, "code // 中文注释"), [1])
        for name in ("script.sh", "edge.conf", "docker-compose.yaml", ".env.storage.example",
                     "Dockerfile", "Dockerfile.gin", "browser.Dockerfile", "render.awk"):
            with self.subTest(name=name):
                self.assertEqual(self.findings(name, "# 中文注释"), [1])
        self.assertEqual(self.findings("page.html", "<!-- 中文注释 -->"), [1])
        self.assertEqual(self.findings("page.css", "/* 中文注释 */"), [1])
        self.assertEqual(self.findings("test.py", '"""中文文档字符串"""\nvalue = "中文" # 注释'), [2, 1])
