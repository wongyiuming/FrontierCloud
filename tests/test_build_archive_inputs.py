"""Every copied build input must also be in the offline source snapshot."""
import fnmatch
from pathlib import Path
import re
import shlex
import tarfile
import tempfile
import unittest

from scripts.offline_build import write_source

ROOT = Path(__file__).resolve().parents[1]


class ArchivedBuildInputs(unittest.TestCase):
    def test_all_native_build_stages_have_copy_inputs(self):
        with tempfile.TemporaryDirectory() as directory:
            archive = Path(directory) / "source.tar"
            write_source(ROOT, archive)
            self.assert_copy_inputs(archive)

    def assert_copy_inputs(self, capture):
        with tarfile.open(capture) as archive:
            names = set(archive.getnames())
            for filename in ('Dockerfile', 'Dockerfile.gin', 'nginx/Dockerfile'):
                content = archive.extractfile(filename).read().decode()
                for line in content.replace('\\\n', ' ').splitlines():
                    if not re.match(r'(?i)^(?:FROM|COPY)\s', line.strip()):
                        continue
                    parts = shlex.split(line.strip())
                    if not parts:
                        continue
                    if parts[0].upper() != 'COPY' or any(part.startswith('--from=') for part in parts):
                        continue
                    for source in (part for part in parts[1:-1] if not part.startswith('--')):
                        source = source.removeprefix('./').rstrip('/')
                        self.assertTrue(any(fnmatch.fnmatch(name, source) or name.startswith(source + '/')
                                            for name in names), (filename, source))
            self.assertIn('cmd/frontiercloud-host-security/main_linux.go', names)
            self.assertIn('internal/search/data/pinyin.json.gz', names)
            self.assertNotIn('.env', names)
            self.assertFalse(any(name.startswith(('.git/', 'data/', 'plain-data/', 'plain-storage-data/')) for name in names))
