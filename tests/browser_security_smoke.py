"""Real Chromium against an isolated loopback Gin/Nginx HTTPS fixture only."""
import argparse
import json
import os
import urllib.parse

from playwright.sync_api import sync_playwright


MICROPHONE = "(document.permissionsPolicy||document.featurePolicy).allowsFeature('microphone')"
SPEECH_FIXTURE = """window.voiceSessions = [];
    window.SpeechRecognition = window.webkitSpeechRecognition = class {
        start() {
            this.results = [];
            window.voiceSessions.push(this);
            this.onstart();
        }
        say(transcript) {
            const resultIndex = this.results.length;
            this.results.push({isFinal: true, 0: {transcript}});
            this.onresult({resultIndex, results: this.results});
        }
        abort() { this.aborted = true; }
    };"""


def check_player_commands(page, base):
    # Only recognition is simulated. Use the real Plain catalog, audio and permissions.
    player_url = page.url
    drive = page.locator('#voiceDrive')

    def wait_for_track(index):
        page.wait_for_function('index => currentIndex === index && art && !art.video.paused && art.currentTime > 0.1', arg=index)
        assert page.evaluate("""() => {
            const entry = currentMediaList[currentIndex];
            return new URL(entry.url, location.href).pathname === '/api/v1/media/stream'
                && !frontierCloudContinuousAudio.status().pipeline_error;
        }""")

    def wait_for_drive(count):
        page.wait_for_function('n => window.voiceSessions.length === n && window.voiceSessions[n-1].continuous', arg=count)
        assert drive.get_attribute('aria-pressed') == 'true'
        assert page.evaluate("""() => window.voiceSessions.at(-1).lang === 'zh-CN'
            && !art.video.muted && !document.querySelector('#voicePanel').open""")

    def say(words):
        page.evaluate('words => window.voiceSessions.at(-1).say(words)', words)

    assert page.evaluate(MICROPHONE) is True
    assert page.evaluate('window.voiceSessions.length') == 0
    page.locator('.voice-launch').click()
    assert page.evaluate('window.voiceSessions.length') == 0
    page.locator('#voiceListen').click()
    assert page.evaluate('art.video.muted && !window.voiceSessions[0].continuous')
    say('上一首')
    say('上一首')
    assert page.evaluate('!art.video.muted && window.voiceSessions[0].aborted')
    wait_for_track(0)
    text = page.locator('#voiceText')
    text.fill('暂停')
    text.press('ArrowRight')
    assert page.evaluate('currentIndex') == 0
    text.press('Enter')
    assert page.evaluate('art.video.paused')
    text.fill('快进两秒')
    text.press('Enter')
    page.wait_for_function('() => art.currentTime >= 2 && art.video.paused')
    page.locator('#voiceListen').click()
    page.keyboard.press('Escape')
    page.locator('#voicePanel').wait_for(state='hidden')
    page.wait_for_function('() => window.voiceSessions[1].aborted && !art.video.muted')
    say('下一首')
    assert page.evaluate('currentIndex') == 0
    page.keyboard.press('v')
    page.locator('#voiceListen').click()
    say('下一首')
    wait_for_track(1)
    page.locator('#voiceClose').click()

    # One activation must suffice across track changes, interruption and navigation.
    assert drive.get_attribute('aria-pressed') == 'false'
    assert drive.evaluate('(e) => e.getBoundingClientRect().height >= 48 && !e.closest("dialog")')
    drive.click()
    wait_for_drive(4)
    page.evaluate('window.FrontierPlayerLayout.collapse()')
    stop = page.locator('#voiceDriveStop')
    stop.wait_for(state='visible')
    say('上一首')
    wait_for_track(0)
    say('小云，下一首')
    wait_for_track(1)
    assert page.evaluate('window.voiceSessions.length') == 4
    page.evaluate('window.voiceSessions.at(-1).onend()')
    wait_for_drive(5)
    say('上一首')
    wait_for_track(0)
    assert page.evaluate('window.cspViolations') == []
    page.reload(wait_until='domcontentloaded')
    wait_for_track(0)
    wait_for_drive(1)
    say('返回主页')
    page.wait_for_url(base + '/api/v1/media')
    assert page.evaluate(MICROPHONE) is False
    assert page.evaluate('window.voiceSessions.length') == 0
    page.goto(player_url, wait_until='domcontentloaded')
    wait_for_track(0)
    wait_for_drive(1)
    say('关闭语音')
    assert drive.get_attribute('aria-pressed') == 'false'
    assert stop.is_hidden()
    assert page.evaluate('window.voiceSessions[0].aborted')
    say('暂停')
    assert page.evaluate('!art.video.paused && !art.video.muted')
    page.reload(wait_until='domcontentloaded')
    wait_for_track(0)
    assert drive.get_attribute('aria-pressed') == 'false'
    assert page.evaluate('window.voiceSessions.length') == 0
    assert page.evaluate('window.cspViolations') == []

    # Small screens without speech support still have text commands.
    mobile = page.context.new_page()
    mobile.set_viewport_size({'width': 320, 'height': 640})
    mobile.add_init_script('window.SpeechRecognition = window.webkitSpeechRecognition = undefined')
    mobile.goto(player_url, wait_until='domcontentloaded')
    assert mobile.evaluate(MICROPHONE) is True
    assert mobile.locator('#voiceDrive').is_disabled()
    mobile.locator('.voice-launch').click()
    assert mobile.locator('#voiceListen').is_disabled()
    assert mobile.locator('#voicePanel').evaluate('(e) => e.scrollWidth <= e.clientWidth')
    mobile.locator('#voiceText').fill('回退到主页')
    mobile.locator('#voiceText').press('Enter')
    mobile.wait_for_url(base + '/api/v1/media')
    assert mobile.evaluate(MICROPHONE) is False
    mobile.close()
    print('PASS: Plain audio commands, one driving opt-in, session restart, reload, home, opt-out and mobile text')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--base-url', required=True)
    parser.add_argument('--maintenance-only', action='store_true')
    args = parser.parse_args()
    if args.base_url != 'https://business.fixture.test':
        raise SystemExit('Only a fresh loopback HTTPS fixture is allowed')
    base = args.base_url.rstrip('/')
    admin_key = os.environ.pop('ADMIN_KEY')
    with sync_playwright() as runtime:
        browser = runtime.chromium.launch(
            executable_path=os.environ.get('PLAYWRIGHT_CHROMIUM_EXECUTABLE'),
            headless=True, args=['--no-sandbox', '--no-proxy-server', '--autoplay-policy=no-user-gesture-required'])
        context = browser.new_context()
        if not args.maintenance_only:
            sitemap = context.request.get(base + '/sitemap.xml')
            assert sitemap.status == 200
            assert base + '/api/v1/media' in sitemap.text()
            robots = context.request.get(base + '/robots.txt')
            assert 'Sitemap: ' + base + '/sitemap.xml' in robots.text()
            contact = context.request.get(base + '/.well-known/security.txt')
            assert contact.status == 200, (contact.status, contact.text())
            assert 'Canonical: ' + base + '/.well-known/security.txt' in contact.text()
        context.add_init_script("""window.cspViolations=[];document.addEventListener('securitypolicyviolation',e=>window.cspViolations.push(e.effectiveDirective));""")
        page = context.new_page()
        errors = []
        page.on('pageerror', lambda error: errors.append(str(error)))
        protocols = []
        session = context.new_cdp_session(page)
        session.send('Network.enable')
        session.on('Network.responseReceived', lambda event: protocols.append(event['response'].get('protocol')))
        if args.maintenance_only:
            control = browser.new_context()
            response = control.request.post(base + '/api/v1/media/admin/elevate', form={'token': admin_key})
            assert response.status == 200
            admin = control.new_page()
            admin.goto(base + '/api/v1/media/admin/', wait_until='networkidle')
            toggle = """async enabled => (await api('/api/v1/media/admin/site/maintenance', {
                method:'POST', headers:requestHeaders(), body:JSON.stringify({enabled})
            })).maintenance"""
            assert admin.evaluate(toggle, True) is True
            response = page.goto(base + '/api/v1/media', wait_until='load')
            assert response.status == 503
            before = page.locator('#countdown').inner_text()
            page.wait_for_function("(previous) => document.getElementById('countdown').textContent !== previous", arg=before)
            assert page.evaluate('window.cspViolations') == []
            assert errors == []
            assert 'sha256-' in response.headers['content-security-policy']
            assert response.headers['x-frame-options'] == 'DENY'
            assert admin.evaluate(toggle, False) is False
            assert page.reload(wait_until='load').status == 200
            print('PASS: Admin maintenance on/off, hashed maintenance script and CSS, security headers on real 503')
            browser.close()
            return
        for route in ('/api/v1/media', '/api/v1/media/music'):
            response = page.goto(base + route, wait_until='networkidle')
            assert response.status == 200
            assert page.evaluate(MICROPHONE) is False
            assert page.locator('.voice-launch, #voiceDrive').count() == 0
            assert "'nonce-" in response.headers['content-security-policy']
            assert page.evaluate('window.cspViolations') == [], (route, page.evaluate('window.cspViolations'))
        page.locator('#categoryGrid .card').first.wait_for(state='visible')
        context.grant_permissions(['microphone'], origin=base)
        page.add_init_script(SPEECH_FIXTURE)
        # Playback prefetch can keep the network busy after the UI is ready.
        page.goto(base + '/api/v1/media/music/category?path=music%2Fplain-fixture', wait_until='domcontentloaded')
        page.locator('#mediaList .media-item').nth(1).wait_for(state='visible')
        assert page.evaluate('window.cspViolations') == []

        page.locator('#mediaList .media-item').nth(1).click()
        page.wait_for_function('() => currentIndex === 1 && art && art.currentTime > 0.1')
        check_player_commands(page, base)
        context.clear_permissions()
        # Untrusted inline JS and inline event attributes must actually be
        # blocked by Chromium, not just absent from a configuration string.
        page.evaluate("""() => {
          const script=document.createElement('script');script.textContent='window.injectedScriptExecuted=true';document.body.append(script);
          const marker=document.createElement('script');marker.setAttribute('nonce','{{FRONTIERCLOUD_CSP_NONCE}}');marker.textContent='window.injectedMarkerExecuted=true';document.body.append(marker);
          const button=document.createElement('button');button.setAttribute('onclick','window.injectedHandlerExecuted=true');document.body.append(button);button.click();
        }""")
        page.wait_for_function('() => window.cspViolations.length >= 3')
        assert page.evaluate('!!window.injectedScriptExecuted || !!window.injectedHandlerExecuted || !!window.injectedMarkerExecuted') is False
        media_id = page.evaluate('currentMediaList[0].karaoke_id')
        assert media_id
        page.goto(base + '/karaoke/?media=' + urllib.parse.quote(media_id), wait_until='networkidle')
        assert 'no-store' in context.request.get(base + '/karaoke/').headers['cache-control']
        assert page.evaluate('window.cspViolations') == []
        assert page.evaluate(MICROPHONE) is True
        response = context.request.post(base + '/api/v1/media/admin/elevate', form={'token': admin_key})
        if response.status != 200:
            try:
                detail = str(response.json().get('detail', 'missing error detail'))
            except Exception:
                detail = 'non-JSON error response'
            detail = detail.replace(admin_key, '<redacted>')[:512]
            raise AssertionError(('Admin elevation', response.status, detail))
        # Follow the real login destination. A relative canonical redirect
        # must preserve the ephemeral public HTTPS port.
        redirect = context.request.get(base + '/api/v1/media/admin?security_probe=1', max_redirects=0)
        if redirect.status in (301, 302, 307, 308):
            target = urllib.parse.urlsplit(redirect.headers['location'])
            assert target.path == '/api/v1/media/admin/'
            assert target.query == 'security_probe=1'
            assert not target.scheme and not target.netloc
            print('Admin canonical redirect:', redirect.status, target.path, 'port', target.port)
        page.goto(base + '/api/v1/media/admin', wait_until='networkidle')
        assert page.evaluate(MICROPHONE) is False
        assert page.url == base + '/api/v1/media/admin/'
        page.locator('#customKeyForm').wait_for(state='attached')
        assert page.evaluate('window.cspViolations') == []
        assert errors == [], errors
        assert 'h2' in protocols, protocols
        # Exercise the certificate panel in real Chromium with bounded node facts.
        # Native signed ownership and the real Unix/TLS lifecycle have separate tests.
        operations = []
        facts = {'hostname': 'storage.fixture.test', 'state': 'DEGRADED', 'enabled': True,
                 'not_after': 1900000000, 'managed': True, 'auto_renew': True, 'validation': 'temporary_port80',
                 'controller_running': True, 'https_ready': True, 'serving_matches': False,
                 'last_error': 'port80_busy', 'job': {'state': 'DEGRADED', 'port80_active': False}}
        member = {'member_id': 'storage-fixture', 'member_kind': 'Follower', 'transport': 'Direct',
                  'storage_enabled': True, 'allocated_bytes': 1073741824}
        relation = {'relationship_id': 'certificate-fixture', 'peer_id': 'storage-fixture',
                    'peer_endpoint': 'https://storage.fixture.test', 'direction': 'downstream',
                    'state': 'active', 'status': 'online', 'mode': 'Direct',
                    'summary': {'certificate': facts}}
        def certificate_route(route):
            path = urllib.parse.urlsplit(route.request.url).path
            if path.endswith('/certificate'):
                if route.request.method == 'POST':
                    assert route.request.headers.get('x-csrf-token'), 'certificate GUI omitted CSRF'
                    value = route.request.post_data_json
                    operations.append(value)
                    raise AssertionError('read-only status fixture received a management operation: '+str(value))
                route.fulfill(status=202 if route.request.method == 'POST' else 200,
                              content_type='application/json', body=json.dumps(facts))
            elif path.endswith('/observability'):
                route.fulfill(content_type='application/json', body=json.dumps({'members': []}))
            elif path.endswith('/nodes'):
                route.fulfill(content_type='application/json', body=json.dumps({
                    'role': 'Master', 'node_id': 'master-fixture', 'app_version': 'fixture', 'protocol': 2,
                    'relationships': [relation], 'storage_pool': {'members': [member]}}))
            else:
                route.continue_()
        page.route('**/api/v1/media/admin/nodes**', certificate_route)
        page.locator('#nodesPanel .module-heading').click()
        page.locator('#nodesPanel .node-details-toggle').click()
        panel = page.locator('.node-resource-panel').filter(has_text='存储节点证书')
        panel.get_by_role('button', name='查询证书', exact=True).click()
        panel.get_by_text('80 端口被占用', exact=False).wait_for(state='visible')
        assert panel.get_by_role('button').all_text_contents() == ['查询证书','下载证书及私钥']
        assert panel.get_by_role('button', name='下载证书及私钥', exact=True).is_disabled()
        assert operations == [], operations
        for width in (1280, 390):
            page.set_viewport_size({'width': width, 'height': 900})
            assert panel.is_visible()
            assert panel.evaluate('(e) => e.scrollWidth <= e.clientWidth + 2'), 'certificate panel overflow'
        assert page.evaluate('window.cspViolations') == []
        # Older peers have no signed certificate capability. Do not dispatch
        # queries or downloads to routes that those peers never implemented.
        relation['summary'] = {}
        page.reload()
        page.locator('#nodesPanel .module-heading').click()
        page.locator('#nodesPanel .node-details-toggle').click()
        panel = page.locator('.node-resource-panel').filter(has_text='存储节点证书')
        assert panel.get_by_role('button', name='查询证书', exact=True).is_disabled()
        assert panel.get_by_role('button', name='下载证书及私钥', exact=True).is_disabled()
        assert errors == [], errors
        print('PASS: Chromium read-only certificate facts, no manual management, inactive export disabled, port conflict text and desktop/mobile layout')
        print('PASS: real HTTP/2, home/category/player/Admin/karaoke CSP; click playback; malicious inline JS blocked; microphone scope preserved')
        browser.close()


if __name__ == '__main__':
    main()
