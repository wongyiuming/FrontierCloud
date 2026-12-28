#!/usr/bin/env python3
"""Check the real public and Admin UI on the disposable HTTPS Master.

The priority drag matrix lives in admin_priority_browser.py. This gate checks
the public ordering and identity of a managed directory across a rename.
browser_security_smoke.py verifies the maintenance CSP separately. Here the
operator uses the actual UI buttons and a public visitor uses the retry link.
"""
from __future__ import annotations

import argparse
import os
from pathlib import Path
import tempfile
import uuid

from playwright.sync_api import sync_playwright

from browser_public_account import sign_in

from admin_focus_browser import geometry
from media_browser_helpers import choose_files, delete_file, stream_path
from media_native_browser import regular

BASE_URL = "https://business.fixture.test"
EXPECTED_ADMIN_MODULE_ORDER = [
    "media", "priority", "lyrics", "users", "security", "network",
    "nodes", "nodeRouting", "site", "key", "brand",
]


def require(value: bool, message: str) -> None:
    if not value:
        raise AssertionError(message)


def wait_image(page, selector: str) -> None:
    page.locator(selector).wait_for(state="visible", timeout=15000)
    page.wait_for_function(
        "selector => { const image = document.querySelector(selector); return image && image.complete && image.naturalWidth > 0; }",
        arg=selector,
        timeout=15000,
    )


def home_hit_area_check(browser) -> None:
    context = browser.new_context(viewport={"width": 1792, "height": 860})
    page = context.new_page()
    page.goto(BASE_URL + "/api/v1/media/", wait_until="load")
    wait_image(page, 'img[src*="/brand/logo/entertainment"]')
    geometry = page.evaluate("""
        () => {
            const brand = document.querySelector('.brand-main').getBoundingClientRect();
            const cards = [...document.querySelectorAll('a.card')].map(card => {
                const rect = card.getBoundingClientRect();
                const points = [
                    [rect.left + 18, rect.top + 18],
                    [rect.right - 18, rect.bottom - 18],
                    [rect.left + rect.width / 2, rect.top + rect.height / 2],
                ];
                return {
                    width: rect.width,
                    height: rect.height,
                    hit: points.every(([x, y]) => document.elementFromPoint(x, y)?.closest('a.card') === card),
                };
            });
            return {width: innerWidth, height: innerHeight, brandHeight: brand.height, cards};
        }
    """)
    require(len(geometry["cards"]) == 2, "home must expose exactly two business cards")
    require(geometry["brandHeight"] < geometry["height"] * 0.22, "main entertainment logo must remain a small header")
    for index, card in enumerate(geometry["cards"]):
        require(card["width"] > geometry["width"] * 0.40, f"business card {index} lost horizontal hit area")
        require(card["height"] > geometry["height"] * 0.58, f"business card {index} lost vertical hit area")
        require(card["hit"], f"business card {index} is not clickable across its full visible area")
    ratio = geometry["cards"][0]["width"] / geometry["cards"][1]["width"]
    require(0.94 <= ratio <= 1.06, "music and media cards must split the remaining width evenly")
    context.close()


