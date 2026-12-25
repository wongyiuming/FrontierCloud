from __future__ import annotations

import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


class LyricsFolderAdminUIContractTests(unittest.TestCase):
    def test_folder_upload_and_auto_link_controls_are_wired(self):
        html = (ROOT / "static/media/admin.html").read_text(encoding="utf-8")
        admin = (ROOT / "static/js/admin.js").read_text(encoding="utf-8")
        integrity = (ROOT / "static/js/admin-upload-integrity.js").read_text(encoding="utf-8")

        self.assertIn('id="uploadLyricsFolder"', html)
        self.assertIn('id="lyricsFolderInput"', html)
        self.assertIn('id="lyricsAutoLink"', html)
        self.assertIn("api('/api/v1/media/admin/lyrics/auto-relate'", admin)
        self.assertEqual(admin.count("/api/v1/media/admin/lyrics/auto-relate"), 1)
        self.assertIn("manual: true", admin)
        self.assertIn("['uploadLyricsFolder', 'lyricsFolderInput', true, true]", integrity)
        self.assertIn("relativePaths[index].split('/').slice(0, -1).join('/')", integrity)
        self.assertIn("lyricUpload ? (currentPath.startsWith('lyrics/') ? currentPath : 'lyrics') : currentPath", integrity)
        self.assertIn("[baseFolder, relativeFolder].filter(Boolean).join('/')", integrity)
        self.assertIn("[folder, file.name].filter(Boolean).join('/')", integrity)
        self.assertIn("storage_member_id: destination.member_id, path, sha256: digest", integrity)
        self.assertNotIn("/admin/upload/lyric", integrity)


if __name__ == "__main__":
    unittest.main()
