// The first paint must be independent of the optional animation package.
import { strict as assert } from 'node:assert';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { runInNewContext } from 'node:vm';

const asset = name => readFileSync(new URL('../static/' + name, import.meta.url));
const html = asset('media/portal.html').toString();
const head = html.split('</head>')[0];
const themes = ['christmas', 'ice', 'pelican'];

test('the theme, complete component styles and all core scenes precede the panel', () => {
    assert.match(head, /<html[^>]*{{PORTAL_THEME_ATTR}}/);
    assert.match(head, /<style nonce="{{PORTAL_NONCE}}">[\s\S]*{{PORTAL_STYLE}}/);
    assert.doesNotMatch(head, /{{PORTAL_SCENE}}|{{PORTAL_CSS_URL}}/);
    const panel = html.indexOf('id="portal-panel"');
    assert.ok(panel > 0);
    assert.match(html.slice(panel), /<img decoding="sync" src="data:image\/webp;base64,{{PORTAL_BRAND}}"/);
    const css = asset('css/portal.css').toString();
    assert.match(css, /:root\[data-mode="off"\]/);
    assert.match(css, /:is\(#portal-panel, \.portal-status\) \.brand::before/);
    assert.match(css, /:is\(#portal-panel, \.portal-status\) :is\(input, select\):focus/);
    assert.deepEqual([...html.matchAll(/<img id="still-([a-z]+)"/g)].map(match => match[1]), themes);
    for (const theme of themes) {
        // A CSS image can have layout dimensions before its first visible pixel.
        const image = '<img id="still-' + theme + '" decoding="sync" alt="" src="data:image/webp;base64,{{PORTAL_' +
            theme.toUpperCase() + '}}">';
        assert.ok(html.slice(0, panel).includes(image), theme + ' needs a synchronous core image before the form');
        const bytes = asset('media/portal-' + theme + '.webp');
        assert.equal(bytes.toString('ascii', 0, 4), 'RIFF');
        assert.equal(bytes.toString('ascii', 8, 12), 'WEBP');
        assert.equal(bytes.readUInt32LE(4) + 8, bytes.length);
        assert.ok(bytes.length < 340 * 1024);
    }
});

function beforePaint(mode, value, age = 50) {
    const dataset = {mode, preferred:'christmas', revision:'4'};
    if (mode !== 'off') dataset.theme = 'christmas';
    const script = head.match(/<script>([\s\S]*?)<\/script>/);
    assert.ok(script, 'The preference decision must run before the body can paint');
    runInNewContext(script[1], {
        document:{documentElement:{dataset}, hidden:false},
        localStorage:{getItem() { if (value instanceof Error) throw value; return value; }},
        performance:{now:() => age},
    });
    return dataset;
}

test('device preference only selects a theme, stale disabled HTML cannot expose a light form', () => {
    for (const theme of themes) {
        assert.equal(beforePaint('on', theme).theme, theme);
        assert.equal(beforePaint('unknown', theme).theme, theme);
        assert.equal(beforePaint('off', theme).theme, undefined);
        assert.equal(beforePaint('off', theme, 2600).theme, theme);
        assert.notEqual(beforePaint('off', theme, 2600).mode, 'off');
    }
    assert.equal(beforePaint('on', 'off').theme, 'christmas');
    assert.equal(beforePaint('on', new Error('denied')).theme, 'christmas');
});
