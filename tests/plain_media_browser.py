"""Real Chromium media acceptance against a fresh, isolated TLS fixture."""
import argparse
import base64
import hashlib
import io
import json
import os
from pathlib import Path
import re
from urllib.parse import urlencode, urljoin
import zipfile

from playwright.sync_api import sync_playwright

from browser_public_account import check_sign_out, sign_in

from media_native_browser import exercise_lyrics_and_karaoke
from media_browser_helpers import choose_files, delete_file, post, stream_path, wait_for_target


def download(admin, guest, paths):
    plan = post(admin, 'download/plan', {'paths': paths})['plan']
    assert re.fullmatch('[0-9a-f]{32}', plan)
    url = urljoin(admin.url, '/api/v1/media/admin/download/bytes?plan=' + plan)
    assert guest.request.get(url, max_redirects=0).status in (401, 403)
    response = admin.context.request.get(url, max_redirects=0)
    assert response.status == 200 and 'attachment' in response.headers['content-disposition']
    assert admin.context.request.get(url, max_redirects=0).status == 404
    return response.body()


def upload(admin, args):
    admin.goto(args.base_url + '/api/v1/media/admin/', wait_until='networkidle')
    admin.locator('.admin-module[data-admin-module="media"] .module-heading').click()
    admin.wait_for_function('() => uploadPoolReady')
    pool = admin.evaluate('() => refreshUploadSiteTypes()')
    destinations = pool['upload_destinations']
    primary, = [item for item in destinations if item['site_type'] == 'primary' and item['writable']]
    if args.require_direct:
        assert any(item['site_type'] == 'direct' and item['writable'] for item in destinations)
    assert admin.locator('#uploadSiteType').input_value() == '' and admin.locator('#uploadFolder').is_disabled()
    admin.locator('#uploadSiteType').select_option(primary['member_id'])
    admin.locator('.tree-row[data-path="music"]').dblclick()
    admin.wait_for_function("() => currentPath === 'music'")
    choose_files(admin, '#uploadFolder', str(args.fixtures / 'plain-fixture'), 2)
    admin.locator('.tree-row[data-path="music/plain-fixture"]').dblclick()
    admin.locator('.tree-row[data-path="music/plain-fixture/01-first.mp3"]').wait_for()
    admin.wait_for_function("() => document.querySelectorAll('.media-site-badge.site-primary').length === 2")
    assert admin.locator('.media-site-badge').all_text_contents() == ['主站', '主站']
    choose_files(admin, '#uploadFiles', str(args.fixtures / 'silence.wav'), 1)
    choose_files(admin, '#uploadLyrics', str(args.fixtures / 'plain-lyrics.lrc'), 1)
    admin.evaluate("async()=>{currentPath='vido';clearMediaSelection();await renderTree()}")
    choose_files(admin, '#uploadFolder', str(args.fixtures / 'plain-video'), 1)
    post(admin, 'lyrics/relations', {'origin_kind': 'lyric', 'origin_path': 'lyrics/plain-lyrics.lrc',
                                     'linked_paths': ['music/plain-fixture/01-first.mp3'], 'unlinked_paths': []})