def logo_cross_page_cache_check(browser, cookies) -> None:
    context = browser.new_context(viewport={"width": 1280, "height": 800})
    context.add_cookies(cookies)
    page = context.new_page()
    session = context.new_cdp_session(page)
    session.send("Network.enable")
    versioned = []
    served_from_cache = set()

    def response_received(event):
        response = event.get("response") or {}
        url = str(response.get("url") or "")
        if url.startswith(BASE_URL + "/api/v1/media/brand/logo/music?v="):
            versioned.append({
                "requestId": str(event.get("requestId") or ""),
                "url": url,
                "status": int(response.get("status") or 0),
                "fromDiskCache": bool(response.get("fromDiskCache", False)),
            })

    def request_served_from_cache(event):
        request_id = str(event.get("requestId") or "")
        if request_id:
            served_from_cache.add(request_id)

    session.on("Network.responseReceived", response_received)
    session.on("Network.requestServedFromCache", request_served_from_cache)
    page.goto(BASE_URL + "/api/v1/media/", wait_until="load")
    wait_image(page, 'img[src*="/brand/logo/music"]')
    page.wait_for_timeout(300)
    require(versioned, "home did not resolve the music logo to a versioned immutable URL")
    first_url = versioned[-1]["url"]
    require("?v=" in first_url, "logo final URL must contain the content fingerprint")
    first_count = len(versioned)

    page.goto(BASE_URL + "/api/v1/media/music", wait_until="load")
    wait_image(page, 'img[src*="/brand/logo/music"]')
    page.wait_for_timeout(500)
    repeated = versioned[first_count:]
    if not repeated:
        # Chromium may reuse a decoded image without another versioned
        # response event. Require a matching zero-transfer image timing.
        cached = page.evaluate("""() => performance.getEntriesByType('resource').some(
            entry => entry.initiatorType === 'img' && entry.transferSize === 0 &&
                     new URL(entry.name).pathname === '/api/v1/media/brand/logo/music')""")
        require(cached, "secondary page has no evidence of music logo cache reuse")
    for item in repeated:
        require(item["url"] == first_url, "the same logo content changed URL between home and secondary page")
        require(
            item["requestId"] in served_from_cache or item["fromDiskCache"] or item["status"] == 304,
            "secondary page transferred the already-loaded versioned logo from the network again",
        )
    context.close()


def tesla_player_layout_check(browser, folder: str, cookies) -> None:
    context = browser.new_context(viewport={"width": 1792, "height": 860})
    context.add_cookies(cookies)
    page = context.new_page()
    page.goto(
        BASE_URL + "/api/v1/media/music/category?path=music%2F" + folder,
        wait_until="domcontentloaded",
    )
    page.wait_for_function("() => window.FrontierPlayerLayout && document.body.dataset.playerSidebarWidth", timeout=15000)
    page.wait_for_function(
        "() => Math.abs(document.querySelector('#playerSidebar').getBoundingClientRect().width - Number(document.body.dataset.playerSidebarWidth || 0)) <= 2",
        timeout=3000,
    )
    initial = page.evaluate("""
        () => ({
            viewport: window.FrontierPlayerLayout.metrics(),
            sidebar: document.querySelector('#playerSidebar').getBoundingClientRect().width,
            player: document.querySelector('#playerSection').getBoundingClientRect().width,
            declared: Number(document.body.dataset.playerSidebarWidth || 0),
        })
    """)
    require(initial["viewport"]["wideLayout"], "Tesla-sized viewport must use the wide player layout")
    require(280 <= initial["sidebar"] <= 330, f"Tesla sidebar is too wide or too narrow: {initial['sidebar']}")
    require(abs(initial["sidebar"] - initial["declared"]) <= 2, f"runtime sidebar width and rendered width diverged: rendered={initial['sidebar']}, declared={initial['declared']}")
    require(initial["player"] > initial["sidebar"] * 4, "player did not receive the dominant horizontal area")

    # Give the real player time to start without delaying the
    # initial width measurement beyond the 15-second idle deadline.
    page.keyboard.press("Shift")
    page.wait_for_timeout(15750)
    page.wait_for_function("() => document.body.classList.contains('sidebar-collapsed')", timeout=3000)
    page.wait_for_timeout(300)
    collapsed = page.evaluate("""
        () => ({
            sidebar: document.querySelector('#playerSidebar').getBoundingClientRect().width,
            player: document.querySelector('#playerSection').getBoundingClientRect().width,
            width: innerWidth,
        })
    """)
    require(collapsed["sidebar"] <= 1, "idle sidebar did not return its layout width to the player")
    require(collapsed["player"] >= initial["player"] + initial["sidebar"] * 0.85, "collapsed sidebar space was not reclaimed")

    page.wait_for_function("""() => typeof art !== 'undefined' && art?.currentTime > 0.1 &&
        window.frontierCloudContinuousAudio?.status().active_segment""", timeout=45000)
    require(page.evaluate("""name => currentMediaList.length === 1 &&
        currentMediaList[0].media_path === 'music/' + name + '/01-first.mp3' &&
        currentMediaList[0].url.startsWith('/api/v1/media/stream?')""", folder),
        "layout must be tested on the actual track")

    page.locator("#playerSection").click(position={"x": 200, "y": 200})
    page.wait_for_timeout(350)
    require(page.evaluate("document.body.classList.contains('sidebar-collapsed')"), "player interaction unexpectedly reopened the hidden queue")

    page.locator("#sidebarToggle").click()
    page.wait_for_function("() => !document.body.classList.contains('sidebar-collapsed')")
    page.wait_for_timeout(300)
    require(page.locator("#playerSidebar").bounding_box()["width"] >= 250, "explicit queue button did not restore the sidebar")

    page.set_viewport_size({"width": 1400, "height": 700})
    page.wait_for_function("() => document.body.dataset.playerViewport === '1400x700'", timeout=5000)
    page.wait_for_timeout(300)
    resized = page.locator("#playerSidebar").bounding_box()["width"]
    require(250 <= resized <= 285, f"runtime viewport resize did not recompute a compact sidebar: {resized}")

    page.set_viewport_size({"width": 600, "height": 900})
    page.wait_for_function("() => !window.FrontierPlayerLayout.metrics().wideLayout", timeout=5000)
    page.wait_for_function("() => document.querySelector('#playerSidebar').getBoundingClientRect().width >= 590", timeout=3000)
    require(page.locator("#sidebarToggle").evaluate("element => getComputedStyle(element).display") == "none", "portrait layout must hide the floating queue toggle")
    require(page.locator("#playerSidebar").bounding_box()["width"] >= 590, "portrait queue must return to the full-width stacked layout")
    context.close()


