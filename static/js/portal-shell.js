// Inline with the core template. Configuration and controls outlive every
// optional renderer, including a failed first download or a change of build.
(() => {
    'use strict';
    const root = document.documentElement;
    const data = root.dataset;
    const nonce = document.currentScript.nonce;
    const tools = document.querySelector('#portal-tools');
    const scene = document.querySelector('#portal-scene');
    const musicStyle = document.querySelector('#portal-music-style');
    if (musicStyle) musicStyle.media = 'all';
    const controls = {};
    for (const key of ['spring', 'christmas', 'pause', 'dinner', 'retry']) {
        controls[key] = document.querySelector('[data-action="' + key + '"]');
    }
    const life = new AbortController();
    const on = (target, event, handler) => target.addEventListener(event, handler, {signal:life.signal});
    // This initial section is replaced by the account script. Keep its real
    // retry link usable even when that script is blocked or fails integrity.
    const reload = document.querySelector('.portal-reload');
    if (reload) {
        const deadline = setTimeout(() => {
            if (reload.isConnected) reload.previousElementSibling.textContent = '暂时无法载入账号服务，请检查网络后重试。';
        }, 12000);
        on(window, 'portal-ready', () => clearTimeout(deadline));
        life.signal.addEventListener('abort', () => clearTimeout(deadline), {once:true});
    }
    const reduced = matchMedia('(prefers-reduced-motion: reduce)');
    const base = '/static/festival/';
    const status = '/api/v1/media/festival-renderer';
    const hex = /^[0-9a-f]{64}$/;
    const endpoint = (name, digest) => base + name + '?v=' + digest.slice(0, 16);
    const request = (url, signal, cache) => fetch(url, {
        credentials:'omit', mode:'same-origin', redirect:'error', referrerPolicy:'no-referrer', cache, signal,
    });
    let theme = data.preferred;
    let revision = data.revision === '' ? -1 : Number(data.revision);
    let enabled = data.mode === 'unknown' ? null : data.mode === 'on';
    let hidden = document.hidden, dinner = false, paused = reduced.matches, manualPause = false;
    let validUntil = 0, version = '', idle, selection, poll, expiry, checking;
    let bundle, loadRetry, failures = 0, retryDelay = 1000;
    const visible = () => !hidden && !document.hidden && !life.signal.aborted;
    const permitted = () => visible() && data.mode === 'on' && Date.now() < validUntil && !!version;

    function showTools() {
        clearTimeout(idle);
        root.removeAttribute('data-scene-idle');
        if (dinner && visible() && data.mode !== 'off') {
            idle = setTimeout(() => {
                // Enter or Space should wake the controls without returning to an account.
                cancelFullscreenEntry();
                if (tools.contains(document.activeElement)) document.activeElement.blur();
                root.setAttribute('data-scene-idle', '');
            }, 3000);
        }
    }

    function updateTools() {
        for (const key of ['christmas', 'spring', 'pause', 'dinner']) {
            const button = controls[key];
            if (data.mode === 'off' && !(key === 'dinner' && dinner)) button.remove();
            else if (!button.isConnected) tools.append(button);
        }
        controls.spring.setAttribute('aria-pressed', String(theme === 'spring'));
        controls.christmas.setAttribute('aria-pressed', String(theme === 'christmas'));
        controls.dinner.hidden = !dinner && (data.mode !== 'on' || !window.frontierPortal?.canDisplay?.());
        if (!dinner) controls.dinner.textContent = '背景版';
        controls.pause.textContent = paused ? '继续动画' :
            scene.dataset.failed === 'true' || failures ? '重试动画' : '暂停动画';
    }

    function refresh(retry = false) {
        if (!permitted() || !bundle?.engine) return;
        bundle.engine.update({files:bundle.files, version, revision, validUntil, theme, paused, dinner, retry});
    }

    async function select(next) {
        selection = null;
        if (theme === next || data.mode === 'off' || !visible()) return;
        // Do not re-skin the form until the matching immutable still is decoded.
        const poster = document.querySelector('#still-' + next);
        const request = selection = {};
        try { await poster.decode(); } catch { return; }
        if (selection !== request || !poster.naturalWidth || !poster.naturalHeight || !visible()) return;
        selection = null;
        if (dinner) root.style.setProperty('--still', 'url("' + poster.src + '")');
        data.theme = data.preferred = theme = next;
        try { localStorage.setItem('portal.festival.theme', theme); } catch { /* Session only. */ }
        if (!permitted()) discard();
        refresh();
        updateTools();
    }

    let fullscreenPaint;
    function cancelFullscreenEntry() {
        fullscreenPaint?.disconnect();
        fullscreenPaint = null;
    }

    function showReturnControl() {
        // The return label first appears in the scrubbed layout. Animation
        // callbacks can run while the compositor still presents the old form.
        const label = document.createElement('span');
        label.textContent = '返回门户';
        label.setAttribute('elementtiming', 'portal-return');
        controls.dinner.replaceChildren(label);
        if (!root.requestFullscreen || !window.PerformanceObserver?.supportedEntryTypes?.includes('element')) return;
        const observer = fullscreenPaint = new PerformanceObserver(entries => {
            if (observer !== fullscreenPaint ||
                !entries.getEntries().some(entry => entry.element === label && entry.renderTime > 0)) return;
            cancelFullscreenEntry();
            if (!visible() || !dinner || data.mode !== 'on') return;
            try { root.requestFullscreen().catch(() => {}); } catch { /* Keep the scrubbed viewport. */ }
        });
        observer.observe({type:'element'});
    }

    function toggleDinner() {
        if (dinner) {
            cancelFullscreenEntry();
            dinner = false;
            try {
                if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
            } catch { /* The browser can deny a fullscreen transition. */ }
            root.removeAttribute('data-dinner');
            root.style.removeProperty('--still');
            window.frontierPortal.exitDinner();
        } else {
            if (data.mode !== 'on' || !window.frontierPortal?.enterDinner()) return;
            dinner = true;
            const poster = document.querySelector('#still-' + theme);
            root.style.setProperty('--still', 'url("' + poster.src + '")');
            root.setAttribute('data-dinner', '');
            showReturnControl();
        }
        showTools();
        updateTools();
        refresh();
    }

    function discard() {
        clearTimeout(loadRetry);
        if (!bundle) return;
        const old = bundle;
        bundle = null;
        old.stop.abort();
        old.engine?.destroy();
        old.script?.remove();
        old.style?.remove();
    }

    function attach(asset, element, digest) {
        const bytes = digest.match(/../g).map(pair => parseInt(pair, 16));
        element.integrity = 'sha256-' + btoa(String.fromCharCode(...bytes));
        element.crossOrigin = 'anonymous';
        return new Promise((resolve, reject) => {
            element.onload = resolve;
            element.onerror = reject;
            asset.stop.signal.addEventListener('abort', reject, {once:true});
            document.head.append(element);
        });
    }

    async function load() {
        if (!permitted() || bundle) return;
        const asset = bundle = {stop:new AbortController()};
        const expected = version;
        const timer = setTimeout(() => asset.stop.abort(), 18000);
        asset.stop.signal.addEventListener('abort', () => clearTimeout(timer), {once:true});
        try {
            const response = await request(endpoint('manifest.json', expected), asset.stop.signal, failures ? 'reload' : 'default');
            if (!response.ok) throw new Error('Missing manifest');
            const bytes = await response.arrayBuffer();
            const hash = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
            if (Array.from(hash, b => b.toString(16).padStart(2, '0')).join('') !== expected) {
                throw new Error('Mismatched manifest');
            }
            const manifest = JSON.parse(new TextDecoder().decode(bytes));
            const names = ['portal.js', 'render.js', 'worker.js', 'festival.css',
                'christmas.webp', 'spring.webp', 'christmas.wasm', 'spring.wasm'];
            const files = asset.files = manifest.files;
            // The first format ran a self-mounting controller which could
            // remove the portal's protection before handing control back.
            if (manifest.version !== 2 || names.some(name => !hex.test(files[name]))) throw new Error('Invalid package');
            if (asset !== bundle || !permitted()) return;
            asset.stop.signal.throwIfAborted();
            const style = asset.style = document.createElement('link');
            style.rel = 'stylesheet';
            style.href = endpoint('festival.css', files['festival.css']);
            const script = asset.script = document.createElement('script');
            script.src = endpoint('portal.js', files['portal.js']);
            script.nonce = nonce;
            await Promise.all([attach(asset, style, files['festival.css']), attach(asset, script, files['portal.js'])]);
            if (asset !== bundle || !permitted()) return;
            asset.stop.signal.throwIfAborted();
            asset.engine = script.frontierFestival;
            if (!asset.engine) throw new Error('Incompatible renderer');
            failures = 0;
            refresh();
            updateTools();
        } catch {
            if (asset !== bundle) return;
            discard();
            failures++;
            updateTools();
            if (permitted()) loadRetry = setTimeout(load, Math.min(15000, 1000 * 2 ** Math.min(4, failures - 1)));
        } finally {
            clearTimeout(timer);
            if (asset === bundle && !asset.engine) discard();
        }
    }

    function pauseRendering() {
        clearTimeout(loadRetry);
        if (bundle?.engine) bundle.engine.suspend();
        else discard();
    }

    function mode(next) {
        if (data.mode === next) return;
        const previous = data.mode;
        if (next !== 'on') cancelFullscreenEntry();
        selection = null;
        data.mode = next;
        if (next === 'off') delete data.theme;
        else data.theme = theme;
        showTools();
        updateTools();
        if (previous === 'unknown') window.dispatchEvent(new Event('portal-confirmed'));
    }

    // A lease belongs to one response. A timer already queued when hidden,
    // superseded or restored cannot invalidate the new lease.
    function lease(until) {
        clearTimeout(expiry);
        validUntil = until;
        const token = expiry = setTimeout(() => {
            if (expiry !== token || !visible()) return;
            validUntil = 0;
            pauseRendering();
            if (data.mode === 'off') mode('unknown');
        }, Math.max(0, until - Date.now()));
    }

    function accept(s, start) {
        if (s.trusted !== true || typeof s.enabled !== 'boolean' || typeof s.preparing !== 'boolean' ||
            typeof s.assets_ready !== 'boolean' || s.preparing && s.enabled ||
            !Number.isSafeInteger(s.revision) || s.revision < 0 || s.revision < revision ||
            s.revision === revision && enabled !== null && enabled !== s.enabled ||
            !s.enabled && s.assets_ready || typeof s.version !== 'string' ||
            (s.assets_ready ? !hex.test(s.version) : s.version !== '')) {
            throw new Error('Unconfirmed setting');
        }
        const until = start + (s.enabled ? 55000 : 2500);
        if (Date.now() >= until) throw new Error('Expired response');
        const next = s.enabled && s.assets_ready ? s.version : '';
        if (s.revision !== revision || next !== version) {
            discard();
            failures = 0;
        }
        data.revision = String(revision = s.revision);
        enabled = s.enabled;
        version = next;
        mode(s.enabled ? 'on' : s.preparing ? 'preparing' : 'off');
        lease(until);
        if (permitted()) {
            if (bundle) refresh();
            else load();
        }
        updateTools();
    }

    async function confirm() {
        if (!visible() || checking) return;
        clearTimeout(poll);
        const attempt = checking = new AbortController();
        const start = Date.now();
        const deadline = setTimeout(() => attempt.abort(), enabled ? 6500 : 1500);
        let delay;
        try {
            const response = await request(status, attempt.signal, 'no-store');
            if (!response.ok) throw new Error('Unavailable');
            const setting = await response.json();
            if (attempt !== checking || !visible()) return;
            attempt.signal.throwIfAborted();
            accept(setting, start);
            retryDelay = 1000;
            delay = enabled && version ? 15000 : 1000;
        } catch {
            if (attempt !== checking || !visible()) return;
            if (enabled) validUntil = 0;
            pauseRendering();
            if (data.mode === 'off' && Date.now() >= validUntil) mode('unknown');
            delay = retryDelay;
            retryDelay = Math.min(15000, retryDelay * 2);
        } finally {
            clearTimeout(deadline);
            if (attempt === checking) {
                checking = null;
                if (visible()) poll = setTimeout(confirm, delay);
            }
        }
    }

    function suspend() {
        hidden = true;
        cancelFullscreenEntry();
        clearTimeout(idle);
        clearTimeout(poll);
        clearTimeout(expiry);
        expiry = selection = null;
        validUntil = 0;
        checking?.abort();
        checking = null;
        pauseRendering();
        if (data.mode === 'off') mode('unknown');
    }

    function resume() {
        if (document.hidden) return;
        hidden = false;
        if (Date.now() >= validUntil) {
            pauseRendering();
            if (data.mode === 'off') mode('unknown');
        }
        showTools();
        confirm();
    }

    function close() {
        suspend();
        life.abort();
        discard();
    }

    on(document, 'visibilitychange', () => document.hidden ? suspend() : resume());
    on(document, 'freeze', suspend);
    on(document, 'resume', resume);
    on(window, 'pagehide', event => event.persisted ? suspend() : close());
    on(window, 'pageshow', event => { if (event.persisted) resume(); });
    on(window, 'focus', resume);
    on(window, 'online', resume);
    on(window, 'music-resume-enter', close);
    on(window, 'festival-engine', updateTools);
    on(window, 'portal-ready', updateTools);
    on(window, 'portal-step', updateTools);
    on(document, 'fullscreenchange', () => { showTools(); refresh(); });
    on(reduced, 'change', () => {
        paused = manualPause || reduced.matches;
        updateTools();
        refresh();
    });
    for (const event of ['pointermove', 'pointerdown', 'keydown', 'focusin']) {
        on(document, event, () => { if (dinner) showTools(); });
    }
    on(document, 'keydown', event => {
        if (event.key === 'Escape' && dinner && document.fullscreenElement) document.exitFullscreen().catch(() => {});
    });
    on(controls.retry, 'click', confirm);
    on(controls.spring, 'click', () => select('spring'));
    on(controls.christmas, 'click', () => select('christmas'));
    on(controls.dinner, 'click', toggleDinner);
    on(controls.pause, 'click', () => {
        const retry = !paused && (scene.dataset.failed === 'true' || failures > 0);
        manualPause = paused = !retry && !paused;
        updateTools();
        if (retry && !bundle) confirm();
        else refresh(retry);
    });
    updateTools();
    if (data.mode === 'off') lease(Date.now() + 2500 - performance.now());
    if (document.hidden) suspend();
    else confirm();
})();
