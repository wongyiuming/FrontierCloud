// Run with FC_CHROME_EXECUTABLE and FC_FFMPEG when not installed in the default locations.
// Use the shipped layout and player in a touch-enabled Chromium context with synthetic media.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {attachMarkerProbe, markerTrack} from './music_position_audio.mjs';

const {chromium} = createRequire(import.meta.url)('playwright');
const asset = name => readFileSync(new URL('../static/' + name, import.meta.url), 'utf8');
const audio = markerTrack({durationMs: 20000, mode: 'mp3'});
const tracks = Array.from({length: 100}, (_, index) => ({
    media_id: String(index), resource_id: String(index), type: 'audio',
    media_path: 'music/' + index + '.mp3', url: '/' + index + '.mp3',
    title: 'Sample ' + index, artist: 'Fixture', size_bytes: audio.length,
}));
const html = asset('media/audio-player.html').split('<script')[0]
    .replace('{{PLAYER_CSS_URL}}', '/static/css/player.css')
    + '<script>Object.assign(window, {PLAYER_KIND:"audio", playbackSessionId:"test",'
    + 'currentMediaList:' + JSON.stringify(tracks) + '});</script>'
    + ['player', 'audio-continuous-stream', 'lyrics-window', 'player-layout']
        .map(name => '<script src="/static/js/' + name + '.js"></script>').join('')
    + '</body></html>';
const browser = await chromium.launch({executablePath: process.env.FC_CHROME_EXECUTABLE || undefined});
try {
    const page = await browser.newPage({isMobile: true, hasTouch: true, viewport: {width: 390, height: 844}});
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.route('**/*', route => {
        const path = new URL(route.request().url()).pathname;
        if (path === '/') return route.fulfill({contentType: 'text/html; charset=utf-8', body: html});
        if (path.startsWith('/static/')) return route.fulfill({
            contentType: path.endsWith('.css') ? 'text/css' : 'application/javascript',
            body: asset(path.slice(8)),
        });
        if (path.endsWith('.mp3')) return route.fulfill({
            contentType: 'audio/mpeg', body: audio, headers: {'X-Media-Read-Ahead': '300'},
        });
        return route.fulfill({status: 404});
    });
    await page.goto('http://127.0.0.1/');
    // A cold navigation can block autoplay. The user must still be able to start the track.
    await page.waitForFunction(() => art?.video.readyState >= 3, null, {timeout: 5000});
    if (await page.evaluate(() => art.video.paused)) {
        await page.locator('.art-control-play').tap({timeout: 3000});
        await page.waitForFunction(() => currentIndex === 0 && art.playing && art.confirmedTime > .15,
            null, {timeout: 5000});
    }
    await attachMarkerProbe(page);
    await page.locator('.media-item[data-index="1"]').tap();
    await page.waitForFunction(() => currentIndex === 1 && art.playing && art.confirmedTime > .15,
        null, {timeout: 5000});
    // Verify actual decoded output, not just an advancing player clock.
    await page.waitForFunction(() => !!window.markerProbe.samples, null, {timeout: 5000});
    assert.ok(await page.evaluate(() => !markerProbe.muted && markerProbe.volume > 0 &&
        markerProbe.samples.some(sample => Math.abs(sample) > .005)));
    for (const [width, height, fraction] of [[390, 844, .25], [844, 390, .50], [360, 640, .75]]) {
        await page.setViewportSize({width, height});
        await page.waitForFunction(width => window.FrontierPlayerLayout?.metrics().width === width, width);
        const layout = await page.evaluate(() => {
            const player = document.querySelector('#playerSection').getBoundingClientRect();
            const list = document.querySelector('#mediaList');
            const bar = document.querySelector('.art-control-progress');
            const rect = bar.getBoundingClientRect();
            const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
            return {playerHeight: player.height, playlistHeight: list.clientHeight,
                scrollable: list.scrollHeight > list.clientHeight, interactive: bar.contains(hit)};
        });
        console.log({width, height, ...layout});
        assert.ok(Math.abs(layout.playerHeight - height * (width < height ? .6 : 1)) < 1);
        assert.ok(layout.playlistHeight > 0 && layout.scrollable && layout.interactive);
        const bar = page.locator('.art-control-progress');
        const rect = await bar.boundingBox();
        await bar.tap({position: {x: rect.width * fraction, y: rect.height / 2}});
        await page.waitForFunction(fraction => currentIndex === 1 && art.playing &&
            Math.abs(art.confirmedTime - art.duration * fraction) < .5, fraction, {timeout: 5000});
    }
    assert.deepEqual(errors, []);
} finally {
    await browser.close();
}