def admin_focus_check(page) -> None:
    page.goto(BASE_URL + "/api/v1/media/admin/", wait_until="networkidle")
    page.locator("#siteAccessPanel .module-heading").wait_for(state="visible", timeout=15000)
    page.locator('.admin-module[data-admin-module="brand"]').wait_for(state="attached", timeout=15000)
    page.locator("#renameDirectory").wait_for(state="attached", timeout=15000)
    page.wait_for_function(
        "expected => document.querySelectorAll('.admin-console > .admin-module').length === expected",
        arg=len(EXPECTED_ADMIN_MODULE_ORDER),
        timeout=15000,
    )
    module_order = page.evaluate("""
        () => [...document.querySelectorAll('.admin-console > .admin-module')]
            .map(item => item.dataset.adminModule)
    """)
    require(
        module_order == EXPECTED_ADMIN_MODULE_ORDER,
        f"Admin DOM module order changed: {module_order}",
    )
    visual_order = page.evaluate("""
        () => [...document.querySelectorAll('.admin-console > .admin-module')]
            .map(item => ({name: item.dataset.adminModule, top: item.getBoundingClientRect().top}))
            .sort((left, right) => left.top - right.top)
            .map(item => item.name)
    """)
    require(
        visual_order == EXPECTED_ADMIN_MODULE_ORDER,
        f"Admin visual module order changed: {visual_order}",
    )
    page.locator("#siteAccessPanel .module-heading").click()
    page.wait_for_function("() => document.querySelector('#siteAccessPanel').classList.contains('expanded')")
    page.wait_for_function("() => document.querySelector('#siteAccessState').textContent === '正常开放'", timeout=10000)
    settled = geometry(page, "site")
    require(abs(settled["top"] - settled["expected"]) <= 1.5 and settled["body"] == 0,
            "Admin site module did not settle at the scroll container's top")
    layout = page.evaluate("""
        () => {
            const viewport = innerHeight;
            const focused = document.querySelector('#siteAccessPanel').getBoundingClientRect();
            const expanded = [...document.querySelectorAll('.admin-module.expanded')].map(item => item.id || item.dataset.adminModule);
            const others = [...document.querySelectorAll('.admin-module:not(#siteAccessPanel)')].map(item => {
                const rect = item.getBoundingClientRect();
                return {
                    id: item.id || item.dataset.adminModule,
                    visible: Math.max(0, Math.min(viewport, rect.bottom) - Math.max(0, rect.top)),
                };
            });
            return {viewport, focused: {top: focused.top, height: focused.height}, expanded, others};
        }
    """)
    require(layout["expanded"] == ["siteAccessPanel"], f"Admin focus must leave exactly one expanded module: {layout['expanded']}")
    require(layout["focused"]["height"] >= layout["viewport"] - 40, "expanded Admin module does not own the viewport")
    visible_others = [item for item in layout["others"] if item["visible"] > 24]
    require(not visible_others, f"other Admin modules remained in the focused viewport: {visible_others}")
    require(page.locator("#siteEnterMaintenance").count() == 1, "site maintenance enter control is missing")
    require(page.locator("#siteEndMaintenance").count() == 1, "site maintenance exit control is missing")

    require(page.locator("#siteEnterMaintenance").is_enabled() and
            page.locator("#siteEndMaintenance").is_disabled(), "unexpected initial maintenance controls")