def check_portal_assets(admin, browser, base):
    """Exercise the real Nginx locations, version, MIME, CSP and shutdown."""
    route = 'site/festival-renderer'
    endpoint = base + '/api/v1/media/admin/' + route
    choice = admin.context.request.get(endpoint).json()
    assert choice['assets_ready'] and not choice['enabled'] and not choice['effective']
    guest = browser.new_context(reduced_motion='reduce')
    try:
        for name in ('/static/media/admin.html', '/static/%6dedia/audio-player.html',
                     '/static/media/portal.html', '/static/festival/manifest.json'):
            assert guest.request.get(base + name, max_redirects=0).status == 404
        for method in ('GET', 'HEAD'):
            result = guest.request.fetch(base + '/api/v1/media/stream?file_path=music/plain-fixture/01-first.mp3',
                                         headers={'Range': 'bytes=0-7', 'If-None-Match': '*'},
                                         method=method, max_redirects=0)
            assert result.status == 401 and 'no-store' in result.headers['cache-control']
            assert not {'location', 'etag', 'content-range'}.intersection(result.headers)
            if method == 'HEAD':
                assert not result.body()
        page = guest.new_page()
        received = []
        page.on('request', lambda r: received.append(r.url) if '/static/festival/' in r.url else None)
        page.add_init_script("window.blocked=[]; document.addEventListener('securitypolicyviolation',e=>blocked.push(e.effectiveDirective))")
        page.goto(base + '/auth', wait_until='networkidle')
        assert not received and not page.locator('#portal-scene *').count()
        state = post(admin, route, {'enabled': True, 'revision': choice['revision']})
        assert state['effective']
        page.reload(wait_until='networkidle')
        page.locator('#portal-scene img').evaluate('img => img.decode()')
        assert page.evaluate('window.blocked') == []
        manifest_url, = [url for url in received if '/manifest.json?' in url]
        manifest = guest.request.get(manifest_url)
        assert manifest.status == 200 and manifest_url.endswith(hashlib.sha256(manifest.body()).hexdigest()[:16])
        files = manifest.json()['files']
        scenes = {theme + ext for theme in ('christmas', 'ice', 'pelican') for ext in ('.wasm', '.webp')}
        assert files.keys() == scenes | {'worker.js', 'portal.js', 'render.js', 'festival.css'}
        for name, digest in files.items():
            url = base + '/static/festival/' + name + '?v=' + digest[:16]
            response = guest.request.get(url)
            assert response.status == 200 and hashlib.sha256(response.body()).hexdigest() == digest
            if name.endswith('.wasm'):
                assert response.headers['content-type'].split(';')[0] == 'application/wasm'
            assert guest.request.get(url + '0').status == 404
        assert not post(admin, route, {'enabled': False, 'revision': state['revision']})['effective']
        assert guest.request.get(manifest_url).status == 404
        received.clear()
        page.reload(wait_until='networkidle')
        assert not received and not page.locator('#portal-scene *').count()
        print('PASS: HTTPS anonymous denials, template aliases, enabled package digests and cold/hot off')
    finally:
        guest.close()


def check_video(admin, context, base):
    page = context.new_page()
    page.goto(base + '/api/v1/media/video/category?path=vido%2Fplain-video', wait_until='domcontentloaded')
    page.wait_for_function('() => typeof art !== "undefined" && art && art.video.currentTime > 0.05')
    assert page.evaluate("new URL(art.video.src).pathname === '/api/v1/media/stream' && !art.video.error")
    page.evaluate('art.currentTime=4')
    page.wait_for_function('() => art.currentTime >= 4 && art.currentTime < 6')
    assert page.evaluate('window.cspViolations') == []
    before = page.evaluate('currentMediaList[0]')
    assert stream_path(before)
    result = post(admin, 'directory/rename', {'path': 'vido/plain-video', 'new_name': 'renamed-video'})
    assert result['new_path'] == 'vido/renamed-video'
    page.goto(base + '/api/v1/media/video/category?path=vido%2Frenamed-video', wait_until='domcontentloaded')
    page.wait_for_function('() => typeof art !== "undefined" && art && art.video.currentTime > 0.05')
    after = page.evaluate('currentMediaList[0]')
    assert after['media_path'] == 'vido/renamed-video/clip.mp4' and stream_path(after)
    assert after['media_id'] == before['media_id'] and after.get('resource_id') == before.get('resource_id')
    delete_file(admin, after['media_path'])
    denied = page.evaluate("""async () => {
        const response = await fetch(currentMediaList[0].url, {cache:'no-store', headers:{Range:'bytes=0-43'}});
        return response.status;
    }""")
    assert denied in (403, 404), 'deleted object must refuse a new read'
    page.close()


