"""Shared helpers for private, temporary browser fixtures only."""
import ipaddress
import pathlib
import re
import time
import urllib.parse


def wait_for_target(page, ready, *, timeout=30000):
    """Dismiss a new visit's optional resume offer within the page's readiness deadline."""
    deadline = time.monotonic() + timeout / 1000
    close = 'dialog.music-resume[open] .resume-close'

    def remaining():
        return max(1, int((deadline - time.monotonic()) * 1000))

    result = page.wait_for_function(
        f"""() => document.querySelector('{close}') ? 'offer' : ({ready})() && 'ready'""",
        timeout=remaining())
    if result.json_value() == 'offer':
        page.locator(close).click(timeout=remaining())
        page.wait_for_function(ready, timeout=remaining())


def isolated_origin(value):
    """Accept explicit loopback listeners and the private browser TLS fixture."""
    if value in ('https://business.fixture.test', 'https://business.fixture.test/'):
        return 'https://business.fixture.test'
    match = re.fullmatch(r'https?://127\.0\.0\.1:([1-9][0-9]{0,4})/?', value)
    if not match or int(match[1]) > 65535:
        raise ValueError('use a loopback listener with an explicit port or the private browser TLS fixture')
    # Chromium omits default ports from request URLs and page origins.
    parsed = urllib.parse.urlsplit(value)
    if parsed.port == {'http': 80, 'https': 443}[parsed.scheme]:
        return parsed.scheme + '://127.0.0.1'
    return value.rstrip('/')


def storage_owners(fleet):
    """Admit the four exact private storage nodes built by isolated_storage_fleet.py."""
    if not isinstance(fleet, dict) or set(fleet) != {'direct', 'relay'}:
        raise ValueError('unexpected fleet')
    owners = []
    for mode, offset in (('direct', 1), ('relay', 3)):
        if not isinstance(fleet[mode], list) or len(fleet[mode]) != 2:
            raise ValueError('expected two owners per transport')
        for index, owner in enumerate(fleet[mode], offset):
            host = f's{index}.fixture.test'
            origin = 'https://' + host + (':8443' if mode == 'relay' else '')
            if not isinstance(owner, dict) or owner.get('host') != host or owner.get('origin') != origin \
                    or owner.get('transport') != mode.title() or not re.fullmatch('[0-9a-f]{32}', owner.get('member_id', '')):
                raise ValueError('unexpected owner or transport')
            ip = ipaddress.IPv4Address(owner.get('ip', ''))
            if not ip.is_private or ip.is_loopback or ip.is_unspecified or ip.is_multicast or ip.is_link_local:
                raise ValueError('private Docker bridge IPv4 required')
            owners.append(owner)
    if len({node['member_id'] for node in owners}) != 4 or len({node['ip'] for node in owners}) != 4:
        raise ValueError('duplicate storage owner or host')
    return owners


def choose_files(page, button, files, expected_success):
    page.locator('#uploadBtn').click()
    with page.expect_file_chooser() as chooser:
        page.locator(button).click()
    chooser.value.set_files(files)
    name = files['name'] if isinstance(files, dict) else pathlib.Path(files).name
    page.wait_for_function(
        "name => !uploadRunning && document.getElementById('uploadResults').textContent.includes(name)",
        arg=name, timeout=180000)
    summary = page.locator('#uploadSummary').text_content()
    assert summary == f'完成：成功 {expected_success}，失败 {int(not expected_success)}', summary


def selected_targets(admin, paths):
    return admin.evaluate("""async paths => Promise.all(paths.map(async path => {
        const parent = path.slice(0,path.lastIndexOf('/'));
        const tree = await api('/api/v1/media/admin/tree?path='+encodeURIComponent(parent));
        const item = tree.items.find(entry => entry.path === path);
        if (!item?.media_id) throw new Error('Missing resource identity for '+path);
        return {path, resource_id:item.media_id, kind:item.kind};
    }))""", paths)


def post(admin, route, body):
    return admin.evaluate("""async ({route, body}) => api('/api/v1/media/admin/' + route, {
        method:'POST', headers:requestHeaders(), body:JSON.stringify(body)
    })""", {'route': route, 'body': body})


def delete_file(admin, path):
    result = post(admin, 'delete', {'paths': [path]})
    assert result['deleted'] == 1 and not result.get('pending_delete'), result


def stream_path(entry):
    """Validate catalog origin, route and object binding before a fixture read."""
    route = urllib.parse.urlsplit(entry['url'])
    if (not entry['url'].startswith('/api/v1/media/stream?') or route.scheme or route.netloc
            or route.fragment or route.path != '/api/v1/media/stream'):
        raise ValueError('unexpected media origin or route')
    fields = urllib.parse.parse_qs(route.query, strict_parsing=True, keep_blank_values=True)
    expected = {'file_path': [entry['media_path']]}
    if entry.get('resource_id'):
        expected['resource_id'] = [entry['resource_id']]
    if fields != expected:
        raise ValueError('unexpected media path or identity')
    return entry['url']