def folder_priority_rename_check(admin, visitor, fixtures: Path) -> tuple[str, str]:
    # Use the same real Admin picker helper as admin_priority_browser.py.
    # The fixture directory is read-only. The two browser-side folders are
    # temporary and never touch the application's managed data volume.
    admin.locator('[data-module-target="media"]').click()
    admin.locator("#uploadSiteType").wait_for(state="visible")
    admin.wait_for_function("() => uploadPoolReady")
    pool = admin.evaluate("() => refreshUploadSiteTypes()")
    primary, = [d for d in pool["upload_destinations"] if d["site_type"] == "primary" and d["writable"]]
    admin.locator("#uploadSiteType").select_option(primary["member_id"])
    admin.locator('.tree-row[data-path="music"]').dblclick()
    admin.wait_for_function("() => currentPath === 'music'")

    audio = regular(fixtures / "plain-fixture/01-first.mp3", fixtures, 32 * 1024 * 1024)
    suffix = uuid.uuid4().hex
    first, second, renamed = ("ui-" + prefix + "-" + suffix for prefix in ("aa", "zz", "mm"))
    with tempfile.TemporaryDirectory(prefix="fc-ui-") as temp:
        for name in (first, second):
            directory = Path(temp) / name
            directory.mkdir()
            (directory / "01-first.mp3").write_bytes(audio)
            choose_files(admin, "#uploadFolder", str(directory), 1)

    def categories():
        response = visitor.request.get(BASE_URL + "/api/v1/media/catalog/categories?media_type=music", max_redirects=0)
        require(response.status == 200, "public visitor could not read the music categories")
        return [item["name"] for item in response.json()["entries"]]

    def track(name):
        response = visitor.request.get(BASE_URL + "/api/v1/media/catalog/media", params={
            "media_type": "music", "path": "music/" + name, "playback_session_id": str(uuid.uuid4()),
        }, max_redirects=0)
        require(response.status == 200, "public catalog unavailable")
        entry, = response.json()["entries"]
        require(entry["media_path"] == f"music/{name}/01-first.mp3" and stream_path(entry),
                "the catalog did not reflect its current managed path")
        return entry["media_id"], entry.get("resource_id"), entry["object_id"]

    def post(route, body):
        return admin.evaluate("""async ({route,body}) => api('/api/v1/media/admin/' + route, {
            method:'POST', headers:requestHeaders(), body:JSON.stringify(body)
        })""", {"route": route, "body": body})

    initial = categories()
    require(initial.index(first) < initial.index(second), "equal-priority folders are not ordered by name")
    original = track(second)
    post("directory-priority", {"path": "music/" + second, "value": 77})
    ranked = categories()
    require(ranked.index(second) < ranked.index(first), "folder priority did not change public ordering")
    result = post("directory/rename", {"path": "music/" + second, "new_name": renamed})
    require(result["new_path"] == "music/" + renamed, "rename API returned the wrong path")
    after = categories()
    require(second not in after and after.index(renamed) < after.index(first),
            "public catalog kept the old name or lost the folder priority")
    priorities = admin.evaluate("() => api('/api/v1/media/admin/directory-priorities?scope=music')")
    values = {entry["path"]: entry["preference"] for entry in priorities["items"]}
    require("music/" + second not in values and values.get("music/" + renamed) == 77,
            "folder priority did not migrate to the renamed path")
    require(track(renamed) == original, "renaming the folder changed the track identity")
    return renamed, first


