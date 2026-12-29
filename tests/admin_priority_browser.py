"""Real Chromium against the runner's disposable Compose fixture only."""
import argparse
import json
import os
import pathlib
import tempfile
from playwright.sync_api import sync_playwright
from admin_focus_browser import verify_live_navigation
from browser_public_account import sign_in
from media_browser_helpers import choose_files, selected_targets

parser = argparse.ArgumentParser()
parser.add_argument('--base-url', required=True)
parser.add_argument('--fixtures', type=pathlib.Path, required=True)
args = parser.parse_args()
if args.base_url != 'https://business.fixture.test' or not __debug__:
    raise SystemExit('Requires the private HTTPS browser fixture and Python assertions')
key = os.environ.pop('ADMIN_KEY')
output = args.fixtures.parent / 'plain-results' / 'priority'
output.mkdir(parents=True, exist_ok=True)
proof = []


def call(page, route, body=None):
    return page.evaluate('''async ({route,body}) => api('/api/v1/media/admin/'+route,
        body ? {method:'POST',headers:requestHeaders(),body:JSON.stringify(body)} : {})''', {'route': route, 'body': body})


def prepare_catalog(page):
    page.locator('.admin-module[data-admin-module="media"] .module-heading').click()
    page.locator('#uploadSiteType').wait_for(state='visible')
    page.wait_for_function('() => uploadPoolReady')
    pool = page.evaluate('() => refreshUploadSiteTypes()')
    primary, = [d for d in pool['upload_destinations'] if d['site_type'] == 'primary' and d['writable']]
    page.locator('#uploadSiteType').select_option(primary['member_id'])
    page.locator('.tree-row[data-path="music"]').dblclick()
    page.wait_for_function("() => currentPath === 'music'")
    audio = (args.fixtures / 'plain-fixture' / '02-second.mp3').read_bytes()
    # Use the real folder picker in bounded batches on small test hosts.
    # These files exist only on the browser side, never under the server data root.
    def upload(folder, filenames):
        with tempfile.TemporaryDirectory(dir=output) as temp:
            directory = pathlib.Path(temp) / folder
            directory.mkdir()
            for name in filenames:
                (directory / name).write_bytes(audio)
            choose_files(page, '#uploadFolder', str(directory), len(filenames))
            # Successive batches share a folder name. Wait for this batch's last
            # file so an earlier summary cannot satisfy the completion check.
            page.wait_for_function(
                "name => !uploadRunning && document.getElementById('uploadResults').textContent.includes(name)",
                arg=filenames[-1], timeout=90000)
            assert page.locator('#uploadResults .upload-result.ok').count() == len(filenames)

    upload('drag', ['a.mp3', 'b.mp3', 'c.mp3', 'd.mp3'])
    upload('aa-folder', ['one.mp3'])
    upload('zz-folder', ['one.mp3'])
    for start in range(0, 205, 41):
        upload('pages', [f'{i:04d}.mp3' for i in range(start, start + 41)])
    assert len(call(page, 'priority-order?scope=music/pages&kind=media')['items']) == 205
    proof.append('primary-folder-uploads')


def open_scope(page, scope):
    page.evaluate('scope => { priorityScope=scope; priorityPage=1; $("prioritySearch").value=""; return loadMediaPriority(true); }', scope)
    page.wait_for_function('() => !priorityLoading')


def names(page, kind='media'):
    return page.locator(f'[data-priority-kind="{kind}"]').evaluate_all('(rows)=>rows.map(row=>row.dataset.priorityPath.split("/").pop())')


def set_priority(page, name, value):
    path = f'music/drag/{name}.mp3'
    target, = selected_targets(page, [path])
    result = call(page, 'media-priority', {'media_path': path, 'resource_id': target['resource_id'], 'value': value})
    assert result['media_id'] == target['resource_id'] and result['preference'] == value


