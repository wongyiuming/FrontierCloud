"""Real MP3 queue, original artwork and MSE acceptance on isolated nodes."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import struct
import tempfile
import urllib.parse
import uuid
import zlib

from playwright.sync_api import sync_playwright

from browser_public_account import sign_in
from media_native_browser import regular
from media_browser_helpers import choose_files, delete_file, isolated_origin, stream_path, wait_for_target

AUDIO_CACHE_BYTES = 32 * 1024 * 1024


def digest(data):
    return hashlib.sha256(data).hexdigest()


def syncsafe(size):
    return bytes((size >> shift) & 127 for shift in (21, 14, 7, 0))


def picture(index):
    # Distinct, valid source pictures expose accidental first-track reuse.
    def chunk(kind, data):
        return struct.pack('>I', len(data)) + kind + data + struct.pack('>I', zlib.crc32(kind + data))
    color = bytes((220 if index == 0 else 30, 220 if index == 1 else 30, 220 if index == 2 else 30))
    return (b'\x89PNG\r\n\x1a\n' + chunk(b'IHDR', struct.pack('>IIBBBBB', 64, 64, 8, 2, 0, 0, 0))
            + chunk(b'IDAT', zlib.compress((b'\x00' + color * 64) * 64)) + chunk(b'IEND', b''))


def fixture_tracks(source):
    path = Path(source).absolute()
    raw = regular(path, path.parent, AUDIO_CACHE_BYTES)
    if raw.startswith(b'ID3'):
        if len(raw) < 10 or any(byte >= 128 for byte in raw[6:10]):
            raise ValueError('invalid MP3 fixture ID3 header')
        size = sum((raw[6 + i] & 127) << shift for i, shift in enumerate((21, 14, 7, 0)))
        raw = raw[10 + size:]
    assert raw and raw[0] == 255, 'real MP3 audio frames required'
    result = []
    for index in range(3):
        image = picture(index)
        def frame(name, data):
            return name.encode() + syncsafe(len(data)) + b'\x00\x00' + data
        body = (frame('TIT2', b'\x03' + ('Queue track ' + str(index + 1)).encode())
                + frame('TPE1', b'\x03Queue acceptance') + frame('TALB', b'\x03Plain queue')
                + frame('APIC', b'\x03image/png\x00\x03\x00' + image))
        result.append({'name': f'{index + 1:02d}-queue.mp3', 'bytes': b'ID3\x04\x00\x00' + syncsafe(len(body)) + body + raw,
                       'picture_sha256': digest(image)})
    return result


def run(args):
    if not __debug__:
        raise RuntimeError('browser acceptance requires Python assertions')
    key = os.environ.pop('ADMIN_KEY')
    base = isolated_origin(args.base_url)
    if not base.startswith('https://') or not key:
        raise ValueError('isolated HTTPS fixture and temporary Admin credential required')
    output = Path(args.output)
    output.mkdir(mode=0o700, parents=True, exist_ok=True)
    tracks = fixture_tracks(args.audio)
    folder = 'music/Queue-' + uuid.uuid4().hex + '/Album'
    proof = {'passed': False, 'fixture_directory': folder, 'relay_verified': False, 'artwork_starved': args.starve_artwork}
    with tempfile.TemporaryDirectory(prefix='fc-queue-') as profile, sync_playwright() as runtime:
        browser = runtime.chromium.launch(executable_path=os.environ.get('PLAYWRIGHT_CHROMIUM_EXECUTABLE'), headless=True,
            args=['--no-sandbox', '--disable-background-networking', '--autoplay-policy=no-user-gesture-required', '--no-proxy-server'])
        admin_context = browser.new_context()
        context = browser.new_context(viewport={'width': 1400, 'height': 1100})
        sign_in(context, base)
        if args.starve_artwork:
            context.add_init_script('window.requestIdleCallback=()=>1;window.cancelIdleCallback=()=>{}')
        page = context.new_page()
        errors = []
        failures = []
        player_requests = []
        page.on('requestfailed', lambda request: failures.append(request.failure))
        page.on('pageerror', lambda error: errors.append(error.name))
        try:
            admin = admin_context.new_page()
            landing = admin.goto(base + '/api/v1/media/', wait_until='domcontentloaded')
            if not landing or landing.status != 200 or not admin.url.startswith(base + '/'):
                raise ValueError('verified fixture landing page required before login')
            login = admin.evaluate("""async key=>{const r=await fetch('/api/v1/media/admin/elevate',{
                method:'POST',mode:'same-origin',redirect:'error',body:new URLSearchParams({token:key})});
                return r.status;}""", key)
            assert login == 200, login
            admin.goto(base + '/api/v1/media/admin/', wait_until='networkidle')
            admin.locator('.admin-module[data-admin-module="media"] .module-heading').click()
            admin.wait_for_function('() => uploadPoolReady')
            destinations = admin.evaluate('() => refreshUploadSiteTypes()')['upload_destinations']
            member, = [d['member_id'] for d in destinations if d['writable'] and d['site_type'] == args.site
                       and (not args.member_id or d['member_id'] == args.member_id)]
            admin.locator('#uploadSiteType').select_option(member)
            admin.locator('.tree-row[data-path="music"]').dblclick()
            admin.wait_for_function("() => currentPath === 'music'")
            root = Path(profile) / folder.split('/')[1]
            (root / 'Album').mkdir(parents=True)
            for track in tracks:
                (root / 'Album' / track['name']).write_bytes(track['bytes'])
            choose_files(admin, '#uploadFolder', str(root), len(tracks))
            proof['uploads'] = [{'path': folder + '/' + t['name'], 'sha256': digest(t['bytes']),
                                 'size_bytes': len(t['bytes']), 'original_picture_sha256': t['picture_sha256']}
                                for t in tracks]
            tree = admin.evaluate("""async path=>await api('/api/v1/media/admin/tree?'+new URLSearchParams({path}))""", folder)
            expected_transport = 'Relay' if args.site == 'relay' else 'Local'
            assert len(tree['items']) == 3 and all(
                item['storage_member_id'] == member and item['transport'] == expected_transport for item in tree['items']), 'unexpected file placement'
            proof['placement'] = {'transport': expected_transport, 'count': len(tree['items'])}
            url = base + '/api/v1/media/music/category?' + urllib.parse.urlencode({'path': folder})
            page.on('request', lambda request: player_requests.append(urllib.parse.urlsplit(request.url).path))
            page.goto(url, wait_until='domcontentloaded')
            page.wait_for_function('() => typeof currentMediaList !== "undefined" && currentMediaList.length === 3 && art', timeout=45000)
            page.wait_for_function('() => art.currentTime>0.1 && frontierCloudContinuousAudio.status().active', timeout=45000)
            page.wait_for_timeout(2000)
            def assert_no_player_artwork():
                assert page.evaluate('''()=>typeof FrontierMusicMetadata==='undefined' &&
                    document.querySelectorAll('.media-item img').length===0 &&
                    currentMediaList.map(t=>t.title).join(',')==='01-queue,02-queue,03-queue' ''')
                assert not any(path in ('/api/v1/media/metadata', '/api/v1/media/cover') for path in player_requests), player_requests
            assert_no_player_artwork()
            proof['player_filename_labels_without_artwork'] = True
            entries = page.evaluate('currentMediaList')
            assert len(entries) == 3 and all(stream_path(item) for item in entries)
            assert all(item['transport'] == expected_transport for item in entries)
            assert page.evaluate('frontierCloudContinuousAudio.status().preload_bytes') <= AUDIO_CACHE_BYTES
            proof['stream_urls_verified'] = True
            proof['manual'] = []
            for index in (1, 2, 0):
                page.locator(f'.media-item[data-index="{index}"]').click()
                page.wait_for_function('index => currentIndex===index && art.currentTime>0.1 && frontierCloudContinuousAudio.status().active && !frontierCloudContinuousAudio.status().pipeline_error', arg=index, timeout=45000)
                state = page.evaluate('({status:frontierCloudContinuousAudio.status(),title:art.title,track:currentMediaList[currentIndex].title})')
                assert state['title'] == state['track'], state
                assert_no_player_artwork()
                proof['manual'].append(state)
            proof['manual_mse_verified'] = True
            page.evaluate('window.queueVideo=art.video; window.queueSource=art.url')
            proof['automatic'] = []
            for index in (1, 2):
                page.wait_for_function('() => frontierCloudContinuousAudio.status().active_segment?.end !== null', timeout=45000)
                page.evaluate('art.currentTime=art.duration-2')
                page.wait_for_function('()=>!art.video.seeking', timeout=45000)
                assert page.evaluate('currentIndex') == index - 1, 'seek must settle before observing the automatic transition'
                page.wait_for_function('index => currentIndex===index && art.currentTime>0.1', arg=index, timeout=45000)
                assert page.evaluate('art.video===queueVideo && art.url===queueSource'), 'automatic transition recreated MSE'
                assert_no_player_artwork()
                proof['automatic'].append(page.evaluate('frontierCloudContinuousAudio.status()'))
            proof['automatic_mse_verified'] = True
            # The category alone loads the original embedded covers.
            page.evaluate('art.pause()')
            page.wait_for_timeout(1000)
            category = context.new_page()
            parent = folder.rsplit('/', 1)[0]
            category.goto(base + '/api/v1/media/music/category?' + urllib.parse.urlencode({'path': parent}), wait_until='domcontentloaded')
            name = folder.split('/')[-1]
            category.wait_for_function('(name)=>[...document.querySelectorAll("a.card")].some(c=>c.title===name)', arg=name, timeout=45000)
            category.get_by_title(name, exact=True).scroll_into_view_if_needed()
            category.wait_for_function('(name)=>!![...document.querySelectorAll("a.card")].find(c=>c.title===name)?.querySelector("img")?.naturalWidth', arg=name, timeout=45000)
            shown = category.get_by_title(name, exact=True).locator('img').evaluate("""async image=>{
                const bytes=await (await fetch(image.src)).arrayBuffer();
                return [...new Uint8Array(await crypto.subtle.digest('SHA-256',bytes))].map(x=>x.toString(16).padStart(2,'0')).join('');}""")
            assert shown == tracks[0]['picture_sha256'], 'category rendered a different original picture'
            proof['rendered_picture_sha256'] = shown
            original_hashes = category.evaluate("""async path=>{
                const response=await fetch('/api/v1/media/catalog/artwork?'+new URLSearchParams({path}));
                if(!response.ok)throw Error('category candidates unavailable');
                const candidates=(await response.json()).metadata_tracks;
                return Promise.all(candidates.map(async media=>{
                    const tags=await FrontierMusicMetadata.metadata(media);
                    if(Object.keys(tags).join(',')!=='cover')throw Error('category exposed text tags');
                    const image=await fetch(tags.cover);
                    if(!image.ok)throw Error('category cover unavailable');
                    const bytes=await image.arrayBuffer();
                    return {path:media.media_path,sha256:[...new Uint8Array(await crypto.subtle.digest('SHA-256',bytes))].map(x=>x.toString(16).padStart(2,'0')).join('')};}));
            }""", folder)
            category.close()
            assert [item['sha256'] for item in original_hashes] == [track['picture_sha256'] for track in tracks], original_hashes
            proof['original_picture_hashes'] = original_hashes
            proof['own_original_pictures_verified'] = True
            page.screenshot(path=str(output / 'plain-queue.png'), full_page=True)
            assert errors == [], errors
            proof['page_errors'] = errors
            # Hiding affects discovery but an exact address remains available.
            def listed(include_hidden):
                # Plain serves child albums on the parent page. The JSON
                # categories endpoint always lists roots. Use a fresh tab for
                # each view so reveal state cannot leak through sessionStorage.
                params = {'path': parent}
                if include_hidden:
                    params['include_hidden'] = 'true'
                address = base + '/api/v1/media/music/category?' + urllib.parse.urlencode(params)
                view = context.new_page()
                try:
                    response = view.goto(address, wait_until='domcontentloaded')
                    assert response and response.status == 200 and view.url == address, 'category discovery unavailable'
                    wait_for_target(view, """() => window.frontierCloudCatalogConfig
                        ? document.querySelector('a.card') : window.frontierCloudPlayerCatalogConfig""")
                    return view.evaluate("""({parent,name,folder})=>{
                        const cards=[...document.querySelectorAll('a.card')];
                        // With the only album hidden, the parent renders its own player.
                        if(!window.frontierCloudCatalogConfig){
                            const url=window.frontierCloudPlayerCatalogConfig?.url;
                            if(!url || new URL(url,location.href).searchParams.get('path')!==parent || cards.length)
                                throw Error('unexpected parent view');
                            return false;
                        }
                        if(cards.length!==1 || cards[0].title!==name || new URL(cards[0].href).searchParams.get('path')!==folder)
                            throw Error('unexpected album listing');
                        return true;
                    }""", {'parent': parent, 'name': name, 'folder': folder})
                finally:
                    view.close()
            assert listed(False), 'test album missing before hide'
            hidden_applied = False
            try:
                admin.evaluate("""async path=>await api('/api/v1/media/admin/hide',{
                    method:'POST',headers:requestHeaders(),body:JSON.stringify({paths:[path],hidden:true})})""", folder)
                hidden_applied = True
                assert not listed(False) and listed(True), 'hidden album discovery inconsistent'
                data = page.evaluate("""async()=>{
                    const r=await fetch(currentMediaList[0].url,{cache:'no-store',headers:{Range:'bytes=0-31'}});
                    if(r.status!==206)throw Error('known address unavailable');
                    return [...new Uint8Array(await r.arrayBuffer())];
                }""")
                assert bytes(data) == tracks[0]['bytes'][:32]
                proof['hidden_exact_address_reauthorized'] = True
            finally:
                if hidden_applied:
                    admin.evaluate("""async path=>await api('/api/v1/media/admin/hide',{
                        method:'POST',headers:requestHeaders(),body:JSON.stringify({paths:[path],hidden:false})})""", folder)
            assert listed(False), 'album missing after unhide'

            delete_file(admin, folder + '/' + tracks[0]['name'])
            denied = page.evaluate("""async () => {
                const response = await fetch(currentMediaList[0].url, {cache:'no-store',headers:{Range:'bytes=0-31'}});
                return response.status;
            }""")
            assert denied in (403, 404), 'deleted source remained readable'
            proof['deleted_source_denied'] = True
            proof['relay_verified'] = args.site == 'relay'
            assert errors == [], errors
            proof['passed'] = True
            print('PASS:', expected_transport, 'queue, original artwork, manual and automatic playback, hidden and deleted tracks')
        except Exception as error:
            proof['error'] = type(error).__name__
            try:
                proof['failure_state'] = page.evaluate("""() => ({index:typeof currentIndex==='undefined'?null:currentIndex,
                    status:window.frontierCloudContinuousAudio?.status(), notice:typeof art==='undefined'?null:art?.notice?.show,
                    audio:typeof art==='undefined'?null:{time:art?.currentTime,duration:art?.duration,paused:art?.video?.paused,
                        readyState:art?.video?.readyState,error:art?.video?.error?.message},
                    tracks:typeof currentMediaList==='undefined'?null:currentMediaList.map(t=>({title:t.title,type:t.type,path:t.media_path}))})""")
                page.screenshot(path=str(output / 'failure.png'), full_page=True)
            except Exception as diagnostic_error:
                proof['diagnostic_error'] = type(diagnostic_error).__name__
            raise
        finally:
            proof['request_failures'] = failures
            browser.close()
            (output / 'evidence.json').write_text(json.dumps(proof, ensure_ascii=False, indent=2), encoding='utf-8')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--base-url', required=True)
    parser.add_argument('--site', choices=('primary', 'relay'), default='primary')
    parser.add_argument('--member-id', help='exact fixture destination for multi-member fleets')
    parser.add_argument('--audio', required=True)
    parser.add_argument('--output', required=True)
    parser.add_argument('--starve-artwork', action='store_true', help='Disable idle callbacks while category covers and player transitions are exercised')
    arguments = parser.parse_args()
    run(arguments)