def check_audio(context, args, expected):
    player = context.new_page()
    player.goto(args.base_url + '/api/v1/media/music/category?path=music%2Fplain-fixture',
                wait_until='domcontentloaded')
    player.wait_for_function('() => typeof art !== "undefined" && art && art.currentTime > 0.05 && window.frontierCloudContinuousAudio?.status().active_segment')
    entries = player.evaluate('currentMediaList')
    assert all(stream_path(item) for item in entries)
    first = entries[0]
    assert first['media_path'] == 'music/plain-fixture/01-first.mp3' and first['has_lyrics']
    assert first['size_bytes'] == len(expected) > 1048619
    for start, end, header in [(1048541, 1048619, 'bytes=1048541-1048619'),
                               (len(expected) - 23, len(expected) - 1, 'bytes=-23')]:
        result = player.evaluate("""async header => {
            const response = await fetch(currentMediaList[0].url, {credentials:'same-origin',headers:{Range:header}});
            if (response.status !== 206) throw new Error('expected a partial response');
            return {range:response.headers.get('Content-Range'),bytes:[...new Uint8Array(await response.arrayBuffer())]};
        }""", header)
        assert result['range'] == f'bytes {start}-{end}/{len(expected)}'
        assert bytes(result['bytes']) == expected[start:end + 1]
    player.wait_for_function("() => activeLyricEntries.some(entry=>entry.text==='同步歌词第一行')")
    player.evaluate('window.fixtureVideo=art.video;art.currentTime=75')
    player.wait_for_function('() => art.currentTime >= 74.5 && art.currentTime < 80 && !art.video.seeking')
    player.wait_for_function('() => window.frontierCloudContinuousAudio.status().active_segment?.end != null')
    player.evaluate('window.fixtureSource=art.url;art.currentTime=art.duration-0.8')
    player.wait_for_function("() => currentMediaList[currentIndex].media_path.endsWith('02-second.mp3') && art.currentTime > 0.05")
    assert player.evaluate('art.video===fixtureVideo && art.url===fixtureSource && !frontierCloudContinuousAudio.status().pipeline_error')
    assert player.evaluate('window.cspViolations') == []
    player.screenshot(path=str(args.output / 'plain-playback.png'))
    player.close()
    return first


