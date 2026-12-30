"""Real MP3 uploads and rolling MSE playback on the private HTTPS fixture."""
import argparse
import json
import os
from pathlib import Path
import time
from urllib.parse import urlencode

from playwright.sync_api import sync_playwright

from browser_public_account import sign_in

from media_browser_helpers import choose_files


def upload(admin, folder):
    admin.locator('.admin-module[data-admin-module="media"] .module-heading').click()
    admin.locator('#uploadSiteType').wait_for(state='visible')
    admin.wait_for_function('() => uploadPoolReady')
    pool = admin.evaluate('() => refreshUploadSiteTypes()')
    primary, = [item for item in pool['upload_destinations'] if item['site_type'] == 'primary' and item['writable']]
    admin.locator('#uploadSiteType').select_option(primary['member_id'])
    admin.locator('.tree-row[data-path="music"]').dblclick()
    admin.wait_for_function("() => currentPath === 'music'")
    choose_files(admin, '#uploadFolder', str(folder), 2)


def check_ranges(page, index, path, entry):
    size = path.stat().st_size
    assert entry['size_bytes'] == size and entry['stream']
    # Compare the prefix, the 1 MiB boundary and the final bytes
    # beyond the rolling playback window without materializing a whole song.
    verified = []
    with path.open('rb') as source:
        for start in (0, 1024 * 1024 - 16, size - 32):
            result = page.evaluate("""async ({index,start})=>{
                const response=await fetch(currentMediaList[index].url,
                    {headers:{Range:`bytes=${start}-${start+31}`}});
                if (response.status!==206 || response.headers.get('Content-Length')!=='32') {
                    await response.body?.cancel();
                    throw new Error('Unexpected authenticated Range response: '+response.status);
                }
                return {range:response.headers.get('Content-Range'),
                        bytes:[...new Uint8Array(await response.arrayBuffer())]};
            }""", {'index': index, 'start': start})
            assert result['range'] == f'bytes {start}-{start + 31}/{size}'
            source.seek(start)
            assert bytes(result['bytes']) == source.read(32)
            verified.append(result['range'])
    return verified


def run(args):
    if args.base_url != 'https://business.fixture.test' or not __debug__:
        raise SystemExit('Requires the private HTTPS browser fixture and Python assertions')
    key = os.environ.pop('ADMIN_KEY')
    folder = args.fixtures / 'long-audio'
    files = [folder / f'{index}.mp3' for index in range(2)]
    sizes = [path.stat().st_size for path in files]
    assert all(size > 32 * 1024 * 1024 for size in sizes), 'Both tracks must exceed the 32 MiB cache'
    output = args.output
    output.mkdir(parents=True, exist_ok=True)
    category = 'music/' + folder.name
    record = {'passed': False, 'folder': category, 'site': 'primary',
              'inputs': [{'action': 'GUI upload folder', 'storage_mode': 'plain',
                          'site_type': 'primary', 'bytes': sum(sizes), 'track_bytes': sizes}],
              'clock_acceleration': 'seek within buffered current track only, then play across boundary',
              'errors': [], 'transitions': [], 'max_retained_seconds': 0, 'pruned_seconds': [0, 0],
              'tls': 'normal CA and hostname verification, no bypass'}
    def save():
        (output / 'plain-evidence.json').write_text(json.dumps(record, ensure_ascii=False, indent=2))
    with sync_playwright() as p:
        browser = p.chromium.launch(executable_path=os.environ.get('PLAYWRIGHT_CHROMIUM_EXECUTABLE'),
            headless=True, args=['--no-sandbox', '--no-proxy-server', '--autoplay-policy=no-user-gesture-required'])
        try:
            admin = browser.new_page()
            admin.on('pageerror', lambda e: record['errors'].append(str(e)))
            login = admin.context.request.post(args.base_url + '/api/v1/media/admin/elevate', form={'token': key})
            assert login.status == 200
            admin.goto(args.base_url + '/api/v1/media/admin/', wait_until='networkidle')
            upload(admin, folder)
            admin.close()

            # Playback must work in a separate public context without Admin cookies.
            visitor = browser.new_context(viewport={'width': 1400, 'height': 1000})
            sign_in(visitor, args.base_url)
            page = visitor.new_page()
            page.on('pageerror', lambda e: record['errors'].append(str(e)))
            page.goto(args.base_url + '/api/v1/media/music/category?' + urlencode({'path': category}),
                      wait_until='domcontentloaded')
            page.wait_for_function("""() => typeof art!=='undefined' && art?.currentTime>.05 &&
                window.frontierCloudContinuousAudio?.status().active_segment""", timeout=45000)
            entries = page.evaluate("""() => currentMediaList.map(t=>({path:t.media_path,
                size_bytes:t.size_bytes, stream:t.url.startsWith('/api/v1/media/stream?')}))""")
            assert [entry['path'] for entry in entries] == [category + '/' + path.name for path in files]
            for index, entry in enumerate(entries):
                entry['ranges'] = check_ranges(page, index, files[index], entry)
            record['plain_catalog_verified'] = True
            record['entries'] = entries
            record['authenticated_plaintext_range_verified'] = True
            assert page.evaluate("""() => {
                window.longTrackVideo=art.video;
                window.longTrackSource=art.video.currentSrc;
                const audio=frontierCloudContinuousAudio;
                return currentIndex===0 && longTrackSource.startsWith('blob:') &&
                    audio.max_buffer_ahead_seconds===30 && audio.max_buffer_behind_seconds===30;
            }""")
            save()
            visited = [0]
            deadline = time.monotonic() + 240
            while time.monotonic() < deadline:
                sample = page.evaluate('''() => {
                    const s=frontierCloudContinuousAudio.status(), v=art.video, segment=s.active_segment;
                    const time=v.currentTime, ranges=v.buffered;
                    const start=ranges.length ? ranges.start(0) : 0;
                    for(let i=0;i<ranges.length;i++) {
                        if(ranges.start(i)>time || ranges.end(i)<=time) continue;
                        const end=Math.min(ranges.end(i),segment.end??Infinity);
                        if(end>time+3) v.currentTime=end-2;
                        break;
                    }
                    return {index:currentIndex, time, bytes:segment.totalBytes,
                        same_session:s.active && v===longTrackVideo && v.currentSrc===longTrackSource,
                        pipeline:s.pipeline_error, error:v.error?.message, retained:s.retained_buffer_seconds,
                        pruned:Math.max(0,start-segment.start)};
                }''')
                assert sample['same_session'] and not sample['pipeline'] and not sample.get('error'), sample
                index = sample['index']
                assert index in (0, 1) and sample['bytes'] == sizes[index], sample
                record['max_retained_seconds'] = max(record['max_retained_seconds'], sample['retained'])
                assert sample['retained'] < 120, sample
                record['pruned_seconds'][index] = max(record['pruned_seconds'][index], sample['pruned'])
                if index != visited[-1]:
                    visited.append(index)
                    record['transitions'].append(sample)
                    save()
                    if len(visited) == 3:
                        break
                page.wait_for_timeout(100)
            assert visited == [0, 1, 0], visited
            assert all(removed > 0 for removed in record['pruned_seconds']), record['pruned_seconds']
            record['automatic_plain_long_track_verified'] = True
            page.screenshot(path=str(output / 'plain-long-tracks.png'))
            assert not record['errors'], record['errors']
            record['passed'] = True
            print(json.dumps(record, ensure_ascii=False))
        finally:
            save()
            browser.close()


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--base-url', required=True)
    parser.add_argument('--fixtures', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    run(parser.parse_args())
