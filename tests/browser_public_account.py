"""Exercise real public login in the isolated Compose browser project only."""
import os
import re
import subprocess
import time

BASE = 'https://business.fixture.test'
ACCOUNT = BASE + '/api/v1/karaoke/account'
USER = os.environ.pop('FC_BROWSER_USER', '')
PASSWORD = os.environ.pop('FC_BROWSER_PASSWORD', '')
CLIENT = os.environ.pop('FC_BROWSER_OTP_CLIENT', '')


def sign_in(context, base, *, deletion_proof=None):
    """Enroll the synthetic account once, keeping issued cookies in memory."""
    if (not __debug__ or base != BASE or not re.fullmatch(r'fixture_[a-f0-9]{16}', USER)
            or not re.fullmatch(r'[a-f0-9]{32}Aa9!', PASSWORD)
            or not re.fullmatch(r'/var/tmp/fc-browser-security-[a-zA-Z0-9]{8}/browser-otp', CLIENT)):
        raise RuntimeError('Run via the isolated browser security fixture')
    assert context.request.get(ACCOUNT + '/status').json()['authenticated'] is False
    assert context.request.get(ACCOUNT + '/profile', max_redirects=0).status == 401
    page = context.new_page()
    try:
        page.goto(BASE + '/account', wait_until='domcontentloaded')
        page.get_by_role('heading', name='登录', exact=True).wait_for()
        page.fill('#username', USER)
        page.fill('#password', PASSWORD)
        page.press('#password', 'Enter')
        page.get_by_role('heading', name='绑定验证器', exact=True).wait_for()
        assert context.request.get(ACCOUNT + '/profile', max_redirects=0).status == 401
        assert not any(c['name'].endswith('karaoke_session') for c in context.cookies())
        page.locator('.qr').evaluate('img => img.decode()')
        seed = page.locator('code').text_content().encode('ascii')
        if deletion_proof is not None:
            deletion_proof.append(seed)
        # No OTP material in URLs, command lines, screenshots or evidence files.
        proof = subprocess.run([CLIENT], input=seed, stdout=subprocess.PIPE,
                               check=True, timeout=10, env={}).stdout.decode('ascii')
        assert re.fullmatch(r'[0-9]{6}', proof)
        # This driver runs only in disposable headless Linux projects. Exercise
        # the native paste event without using a desktop clipboard.
        if os.environ.get('DISPLAY') or os.environ.get('WAYLAND_DISPLAY'):
            page.fill('#code', proof)
        else:
            context.grant_permissions(['clipboard-write'], origin=BASE)
            try:
                page.bring_to_front()
                page.locator('#code').focus()
                page.evaluate('text => navigator.clipboard.writeText(text)', proof[:3] + ' ' + proof[3:])
                page.keyboard.press('Control+v')
                assert re.sub(r'\s+', '', page.input_value('#code')) == proof
            finally:
                page.evaluate("() => navigator.clipboard.writeText('')")
                context.clear_permissions()
        page.get_by_role('button', name='确认绑定', exact=True).click()
        page.get_by_role('heading', name='保存恢复码', exact=True).wait_for()
        assert len(page.locator('.codes').inner_text().strip().splitlines()) == 8
        page.get_by_role('button', name='我已保存，继续', exact=True).click()
        page.get_by_role('heading', name='个人中心', exact=True).wait_for()
        assert page.locator('dd').first.inner_text() == USER
        assert context.request.get(ACCOUNT + '/profile').json()['user']['factor_status'] == 'bound'
        allowed = {'__Host-karaoke_session', '__Host-karaoke_csrf'}
        cookies = [c for c in context.cookies(BASE) if c['name'] in allowed]
        assert {c['name'] for c in cookies} == allowed
        assert all(c['secure'] and c['domain'] == 'business.fixture.test' and c['path'] == '/'
                   and c['httpOnly'] == c['name'].endswith('_session') for c in cookies)
        assert context.request.get(BASE + '/api/v1/media/admin/storage-pool',
                                   max_redirects=0).status in (401, 403)
        return cookies
    finally:
        page.close()


def open_account(page):
    # A new visit can offer the previous track after rendering the profile.
    close = page.locator('dialog.music-resume[open] .resume-close')
    page.add_locator_handler(close, lambda: close.click(), times=1)
    page.goto(BASE + '/account', wait_until='domcontentloaded')


def check_deletion(context, proof):
    """Verify the first public edge response for each distinct user action."""
    page = context.new_page()
    try:
        open_account(page)
        click = lambda text: page.get_by_role('button', name=text, exact=True).click()
        click('注销账号')
        click('取消')
        click('注销账号')
        requests = []
        page.on('request', lambda req: requests.append(req.url) if req.method == 'DELETE' else None)
        seed = proof.pop()
        time.sleep(31 - time.time() % 30)

        def submit(password):
            code = subprocess.run([CLIENT], input=seed, stdout=subprocess.PIPE,
                                  check=True, timeout=10, env={}).stdout.decode('ascii')
            page.fill('#current_password', password)
            page.fill('#code', code)
            with page.expect_response(lambda r: r.request.method == 'DELETE') as event:
                click('确认注销并删除全部录音')
            response = event.value
            assert response.url == ACCOUNT and not response.request.redirected_from
            assert 'location' not in response.headers
            assert 'no-store' in response.headers['cache-control']
            return response

        assert submit(PASSWORD + '!').status == 400
        page.locator('.notice[role=alert]').wait_for()
        assert context.request.get(ACCOUNT + '/profile', max_redirects=0).status == 200
        page.add_init_script("window.deletionStatus = sessionStorage.getItem('fc:account:receipt')")
        response = submit(PASSWORD)
        assert response.status == 200
        page.wait_for_url(BASE + '/api/v1/media')
        assert page.evaluate('window.deletionStatus') == 'deleted'
        assert page.evaluate("sessionStorage.getItem('fc:account:receipt')") is None
        page.get_by_role('status').filter(has_text='账号已注销').wait_for()
        assert requests == [ACCOUNT, ACCOUNT]
        assert context.request.get(ACCOUNT + '/profile', max_redirects=0).status == 401
        print('PASS: no redirect, invalid proof rejected, exactly one confirmed deletion via Nginx')
    finally:
        page.close()


def check_sign_out(browser, context, cookies, path):
    """Test revocation with a second isolated context retaining the old cookies."""
    assert path.startswith('/api/v1/media/stream?')
    second = browser.new_context()
    page = context.new_page()
    try:
        second.add_cookies(cookies)
        assert second.request.get(ACCOUNT + '/profile', max_redirects=0).status == 200
        open_account(page)
        page.get_by_role('button', name='退出登录', exact=True).click()
        page.get_by_role('button', name='确认退出登录', exact=True).click()
        page.wait_for_url(BASE + '/api/v1/media')
        assert context.request.get(ACCOUNT + '/status').json()['authenticated'] is False
        assert second.request.get(ACCOUNT + '/profile', max_redirects=0).status == 401
        assert second.request.head(BASE + path, max_redirects=0).status == 401
        response = second.request.get(BASE + path, headers={'Range': 'bytes=1-31'}, max_redirects=0)
        assert response.status == 401 and 'content-range' not in response.headers
    finally:
        second.close()
        page.close()
