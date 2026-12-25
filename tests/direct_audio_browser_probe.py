"""Read-only Direct MP3 probe for a disposable local fixture.

Example:
    python tests/direct_audio_browser_probe.py --base-url https://business.fixture.test \
        --path music/example --title example --source static/js/audio-continuous-stream.js

The probe uses real catalog/redirect/CORS/media responses. It never uploads or
changes server configuration. No capability URLs or media bytes are saved.
"""
from __future__ import annotations

import argparse
import json
import math
import os
from pathlib import Path
import re
from urllib.parse import parse_qs, urlencode, urlsplit

from playwright.sync_api import sync_playwright
from media_browser_helpers import isolated_origin
from media_native_browser import regular


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--path", required=True)
    parser.add_argument("--title", required=True)
    parser.add_argument("--source", type=Path)
    parser.add_argument("--duration", type=float, default=75)
    parser.add_argument("--bandwidth", type=int, default=30000)
    parser.add_argument("--expect-smooth", action="store_true")
    args = parser.parse_args()
    if not __debug__:
        parser.error("browser acceptance requires Python assertions")
    if not math.isfinite(args.duration) or args.duration < 1 or args.bandwidth < 0:
        parser.error("duration must be at least one second and bandwidth must be nonnegative")
    base = isolated_origin(args.base_url)
    url = base + "/api/v1/media/music/category?" + urlencode({"path": args.path})
    os.environ.pop("ADMIN_KEY", None)
    if args.source:
        path = args.source.absolute()
        source = regular(path, path.parent, 4 * 1024 * 1024).decode("utf-8")
    responses = []
    with sync_playwright() as playwright:
        options = {"headless": True, "args": ["--autoplay-policy=no-user-gesture-required",
                                             "--no-proxy-server", "--disable-background-networking"]}
        if os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE"):
            options["executable_path"] = os.environ["PLAYWRIGHT_CHROMIUM_EXECUTABLE"]
        browser = playwright.chromium.launch(**options)
        try:
            page = browser.new_page()

            def catalog(route):
                response = route.fetch(max_redirects=0)
                data = response.json()
                assert any(item["title"] == args.title for item in data["entries"]), "Track not found"
                data["entries"].sort(key=lambda item: item["title"] != args.title)
                route.fulfill(response=response, json=data)

            def response_seen(response):
                parsed = urlsplit(response.url)
                if parsed.path.startswith("/internal/v1/media/"):
                    fields = parse_qs(parsed.query, keep_blank_values=True)
                    valid = re.fullmatch(r"/internal/v1/media/[a-f0-9]{64}", parsed.path)
                    responses.append({"authorized": bool(valid and not parsed.fragment and
                                      len(fields.get("token", [])) == 1 and fields["token"][0] and len(fields) == 1),
                                      "owner": parsed.netloc != urlsplit(base).netloc,
                                      "status": response.status, "range": response.headers.get("content-range", "")})

            page.route(base + "/api/v1/media/catalog/media?**", catalog)
            page.context.on("response", response_seen)
            if args.source:
                page.route(base + "/static/js/audio-continuous-stream.js*", lambda route: route.fulfill(
                    status=200, content_type="application/javascript", body=source,
                ))
            cdp = page.context.new_cdp_session(page)
            cdp.send("Network.enable")
            if args.bandwidth:
                cdp.send("Network.emulateNetworkConditions", {
                    "offline": False, "latency": 80,
                    "downloadThroughput": args.bandwidth, "uploadThroughput": 1000000,
                })
            page.add_init_script("""
                document.addEventListener('DOMContentLoaded', () => {
                    window.__directProbe = [];
                    const bind = () => {
                        const video = document.querySelector('video');
                        if (!video) return setTimeout(bind, 50);
                        for (const event of ['waiting', 'playing', 'error']) {
                            video.addEventListener(event, () => window.__directProbe.push({
                                event, time: video.currentTime, at: performance.now(),
                            }));
                        }
                    };
                    bind();
                });
            """)
            page.goto(url, wait_until="domcontentloaded")
            assert page.url.startswith(base + "/"), "Unexpected fixture redirect"
            page.wait_for_function("() => typeof art !== 'undefined' && art && art.video.currentTime > 0.1", timeout=60000)
            started = page.evaluate("art.video.currentTime")
            samples = []
            for _ in range(math.ceil(args.duration * 4)):
                page.wait_for_timeout(250)
                samples.append(page.evaluate("""() => ({
                    time: art.video.currentTime, ready: art.video.readyState,
                    ahead: window.frontierCloudContinuousAudio.status().buffered_ahead_seconds,
                    quota: window.frontierCloudContinuousAudio.status().quota_wait_count,
                })"""))
            events = page.evaluate("window.__directProbe")
            stalls = [event for event in events if event["event"] == "waiting" and event["time"] > 0.1]
            result = {
                "override": bool(args.source), "title": args.title,
                "bandwidth_bytes_per_second": args.bandwidth,
                "sample_seconds": args.duration, "played_seconds": samples[-1]["time"] - started,
                "stall_count": len(stalls), "events": events,
                "min_ahead_seconds": min(sample["ahead"] for sample in samples),
                "max_ahead_seconds": max(sample["ahead"] for sample in samples),
                "quota_wait_count": max(sample["quota"] for sample in samples),
                "retry": page.evaluate("window.frontierCloudContinuousFetchRetry.status()"),
                "direct_responses": responses,
            }
            print(json.dumps(result, ensure_ascii=False), flush=True)
            assert all(item["authorized"] for item in responses), "Unexpected owner byte URL"
            if args.expect_smooth:
                assert any(item["owner"] and (item["status"] == 200 or item["status"] == 206 and item["range"]) for item in responses), "No Direct owner stream response observed"
                assert not stalls, "Direct playback starved after startup"
                assert result["played_seconds"] >= args.duration * 0.95, "Playback clock did not advance continuously"
                assert not any(event["event"] == "error" for event in events), "Media decode failed"
        finally:
            browser.close()


if __name__ == "__main__":
    main()
