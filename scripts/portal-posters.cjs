// Re-encode the reviewed time-zero exports for the critical HTML budget.
// Run from the repository root after replacing a 4K scene export.
const { chromium } = require('playwright');
const { readFileSync, writeFileSync } = require('node:fs');
const { strict: assert } = require('node:assert');

async function main() {
    const browser = await chromium.launch({executablePath: process.env.FC_CHROME_EXECUTABLE || undefined});
    try {
        const page = await browser.newPage({offline:true});
        const themes = ['christmas', 'spring', 'ice', 'courtyard'];
        const requested = process.argv.slice(2);
        for (const theme of requested.length ? requested : themes) {
            assert.ok(themes.includes(theme));
            const source = readFileSync('festival/assets/' + theme + '.webp');
            const encoded = await page.evaluate(async input => {
                const image = new Image();
                image.src = 'data:image/webp;base64,' + input;
                await image.decode();
                if (image.naturalWidth !== 3840 || image.naturalHeight !== 2160) throw new Error('Expected a UHD frame');
                const canvas = document.createElement('canvas');
                canvas.width = 1920;
                canvas.height = 1080;
                const ctx = canvas.getContext('2d');
                ctx.imageSmoothingQuality = 'high';
                ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
                return canvas.toDataURL('image/webp', 0.90);
            }, source.toString('base64'));
            assert.match(encoded, /^data:image\/webp;base64,/);
            const bytes = Buffer.from(encoded.split(',')[1], 'base64');
            assert.ok(bytes.length < 340 * 1024, 'Core poster exceeds its inline budget');
            writeFileSync('static/media/portal-' + theme + '.webp', bytes);
            console.log(theme, bytes.length);
        }
    } finally {
        await browser.close();
    }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
