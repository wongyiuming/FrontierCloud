import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


class LyricsUiContractTests(unittest.TestCase):
    def test_audio_and_karaoke_share_seven_line_renderer(self):
        shared = (ROOT / "static/js/lyrics-window.js").read_text(encoding="utf-8")
        audio = (ROOT / "static/media/audio-player.html").read_text(encoding="utf-8")
        karaoke = (ROOT / "static/media/karaoke.html").read_text(encoding="utf-8")
        karaoke_ui = (ROOT / "static/js/karaoke-ui.js").read_text(encoding="utf-8")

        self.assertIn("[-3, -2, -1, 0, 1, 2, 3]", shared)
        self.assertIn("renderWindow", shared)
        self.assertIn("renderFullscreenColumns", shared)
        self.assertIn("window.renderFullscreenLyrics = function renderSharedPlayerFullscreenLyrics", shared)
        self.assertLess(audio.index("{{PLAYER_JS_URL}}"), audio.index("/static/js/lyrics-window.js"))
        self.assertLess(karaoke.index("{{KARAOKE_JS_URL}}"), karaoke.index("/static/js/lyrics-window.js"))
        self.assertLess(karaoke.index("/static/js/lyrics-window.js"), karaoke.index("/static/js/karaoke-ui.js"))
        self.assertIn("FrontierLyricsUI", karaoke_ui)
        self.assertIn("frontier-karaoke-lyrics", karaoke_ui)
        self.assertIn("lyricUi.renderFullscreenColumns", karaoke_ui)
        self.assertIn("/static/css/lyrics-window.css", audio)
        self.assertIn("/static/css/lyrics-window.css", karaoke)
        self.assertNotIn("document.createElement(\'style\')", shared)
        self.assertIn('class="fullscreen-lyrics hidden"', audio)
        self.assertIn('class="fullscreen-lyrics hidden"', karaoke)
        self.assertEqual(audio.count('class="fullscreen-lyrics-column"'), 3)
        self.assertEqual(karaoke.count('class="fullscreen-lyrics-column"'), 3)
        self.assertNotIn("#overlayLines .fullscreen-lyric-line", karaoke_ui)

    def test_default_lyric_is_runtime_generated_and_startup_backfilled(self):
        lyrics = (ROOT / "internal/media/lyrics.go").read_text(encoding="utf-8")
        main = (ROOT / "internal/media/service.go").read_text(encoding="utf-8")
        deletion = (ROOT / "internal/media/delete.go").read_text(encoding="utf-8")

        self.assertIn("const defaultLyric = \"lyrics/default.lrc\"", lyrics)
        self.assertIn(r'const defaultContent = "[00:00.00]建设中，暂无歌词\n"', lyrics)
        self.assertIn("ensureDefaultLyric", lyrics)
        self.assertIn("ensureDefaultLyric", main)
        self.assertIn("defaultLyric", deletion)


if __name__ == "__main__":
    unittest.main()