def reset(page):
    for name, value in [('a', 100), ('b', 100), ('c', 101), ('d', 99)]:
        set_priority(page, name, value)
    open_scope(page, 'music/drag')
    assert names(page) == ['c.mp3', 'a.mp3', 'b.mp3', 'd.mp3']


def row(page, name, kind='media'):
    return page.locator(f'[data-priority-kind="{kind}"][data-priority-path$="/{name}"]')


def wait_saved(page):
    page.wait_for_function('() => !document.querySelector("#priorityPanel").hasAttribute("aria-busy") && /已保存/.test(document.querySelector("#prioritySaveState").textContent)')


def mouse_move(page, name, before, cancel=False):
    page.wait_for_timeout(220)
    source = row(page, name).locator('.priority-drag-handle').bounding_box()
    destination = row(page, before).bounding_box()
    page.mouse.move(source['x'] + source['width'] / 2, source['y'] + source['height'] / 2)
    page.mouse.down()
    page.mouse.move(source['x'] + source['width'] / 2, destination['y'] + 4, steps=16)
    page.wait_for_timeout(100)
    if cancel:
        page.keyboard.press('Escape')
    page.mouse.up()


with sync_playwright() as driver:
    browser = driver.chromium.launch(executable_path=os.environ.get('PLAYWRIGHT_CHROMIUM_EXECUTABLE'),
                                     headless=True, args=['--no-sandbox', '--no-proxy-server'])
    context = browser.new_context(viewport={'width': 1360, 'height': 900})
    assert context.request.post(args.base_url + '/api/v1/media/admin/elevate', form={'token': key}).ok
    page = context.new_page()
    errors = []
    page.on('pageerror', lambda error: errors.append(str(error)))
    page.goto(args.base_url + '/api/v1/media/admin/', wait_until='networkidle')
    page.wait_for_function('() => !!window.FrontierPriorityDrag')
    site_status = call(page, 'site/maintenance')
    assert site_status['maintenance'] is False
    # The TLS Admin session alone must not authorize a maintenance write.
    response = context.request.post(args.base_url + '/api/v1/media/admin/site/maintenance', data={'enabled': True})
    assert response.status == 403 and call(page, 'site/maintenance')['maintenance'] is False
    proof.append('maintenance-rejects-missing-csrf')
    prepare_catalog(page)
    page.locator('[data-module-target="priority"]').click()
    page.wait_for_timeout(400)
    reset(page)
    page.screenshot(path=str(output / 'before-drag.png'))
    mouse_move(page, 'c.mp3', 'b.mp3')
    wait_saved(page)
    assert names(page) == ['a.mp3', 'c.mp3', 'b.mp3', 'd.mp3']
    order = call(page, 'priority-order?scope=music/drag&kind=media')
    assert [(i['path'].split('/')[-1], i['preference']) for i in order['items']] == [('a.mp3', 101), ('c.mp3', 101), ('b.mp3', 100), ('d.mp3', 99)]
    catalog = (args.base_url + '/api/v1/media/catalog/media?media_type=music&path=music/drag'
               '&playback_session_id=20512c3b-5340-4185-b76d-20402279482a')
    assert context.request.get(catalog, max_redirects=0).status == 401
    visitor = browser.new_context()
    try:
        sign_in(visitor, args.base_url)
        response = visitor.request.get(catalog, max_redirects=0)
        assert response.status == 200
        public_order = [item['media_path'].split('/')[-1] for item in response.json()['entries']]
    finally:
        visitor.close()
    assert public_order == ['a.mp3', 'c.mp3', 'b.mp3', 'd.mp3']
    page.reload()
    page.wait_for_function('() => !!window.FrontierPriorityDrag')
    page.locator('[data-module-target="priority"]').click()
    open_scope(page, 'music/drag')
    assert names(page) == public_order
    expected_modules = ['media','priority','lyrics','users','security','network','nodes','nodeRouting','site','key','brand']
    assert page.locator('.admin-console > .admin-module').evaluate_all('(modules)=>modules.map(module=>module.dataset.adminModule)') == expected_modules
    assert page.locator('#adminModuleLinks button').evaluate_all('(buttons)=>buttons.map(button=>button.dataset.moduleTarget)') == expected_modules
    proof.append('mouse-drag-equal-priority-and-99-neighbour')
    page.screenshot(path=str(output / 'desktop.png'))
    row(page, 'b.mp3').locator('.priority-drag-handle').focus()
    page.keyboard.press('ArrowUp')
    wait_saved(page)
    assert names(page) == ['a.mp3', 'b.mp3', 'c.mp3', 'd.mp3']
    before = call(page, 'priority-order?scope=music/drag&kind=media')['revision']
    mouse_move(page, 'a.mp3', 'd.mp3', cancel=True)
    assert call(page, 'priority-order?scope=music/drag&kind=media')['revision'] == before
    assert names(page) == ['a.mp3', 'b.mp3', 'c.mp3', 'd.mp3']
    assert page.locator('.priority-drag-ghost').count() == 0
    proof.append('keyboard-move-and-Escape-cancel')

    # A real competing Admin update invalidates this page's full-scope revision.
    set_priority(page, 'd', 7)
    with page.expect_response(lambda response: response.url.endswith('/admin/priority-order')
                              and response.request.method == 'POST') as stale:
        mouse_move(page, 'c.mp3', 'a.mp3')
    assert stale.value.status == 409
    page.wait_for_function('() => /排序已被修改/.test(document.querySelector("#prioritySaveState").textContent)')
    assert names(page) == ['a.mp3', 'b.mp3', 'c.mp3', 'd.mp3']
    assert call(page, 'priority-order?scope=music/drag&kind=media')['items'][-1]['preference'] == 7
    proof.append('real-stale-409-display-rollback')
    reset(page)
    before = call(page, 'priority-order?scope=music/drag&kind=media')['revision']
    page.route('**/admin/priority-order', lambda route: route.abort() if route.request.method == 'POST' else route.continue_())
    mouse_move(page, 'c.mp3', 'b.mp3')
    page.wait_for_function('() => /恢复显示顺序/.test(document.querySelector("#prioritySaveState").textContent)')
    assert names(page) == ['c.mp3', 'a.mp3', 'b.mp3', 'd.mp3']
    page.unroute('**/admin/priority-order')
    assert call(page, 'priority-order?scope=music/drag&kind=media')['revision'] == before
    proof.append('network-failure-display-rollback')

    numeric = row(page, 'b.mp3').locator('input[type="number"]')
    numeric.fill('500000')
    numeric.press('Tab')
    page.wait_for_function('''() => !priorityLoading && document.querySelector('[data-priority-kind=media]').dataset.priorityPath==='music/drag/b.mp3'
        && document.querySelector('[data-priority-path="music/drag/b.mp3"] input[type=number]').value==='500000' ''')
    assert call(page, 'priority-order?scope=music/drag&kind=media')['items'][0]['preference'] == 500000
    open_scope(page, 'music')
    assert page.locator('.priority-directory-row .priority-drag-handle').count() >= 2
    row(page, 'zz-folder', 'directory').locator('input[type="number"]').fill('500000')
    row(page, 'zz-folder', 'directory').locator('input[type="number"]').press('Tab')
    page.wait_for_function('() => !priorityLoading && document.querySelector("[data-priority-kind=directory]").dataset.priorityPath==="music/zz-folder"')
    row(page, 'aa-folder', 'directory').locator('.priority-drag-handle').focus()
    page.keyboard.press('ArrowUp')
    wait_saved(page)
    proof.append('media-and-directory-exact-500000-entry-and-directory-keyboard')

    open_scope(page, 'music/pages')
    assert len(names(page)) == 100
    state = call(page, 'priority-order?scope=music/pages&kind=media')
    assert len(state['items']) == 205
    handle = row(page, '0000.mp3').locator('.priority-drag-handle').bounding_box()
    bounds = page.locator('#priorityList').bounding_box()
    page.mouse.move(handle['x'] + 10, handle['y'] + 15); page.mouse.down()
    page.mouse.move(handle['x'] + 10, bounds['y'] + bounds['height'] - 4, steps=12)
    page.wait_for_timeout(500)
    assert page.locator('#priorityList').evaluate('(list)=>list.scrollTop') > 0
    page.keyboard.press('Escape'); page.mouse.up()
    assert call(page, 'priority-order?scope=music/pages&kind=media')['revision'] == state['revision']
    page.locator('#prioritySearch').fill('000')
    page.locator('#priorityFilterForm button[type="submit"]').click()
    page.wait_for_function('() => !priorityLoading && document.querySelector("#priorityDragHint").textContent.includes("搜索")')
    assert page.locator('.priority-drag-handle').count() == 0
    proof.append('off-page-snapshot-edge-autoscroll-cancel-search-boundary')

    # Touch uses real Chrome touch input, including pointer capture and scrolling.
    mobile = browser.new_context(viewport={'width': 390, 'height': 844}, has_touch=True, is_mobile=True, reduced_motion='reduce')
    assert mobile.request.post(args.base_url + '/api/v1/media/admin/elevate', form={'token': key}).ok
    phone = mobile.new_page(); phone.on('pageerror', lambda error: errors.append(str(error)))
    phone.goto(args.base_url + '/api/v1/media/admin/')
    phone.wait_for_function('() => !!window.FrontierPriorityDrag')
    phone.locator('#adminNavigationToggle').click()
    phone.locator('[data-module-target="priority"]').click()
    phone.wait_for_timeout(300)
    reset(phone)
    source = row(phone, 'c.mp3').locator('.priority-drag-handle').bounding_box()
    destination = row(phone, 'b.mp3').bounding_box()
    client = mobile.new_cdp_session(phone)
    x, y = source['x'] + 12, source['y'] + 18
    client.send('Input.dispatchTouchEvent', {'type': 'touchStart', 'touchPoints': [{'x': x, 'y': y}]})
    for i in range(1, 13):
        target = y + (destination['y'] + 4 - y) * i / 12
        client.send('Input.dispatchTouchEvent', {'type': 'touchMove', 'touchPoints': [{'x': x, 'y': target}]})
        phone.wait_for_timeout(16)
    client.send('Input.dispatchTouchEvent', {'type': 'touchEnd', 'touchPoints': []})
    wait_saved(phone)
    assert names(phone) == ['a.mp3', 'c.mp3', 'b.mp3', 'd.mp3']
    assert phone.evaluate('document.documentElement.scrollWidth<=innerWidth')
    assert phone.evaluate('''() => [...document.querySelectorAll('[data-priority-kind]')].every(row=>{
        const r=row.getBoundingClientRect(), control=row.querySelector('.priority-control').getBoundingClientRect();
        return control.top>=r.top && control.bottom<=r.bottom+1;
    })'''), 'mobile priority controls must remain inside their complete row'
    assert phone.locator('#adminNavigationToggle').bounding_box()['y'] < 56
    assert phone.locator('#priorityPanel .module-heading').bounding_box()['y'] >= 56, 'toolbar must not cover the module title'
    assert phone.locator('[data-module-target="priority"]').get_attribute('aria-current') == 'true'
    phone.screenshot(path=str(output / 'mobile.png'))
    proof.append('real-touch-drag-mobile-layout-and-reduced-motion')
    verify_live_navigation(page)
    verify_live_navigation(phone)
    proof.append('bidirectional-live-module-navigation-desktop-and-mobile')
    assert not errors, errors
    context.close(); mobile.close(); browser.close()
(output / 'result.json').write_text(json.dumps({'passed': proof, 'browser_errors': errors}, ensure_ascii=False, indent=2))
print(json.dumps({'passed': proof, 'browser_errors': errors}))
