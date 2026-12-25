"""Pure admission/layout checks for the real browser driver, without Chromium."""
import ast
import copy
import ipaddress
from pathlib import Path
import re
import stat
import tempfile
import unittest
import urllib.parse


ROOT = Path(__file__).resolve().parents[1]
DRIVER = ROOT / 'tests/media_native_browser.py'
QUEUE = DRIVER.with_name('plain_queue_browser.py')
ALBUM = DRIVER.with_name('plain_media_browser.py')
HELPERS = DRIVER.with_name('media_browser_helpers.py')


def definitions():
    # Extract the actual stdlib admission functions, keeping this source check
    # independent of test-only Playwright and all product application modules.
    namespace = dict(Path=Path, stat=stat, re=re, ipaddress=ipaddress, urllib=urllib)
    for path, names in (
        (DRIVER, {'regular', 'check_geometry', 'check_native_scroll_evidence'}),
        (HELPERS, {'isolated_origin', 'storage_owners', 'stream_path'}),
    ):
        tree = ast.parse(path.read_text(encoding='utf-8'))
        functions = [node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name in names]
        exec(compile(ast.Module(body=functions, type_ignores=[]), str(path), 'exec'), namespace)
    return namespace


class NativeMediaBrowserContractTests(unittest.TestCase):
    def setUp(self):
        self.functions = definitions()

    def test_browser_targets_require_an_explicit_isolated_origin(self):
        origin = self.functions['isolated_origin']
        for value in ('http://127.0.0.1:18080', 'https://127.0.0.1:8443', 'https://business.fixture.test'):
            self.assertEqual(origin(value + '/'), value)
        self.assertEqual(origin('https://127.0.0.1:443'), 'https://127.0.0.1')
        for value in ('', 'https://outside.fixture.test', 'https://site0.fleet.invalid',
                      'http://127.0.0.1:80@outside.fixture.test', 'http://127.0.0.1:80/?query',
                      'https://business.fixture.test/path', 'http://127.0.0.1:65536', 'http://127.0.0.1:0'):
            with self.subTest(value=value), self.assertRaises(ValueError):
                origin(value)

    def test_stream_is_same_origin_and_bound_to_the_catalog_entry(self):
        stream = self.functions['stream_path']
        path = 'music/test file.mp3'
        url = '/api/v1/media/stream?file_path=music%2Ftest+file.mp3'
        self.assertEqual(stream(dict(media_path=path, url=url)), url)
        url += '&resource_id=abc'
        item = dict(media_path=path, resource_id='abc', url=url)
        self.assertEqual(stream(item), url)
        for change in (dict(url='https://outside.fixture.test' + url),
                       dict(url=url + '&file_path=music%2Ftest+file.mp3'),
                       dict(url=url + '&token=unexpected'), dict(resource_id='def'),
                       dict(media_path='music/other.mp3')):
            with self.subTest(change=change), self.assertRaises(ValueError):
                stream({**item, **change})

    def test_fixture_input_is_bounded_and_local(self):
        regular = self.functions['regular']
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / 'audio.mp3'
            source.write_bytes(b'fixture')
            self.assertEqual(regular(source, root, 7), b'fixture')
            for args in ((source, root, 6), (root, root, 32), (source, root / 'other', 100)):
                with self.assertRaises(ValueError):
                    regular(*args)

    def test_fleet_requires_exact_owner_origins_and_transports(self):
        def owner(index):
            host = f's{index}.fixture.test'
            return dict(member_id=f'{index:032x}', ip=f'172.28.0.{index}', host=host,
                        transport='Direct' if index < 3 else 'Relay',
                        origin='https://' + host + (':8443' if index >= 3 else ''))
        fleet = {'direct': [owner(1), owner(2)], 'relay': [owner(3), owner(4)]}
        read = self.functions['storage_owners']
        self.assertEqual(read(fleet), [owner(i) for i in range(1, 5)])
        for change in (dict(origin='https://outside.fixture.test'), dict(transport='Relay'),
                       dict(host='other.fixture.test'), dict(member_id=owner(2)['member_id']),
                       dict(ip=owner(4)['ip'])):
            changed = copy.deepcopy(fleet)
            changed['direct'][0].update(change)
            with self.subTest(change=change), self.assertRaises(ValueError):
                read(changed)

    def test_loopback_or_public_storage_hosts_refused(self):
        for address in ('127.0.0.1', '8.8.8.8', '0.0.0.0', '224.0.0.1', '169.254.11.14'):
            owner = dict(member_id='0' * 32, ip=address, host='s1.fixture.test',
                         transport='Direct', origin='https://s1.fixture.test')
            with self.subTest(address=address), self.assertRaisesRegex(ValueError, 'private Docker bridge'):
                self.functions['storage_owners']({'direct': [owner, {}], 'relay': []})

    def test_geometry_requires_wrapping_without_font_reduction_or_clipping(self):
        valid = dict(before='18px', after='18px', whiteSpace='normal', rows=3, glyphsInside=True,
            glyphsInsidePanel=True, scrollWidth=350, clientWidth=350, scrollHeight=64, clientHeight=64)
        self.functions['check_geometry'](valid)
        for change in (dict(after='14px'), dict(rows=1), dict(glyphsInside=False),
            dict(glyphsInsidePanel=False), dict(scrollWidth=400), dict(scrollHeight=100), dict(whiteSpace='nowrap')):
            with self.subTest(change=change), self.assertRaises(AssertionError):
                self.functions['check_geometry']({**valid, **change})

    def test_browser_fixtures_use_normal_tls_verification(self):
        # The TLS test driver must use normal contexts and an imported actual CA.
        for path in (DRIVER, QUEUE, ALBUM, DRIVER.with_name('artwork_http_cache_browser.py'),
                     DRIVER.with_name('direct_audio_browser_probe.py'), DRIVER.with_name('storage_fleet_browser.py')):
            driver_source = path.read_text(encoding='utf-8')
            tree = ast.parse(driver_source)
            for call in (node for node in ast.walk(tree) if isinstance(node, ast.Call)):
                for keyword in call.keywords:
                    self.assertNotEqual(keyword.arg, 'ignore_https_errors')
            self.assertNotIn('--ignore-certificate-errors', driver_source)

    def test_tall_lyrics_require_both_real_inputs_and_accessible_unchanged_text(self):
        value = dict(before='31px', after='31px', textLength=84, whiteSpace='normal', rows=8,
            glyphsInside=True, glyphsInsidePanel=False, scrollWidth=374, clientWidth=374,
            scrollHeight=292, clientHeight=292)
        start = dict(native_input_count=1, fontSize='31px', textLength=84,
            glyphTop=10, glyphBottom=292, top=10, bottom=208)
        end = dict(native_input_count=1, fontSize='31px', textLength=84,
            glyphTop=-74, glyphBottom=208, top=10, bottom=208)
        inputs = [dict(mechanism=kind, start=copy.deepcopy(start), end=copy.deepcopy(end)) for kind in ('wheel', 'touch')]
        with self.assertRaises(AssertionError):
            self.functions['check_geometry'](value)
        validate = self.functions['check_native_scroll_evidence']
        validate(value, inputs)
        for field, replacement in (('native_input_count', 0), ('native_input_count', True),
            ('fontSize', '20px'), ('textLength', 40), ('glyphTop', -10)):
            changed = copy.deepcopy(inputs)
            changed[0]['start'][field] = replacement
            with self.subTest(field=field, replacement=replacement), self.assertRaises(AssertionError):
                validate(value, changed)
        changed = copy.deepcopy(inputs)
        changed[1]['end']['glyphBottom'] = 240
        with self.assertRaises(AssertionError):
            validate(value, changed)
        with self.assertRaises(AssertionError):
            validate(value, inputs[:1])
        changed = copy.deepcopy(inputs)
        changed[1]['mechanism'] = 'programmatic-scrollTop'
        with self.assertRaises(AssertionError):
            validate(value, changed)

    def test_browser_waits_are_functions_under_the_real_nonce_csp(self):
        tree = ast.parse(DRIVER.read_text(encoding='utf-8'))
        waits = [node for node in ast.walk(tree) if isinstance(node, ast.Call)
                 and isinstance(node.func, ast.Attribute) and node.func.attr == 'wait_for_function']
        self.assertGreater(len(waits), 10)
        for call in waits:
            self.assertIsInstance(call.args[0], ast.Constant)
            self.assertIn('=>', call.args[0].value)


if __name__ == '__main__':
    unittest.main()