def check_lyrics(context, base, first):
    page = context.new_page()
    query = urlencode({'track': first['media_path'], 'resource_id': first.get('resource_id', '')})
    page.goto(base + '/api/v1/media/lyrics?' + query, wait_until='domcontentloaded')
    page.wait_for_function("() => document.getElementById('lyricsBoard').textContent.includes('同步歌词第一行')")
    assert page.evaluate('window.cspViolations') == []
    page.goto(base + '/karaoke/?' + urlencode({'media': first['karaoke_id']}), wait_until='domcontentloaded')
    wait_for_target(page, """() => typeof state !== 'undefined' && state.ready &&
        state.lyrics.some(entry=>entry.text==='同步歌词第一行')""")
    assert page.evaluate("new URL(state.context.stream_url, location.href).pathname === '/api/v1/karaoke/stream'")
    context.grant_permissions(['microphone'], origin=base)
    page.locator('#record').click()
    page.wait_for_function("() => state.phase === 'recording'")
    page.wait_for_timeout(1300)
    page.locator('#stop').click()
    page.wait_for_function("() => state.phase === 'preview' && state.recordedBlob?.size > 0")
    page.wait_for_function('() => state.account && state.account.factor_status === "bound"')
    assert page.evaluate("elements.upload.disabled === !state.accountStatus.storage_available")
    recording = page.evaluate("""async () => {
        const bytes = new Uint8Array(await state.recordedBlob.arrayBuffer());
        let value = '';
        for (let i = 0; i < bytes.length; i += 32768) value += String.fromCharCode(...bytes.subarray(i, i + 32768));
        return btoa(value);
    }""")
    data = base64.b64decode(recording)
    marker = b'FRONTIERCLOUD-KARAOKE-V1'
    assert data.endswith(marker)
    end = len(data) - len(marker) - 8
    size = int.from_bytes(data[end:end+8], 'big')
    assert 0 < size <= min(2 * 1024 * 1024, end)
    footer = json.loads(data[end-size:end])
    assert any(entry['text'] == '同步歌词第一行' for entry in footer['lyrics'])
    assert page.evaluate('window.cspViolations') == []
    page.close()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--base-url', choices=['https://business.fixture.test'], required=True)
    parser.add_argument('--fixtures', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--require-direct', action='store_true')
    parser.add_argument('--layouts', action='store_true')
    args = parser.parse_args()
    if not __debug__:
        raise SystemExit('Browser acceptance requires Python assertions')
    args.output.mkdir(parents=True, exist_ok=True)
    key = os.environ.pop('ADMIN_KEY')
    expected = {'music/plain-fixture/' + name: (args.fixtures / 'plain-fixture' / name).read_bytes()
                for name in ('01-first.mp3', '02-second.mp3')}
    expected['music/plain-fixture/silence.wav'] = (args.fixtures / 'silence.wav').read_bytes()
    expected['lyrics/plain-lyrics.lrc'] = (args.fixtures / 'plain-lyrics.lrc').read_bytes()
    expected['vido/plain-video/clip.mp4'] = (args.fixtures / 'plain-video/clip.mp4').read_bytes()
    with sync_playwright() as runtime:
        browser = runtime.chromium.launch(
            executable_path=os.environ.get('PLAYWRIGHT_CHROMIUM_EXECUTABLE'), headless=True,
            args=['--no-sandbox', '--no-proxy-server', '--autoplay-policy=no-user-gesture-required',
                  '--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream',
                  '--use-file-for-fake-audio-capture=' + str(args.fixtures / 'silence.wav')])
        try:
            admin_context = browser.new_context(service_workers='block')
            context = browser.new_context()
            errors = []
            for profile in (admin_context, context):
                profile.add_init_script("window.cspViolations=[];document.addEventListener('securitypolicyviolation',e=>window.cspViolations.push(e.effectiveDirective));")
                profile.on('page', lambda page: page.on('pageerror', lambda error: errors.append(str(error))))
            assert admin_context.request.post(args.base_url + '/api/v1/media/admin/elevate', form={'token': key}).status == 200
            assert context.request.get(args.base_url + '/api/v1/media/admin/storage-pool', max_redirects=0).status in (401, 403)
            assert admin_context.request.get(args.base_url + '/api/v1/karaoke/account/profile').status == 401
            cookies = sign_in(context, args.base_url)
            admin = admin_context.new_page()
            upload(admin, args)
            check_portal_assets(admin, browser, args.base_url)
            first = 'music/plain-fixture/01-first.mp3'
            assert download(admin, context, [first]) == expected[first]
            archive = download(admin, context, ['music/plain-fixture', 'lyrics/plain-lyrics.lrc', 'vido/plain-video'])
            with zipfile.ZipFile(io.BytesIO(archive)) as bundle:
                assert bundle.testzip() is None
                for path, data in expected.items():
                    assert bundle.read(path) == data
            assert admin.evaluate('window.cspViolations') == []
            check_video(admin, context, args.base_url)
            track = check_audio(context, args, expected[first])
            check_lyrics(context, args.base_url, track)
            if args.layouts:
                record = {'output': str(args.output)}
                exercise_lyrics_and_karaoke(browser, args.base_url, 'music/plain-fixture', track['karaoke_id'], record, cookies)
                (args.output / 'lyric-layouts.json').write_text(json.dumps(record, ensure_ascii=False), encoding='utf-8')
            check_sign_out(browser, context, cookies, stream_path(track))
            assert not errors, errors
            print('PASS: private HTTPS, explicit storage, single and ZIP downloads, video seek and delete, '
                  'audio Range, MSE transitions, linked lyrics, user recording metadata and revocation')
        finally:
            browser.close()


if __name__ == '__main__':
    main()
