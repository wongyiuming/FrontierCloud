import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
STYLE = (ROOT / "static" / "css" / "player.css").read_text(encoding="utf-8")
LAYOUT = (ROOT / "static" / "js" / "player-layout.js").read_text(encoding="utf-8")


class AudioPlayerResponsiveLayoutTests(unittest.TestCase):
    def test_audio_player_uses_live_viewport_and_idle_sidebar_collapse(self):
        template = (ROOT / "static" / "media" / "audio-player.html").read_text(encoding="utf-8")

        self.assertIn('<link rel="stylesheet" href="{{PLAYER_CSS_URL}}">', template)
        self.assertNotIn('<style', template)
        self.assertIn('id="playerSidebar"', template)
        self.assertIn('id="sidebarToggle"', template)
        self.assertIn('<script src="/static/js/player-layout.js"></script>', template)
        self.assertIn("const PLAYER_SIDEBAR_IDLE_MS = 15000", LAYOUT)
        self.assertIn("window.visualViewport", LAYOUT)
        self.assertIn("ResizeObserver", LAYOUT)
        self.assertIn("--player-sidebar-width", STYLE)
        self.assertIn("--player-viewport-height", STYLE)
        self.assertIn("preferredSidebarWidth", LAYOUT)
        self.assertIn("metrics.ratio >= 1.15", LAYOUT)
        self.assertIn("body.classList.toggle('sidebar-collapsed'", LAYOUT)
        self.assertIn("sidebar.toggleAttribute('inert', collapsed)", LAYOUT)
        self.assertIn("window.setTimeout(() => setCollapsed(true, false), PLAYER_SIDEBAR_IDLE_MS)", LAYOUT)

    def test_desktop_navigation_rail_is_on_the_left(self):
        self.assertRegex(STYLE, r"\.audio-player-page\s*\{[^}]*flex-direction: row-reverse;")
        self.assertNotRegex(STYLE, r"(?m)^\s*\.sidebar-toggle\b")
        self.assertIn("border-right: 1px solid #282828", STYLE)
        self.assertIn("border-right-color: transparent", STYLE)
        self.assertIn("left: 12px", STYLE)
        self.assertIn("right: auto", STYLE)
        self.assertIn("toggle.textContent = collapsed ? '☰' : '‹'", LAYOUT)
        self.assertIn("border-right: 4px solid #3498db", STYLE)

    def test_collapsed_sidebar_gives_layout_width_back_to_player(self):
        template = (ROOT / "static" / "media" / "audio-player.html").read_text(encoding="utf-8")

        self.assertIn(".audio-player-page .player-section {\n    flex: 1 1 auto;", STYLE)
        self.assertIn(".audio-player-page #playerSidebar {\n    flex: 0 0 var(--player-sidebar-width);", STYLE)
        self.assertIn(".audio-player-page.sidebar-collapsed #playerSidebar", STYLE)
        self.assertIn("flex-basis: 0", STYLE)
        self.assertIn("width: 0", STYLE)
        self.assertIn("max-width: 0", STYLE)
        self.assertIn("pointer-events: none", STYLE)
        self.assertIn("position: absolute", STYLE)
        self.assertIn("class=\"sidebar-toggle\"", template)

    def test_player_activity_does_not_force_a_collapsed_sidebar_open(self):
        activity = LAYOUT.split("const noteActivity = () =>", 1)[1].split("toggle.addEventListener", 1)[0]
        self.assertIn("if (wideLayout && !collapsed) scheduleCollapse();", activity)
        self.assertNotIn("setCollapsed(false", activity)
        self.assertIn("document.addEventListener('pointerdown'", LAYOUT)
        self.assertIn("document.addEventListener('wheel'", LAYOUT)
        self.assertIn("document.addEventListener('keydown'", LAYOUT)

    def test_portrait_layout_keeps_existing_stacked_navigation(self):
        self.assertIn("@media (max-width: 700px) and (orientation: portrait)", STYLE)
        self.assertIn(".audio-player-page .sidebar-toggle {\n        display: none;", STYLE)
        self.assertIn("width: 100%", STYLE)
        self.assertIn("border-right: 0", STYLE)
        self.assertIn("pointer-events: auto", STYLE)


if __name__ == "__main__":
    unittest.main()