def maintenance_page_check(browser, admin) -> None:
    admin.locator('[data-module-target="site"]').click()
    admin.locator("#siteEnterMaintenance").wait_for(state="visible")
    geometry(admin, "site")
    context = browser.new_context(viewport={"width": 1280, "height": 800})
    page = context.new_page()

    def toggle(enabled):
        selector = "#siteEnterMaintenance" if enabled else "#siteEndMaintenance"
        admin.once("dialog", lambda dialog: dialog.accept())
        with admin.expect_response(lambda r: r.url == BASE_URL + "/api/v1/media/admin/site/maintenance"
                                   and r.request.method == "POST", timeout=15000) as change:
            admin.locator(selector).click()
        response = change.value
        require(response.status == 200 and response.json()["maintenance"] is enabled,
                "Admin maintenance control did not commit the requested state")
        admin.wait_for_function("text => document.querySelector('#siteAccessState').textContent === text",
                                arg="维护中" if enabled else "正常开放", timeout=10000)

    try:
        toggle(True)
        try:
            response = page.goto(BASE_URL + "/api/v1/media/", wait_until="domcontentloaded")
            require(response is not None and response.status == 503, "public page missed the Nginx maintenance gate")
            require(page.locator("h1").inner_text() == "网站维护中", "maintenance page headline is missing")
            require("前沿娱乐" in page.locator(".brand").inner_text(), "maintenance page lost the product brand")
            require(page.locator("#retry").is_visible(), "maintenance page retry control is not visible")
            text = page.locator("body").inner_text()
            require(page.locator(".hint").count() == 0, "maintenance page restored the administrator hint")
            require("当前公共服务已暂时关闭" not in text and "Admin → 站点开放状态" not in text,
                    "maintenance page exposed removed operator instructions")
        finally:
            toggle(False)
        with page.expect_navigation(wait_until="domcontentloaded", timeout=10000) as navigation:
            page.locator("#retry").click()
        require(navigation.value.status == 200, "retry did not return to the public site")
        require(page.locator("a.card").count() == 2, "public home did not recover after maintenance ended")
    finally:
        context.close()


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True, choices=[BASE_URL])
    parser.add_argument("--fixtures", type=Path, required=True)
    args = parser.parse_args()
    if not __debug__:
        raise SystemExit("Browser regression requires Python assertions")
    key = os.environ.pop("ADMIN_KEY")
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(
            executable_path=os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE"),
            headless=True, args=["--no-sandbox", "--no-proxy-server", "--autoplay-policy=no-user-gesture-required"],
        )
        try:
            home_hit_area_check(browser)
            control = browser.new_context(viewport={"width": 1280, "height": 800})
            visitor = browser.new_context()
            cookies = sign_in(visitor, BASE_URL)
            logo_cross_page_cache_check(browser, cookies)
            response = control.request.post(BASE_URL + "/api/v1/media/admin/elevate",
                                            form={"token": key}, max_redirects=0)
            require(response.status == 200, f"Admin elevation failed: HTTP {response.status}")
            denied = visitor.request.get(BASE_URL + "/api/v1/media/admin/storage-pool", max_redirects=0)
            require(denied.status in (401, 403), "public visitor unexpectedly gained Admin privileges")
            admin = control.new_page()
            errors = []
            admin.on("pageerror", lambda error: errors.append(error.name))
            admin_focus_check(admin)
            renamed, first = folder_priority_rename_check(admin, visitor, args.fixtures.absolute())
            visitor.close()
            try:
                tesla_player_layout_check(browser, renamed, cookies)
            finally:
                for folder in (first, renamed):
                    delete_file(admin, f"music/{folder}/01-first.mp3")
            maintenance_page_check(browser, admin)
            require(not errors, f"Admin script errors: {errors}")
            control.close()
        finally:
            browser.close()
    print("PASS: public hit area, cached logo, queue layout, Admin order and focus, "
          "directory priority across rename, maintenance UI and public retry")


if __name__ == "__main__":
    main()
