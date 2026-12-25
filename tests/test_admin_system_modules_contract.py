from pathlib import Path
import unittest

import json


ROOT = Path(__file__).resolve().parents[1]


class AdminSystemModulesContractTests(unittest.TestCase):
    def read(self, path: str) -> str:
        return (ROOT / path).read_text(encoding="utf-8")

    def test_admin_services_cannot_access_the_container_daemon(self):
        for compose in ("docker-compose.yaml", "docker-compose.storage.yaml"):
            value = self.read(compose)
            self.assertNotIn("docker.sock", value)

    def test_expanded_admin_module_owns_the_viewport(self):
        css = self.read("static/css/admin-system-modules.css")
        focus = self.read("static/js/admin-focus.js")
        self.assertIn("min-height: calc(100dvh - 28px)", css)
        self.assertIn("flex-basis: calc(100dvh - 28px)", css)
        self.assertIn("scrollIntoView", focus)

    def test_site_maintenance_is_independently_visible_and_controllable(self):
        api = self.read("internal/httpapi/site.go")
        service = self.read("internal/sitecontrol/service.go")
        client = self.read("static/js/maintenance-admin.js")
        maintenance = json.loads(self.read("protocol/v2/openapi.json"))["paths"]["/api/v1/media/admin/site/maintenance"]
        self.assertIn('group.GET("/maintenance"', api)
        self.assertIn('group.POST("/maintenance"', api)
        self.assertIn("get", maintenance)
        self.assertIn("post", maintenance)
        self.assertIn(".frontiercloud-force-open", service)
        self.assertNotIn("s.agent", service)
        self.assertIn("站点开放状态", client)
        self.assertIn("进入维护", client)
        self.assertIn("结束维护", client)

    def test_all_existing_brand_logo_management_is_preserved(self):
        brand = self.read("static/js/brand-admin.js")
        self.assertIn("前沿娱乐 / 前沿媒体 / 前沿音乐", brand)
        self.assertIn("state.items.map(card)", brand)


if __name__ == "__main__":
    unittest.main()
