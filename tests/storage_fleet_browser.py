"""Real media playback on the private five-node browser fixture."""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import time
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import sync_playwright

from browser_public_account import sign_in
from media_browser_helpers import choose_files, storage_owners, stream_path, wait_for_target


BASE = 'https://business.fixture.test'
MEDIA = BASE + '/api/v1/media'


def switch(output, action):
    (output / action).touch()
    deadline = time.monotonic() + 110
    while not (output / (action + '.done')).exists():
        assert time.monotonic() < deadline, action + ' timed out'
        time.sleep(.25)


def publish(admin, node, folder):
    member = node['member_id']
    admin.wait_for_function('id => uploadPoolReady && uploadDestinations.get(id)?.writable', arg=member)
    admin.locator('#uploadSiteType').select_option(member)
    assert admin.evaluate('currentPath') == 'music'
    choose_files(admin, '#uploadFolder', str(folder), 1)
    data = admin.evaluate("name => api('/api/v1/media/admin/tree?path=music%2F' + name)", folder.name)
    item, = data['items']
    assert item['storage_member_id'] == member
    assert item['path'] == 'music/' + folder.name + '/' + next(folder.iterdir()).name
    print('Published to', node['host'], flush=True)


def play(browser, node, folder, output, cookies, offline=False):
    context = browser.new_context()
    context.add_cookies(cookies)
    assert context.request.get(MEDIA + '/admin/storage-pool', max_redirects=0).status in (401, 403)
    player = context.new_page()
    direct = node['transport'] == 'Direct'
    mode = node['transport'].lower()
    master, owners, served = [], [], []

    def response(reply):
        # A response returned by the worker mirrors the authorized network
        # read. Count only the actual network transfer at each endpoint.
        if reply.from_service_worker or reply.request.method == 'OPTIONS':
            return
        route = urlsplit(reply.url)
        origin = route.scheme + '://' + route.netloc
        if origin + route.path == MEDIA + '/stream':
            master.append(reply.status)
        if route.path.startswith('/internal/v1/media/'):
            # Keep evidence of the authorized read, never its bearer token.
            fields = parse_qs(route.query, keep_blank_values=True)
            valid = set(fields) == {'token'} and len(fields['token']) == 1 and bool(fields['token'][0])
            owners.append((origin, route.path, reply.status, valid))
            if reply.status == 206:
                served.append(reply.request)

    context.on('response', response)
    if offline:
        switch(output, 'stop-' + mode)
    address = MEDIA + '/music/category?path=music%2F' + folder.name
    response_page = player.goto(address, wait_until='domcontentloaded')
    assert response_page.status == 200 and response_page.url == address
    wait_for_target(player, '() => typeof art !== "undefined" && art && currentMediaList.length === 1')
    page_start = player.evaluate('performance.timeOrigin')
    entry = player.evaluate('currentMediaList[0]')
    assert entry['media_path'] == 'music/' + folder.name + '/' + next(folder.iterdir()).name
    assert entry['transport'] == node['transport'] and re.fullmatch('[a-f0-9]{64}', entry['object_id'])
    url = stream_path(entry)
    if offline:
        player.wait_for_function('() => window.frontierCloudContinuousFetchRetry?.status().retry_count > 0', timeout=45000)
        assert not any(status in (200, 206) for status in master)
        assert not any(status in (200, 206) for _, _, status, _ in owners)
        assert player.evaluate('!art.currentTime')
        switch(output, 'start-' + mode)
    player.wait_for_function('() => art.currentTime > 0.25 && window.frontierCloudContinuousAudio.status().active_segment',
                             timeout=90000)
    assert player.evaluate('performance.timeOrigin') == page_start
    assert player.evaluate('currentMediaList[currentIndex].media_path') == entry['media_path']
    result = player.evaluate("""async url => {
        const r = await fetch(url, {cache:'no-store', headers:{Range:'bytes=17-78'}});
        if (r.status !== 206) throw Error('Range response required');
        const bytes = new Uint8Array(await r.arrayBuffer());
        return [r.status, r.headers.get('content-range'), btoa(String.fromCharCode(...bytes))];
    }""", url)
    original = next(folder.iterdir()).read_bytes()
    assert result[:2] == [206, f'bytes 17-78/{len(original)}']
    assert base64.b64decode(result[2]) == original[17:79]
    if direct:
        assert 307 in master and not any(status in (200, 206) for status in master)
        assert any(status == 206 for _, _, status, _ in owners)
        assert all(origin == node['origin'] and path == '/internal/v1/media/' + entry['object_id'] and valid
                   for origin, path, _, valid in owners)
        # A copied final URL has no holder. Test against the actual owner,
        # keeping the short-lived ticket out of evidence and error traces.
        anonymous = browser.new_context()
        try:
            try:
                request = served[-1]
                headers = request.all_headers()
                assert re.fullmatch(r'[A-Za-z0-9_-]{43}', headers.get('x-media-holder', ''))
                assert not {'cookie', 'authorization', 'x-karaoke-csrf'} & headers.keys()
                copied = anonymous.request.get(request.url, headers={'Range': 'bytes=1-31'}, max_redirects=0)
                head = anonymous.request.head(request.url, max_redirects=0)
            except Exception:
                raise AssertionError('Unable to validate private delivery headers and copied URL') from None
            assert copied.status in (401, 403) and head.status in (401, 403)
            assert 'content-range' not in copied.headers
        finally:
            anonymous.close()
    else:
        assert not owners and 307 not in master and 206 in master
    context.close()
    print('PASS:', node['host'], node['transport'], 'offline recovery' if offline else 'cold playback',
          'and byte-exact Range', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--fixtures', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    fleet = json.loads((args.fixtures / 'fleet-public.json').read_text())
    if not __debug__:
        raise SystemExit('Storage browser requires Python assertions')
    nodes = storage_owners(fleet)
    cases = [(node, args.fixtures / f'owner-{i}') for i, node in enumerate(nodes, 1)]
    key = os.environ.pop('ADMIN_KEY')
    with sync_playwright() as runtime:
        browser = runtime.chromium.launch(executable_path=os.environ.get('PLAYWRIGHT_CHROMIUM_EXECUTABLE'),
            args=['--no-sandbox', '--no-proxy-server', '--autoplay-policy=no-user-gesture-required'])
        manager = browser.new_context()
        assert manager.request.post(MEDIA + '/admin/elevate', form={'token': key}).status == 200
        admin = manager.new_page()
        admin.goto(MEDIA + '/admin/', wait_until='networkidle')
        admin.locator('.admin-module[data-admin-module="media"] .module-heading').click()
        admin.locator('.tree-row[data-path="music"]').dblclick()
        admin.wait_for_function("() => currentPath === 'music'")
        for node, folder in cases:
            publish(admin, node, folder)
        manager.close()
        visitor = browser.new_context()
        cookies = sign_in(visitor, BASE)
        visitor.close()
        switch(args.output, 'recreate-master')
        for node, folder in cases[1::2]:
            play(browser, node, folder, args.output, cookies)
        for node, folder in cases[::2]:
            play(browser, node, folder, args.output, cookies, offline=True)
        browser.close()


if __name__ == '__main__':
    main()
