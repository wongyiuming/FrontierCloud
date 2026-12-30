import unittest
from html.parser import HTMLParser
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class KaraokeUiContractTests(unittest.TestCase):
    def test_account_password_inputs_do_not_suggest_credentials(self):
        fields = []

        class PasswordInputs(HTMLParser):
            def handle_starttag(self, tag, attrs):
                field = dict(attrs)
                if tag == "input" and field.get("type") == "password":
                    fields.append(field)

        PasswordInputs().feed((ROOT / "static/media/karaoke.html").read_text(encoding="utf-8"))
        self.assertEqual(fields, [], "Karaoke must delegate credential entry to the public portal")
        template = (ROOT / "static/media/portal.html").read_text(encoding="utf-8")
        PasswordInputs().feed(template)
        portal = (ROOT / "static/js/portal.js").read_text(encoding="utf-8")
        self.assertIn("'password', 'current-password'", portal)
        self.assertIn("'password', 'new-password'", portal)
        self.assertNotRegex(portal, r"input\.defaultValue\s*=")
        for field in fields:
            self.assertFalse(field.get("value"))
            self.assertIn(field.get("placeholder", ""), {"", "密码", "当前密码", "新密码", "确认密码"})
            self.assertIn(field.get("autocomplete"), {"new-password", "current-password"})

    def test_karaoke_defaults_and_fullscreen_contract(self):
        template = (ROOT / "static/media/karaoke.html").read_text(encoding="utf-8")
        ui = (ROOT / "static/js/karaoke-ui.js").read_text(encoding="utf-8")
        shared = (ROOT / "static/js/lyrics-window.js").read_text(encoding="utf-8")
        shared_css = (ROOT / "static/css/lyrics-window.css").read_text(encoding="utf-8")

        self.assertIn('id="voiceValue">30%</output>', template)
        self.assertIn('id="monitorValue">150%</output>', template)
        self.assertIn("voiceGain.value = '30'", ui)
        self.assertIn("monitorGain.value = '150'", ui)
        self.assertIn("voiceValue.textContent = '30%'", ui)
        self.assertIn("monitorValue.textContent = '150%'", ui)
        self.assertIn('/static/js/karaoke-ui.js', template)

        self.assertIn("const OFFSETS = Object.freeze([-3, -2, -1, 0, 1, 2, 3])", shared)
        self.assertIn("grid-template-columns: repeat(3, minmax(0, 1fr))", shared_css)
        self.assertIn(".fullscreen-lyrics.hidden { display: none; }", shared_css)
        self.assertNotIn("document.createElement('style')", shared)
        self.assertIn("renderFullscreenColumns", shared)
        self.assertIn("syncFullscreenLyrics", shared)
        self.assertIn("window.renderFullscreenLyrics = function renderSharedPlayerFullscreenLyrics", shared)
        self.assertIn("const lyricUi = window.FrontierLyricsUI", ui)
        self.assertIn("lyricUi.renderWindow", ui)
        self.assertIn("lyricUi.renderFullscreenColumns", ui)
        self.assertIn("lyricUi.syncFullscreenLyrics", ui)
        self.assertIn("container === overlayLines", ui)
        self.assertIn("/static/css/lyrics-window.css", template)
        self.assertIn('class="fullscreen-lyrics hidden"', template)
        self.assertEqual(template.count('class="fullscreen-lyrics-column"'), 3)
        self.assertNotIn('class="overlay"', template)
        self.assertNotIn("grid-template-columns: repeat(3, minmax(0, 1fr))", ui)
        self.assertNotIn("fullscreen-lyric-line:nth-child", ui)

    def test_local_recording_duration_is_stabilized(self):
        ui = (ROOT / "static/js/karaoke-ui.js").read_text(encoding="utf-8")

        self.assertIn("preview.currentSrc.startsWith('blob:')", ui)
        self.assertIn("Number.isFinite(preview.duration)", ui)
        self.assertIn("preview.currentTime = 1e101", ui)
        self.assertIn("loadedmetadata", ui)


if __name__ == "__main__":
    unittest.main()
