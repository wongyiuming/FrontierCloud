// Loaded by the server only on a portal with an active renderer revision.
(() => {
    'use strict';
    const tag = document.currentScript;
    const root = document.documentElement;
    const scene = document.querySelector('#portal-scene');
    const tools = document.querySelector('#portal-tools');
    const base = '/static/festival/';
    const state = '/api/v1/media/festival-renderer';
    const themeKey = 'portal.festival.theme';
    const reduced = matchMedia('(prefers-reduced-motion: reduce)');
    const revision = tag.dataset.revision;
    const version = tag.dataset.version;
    if (!scene || !tools || !revision || !/^[a-f0-9]{16}$/.test(version)) return;

    const lifetime = new AbortController();
    const listen = (target, name, cb) => target.addEventListener(name, cb, { signal: lifetime.signal });
    const request = (url, signal, cache) => fetch(url, { credentials: 'omit', cache, mode: 'same-origin', signal });
    let theme = new Date().getMonth() === 11 ? 'christmas' : 'spring';
    try {
        const selected = localStorage.getItem(themeKey);
        if (selected === 'spring' || selected === 'christmas') theme = selected;
    } catch { /* Device preferences are optional. */ }

    let files, style, bootstrap, bridge, current;
    let dinner = false, paused = reduced.matches, consent = false;
    let hidden = document.hidden, permitted = false, loaded = false, loading = false;
    let poll, expiry, idle, validUntil = 0;
    let confirmation;
    const active = () => !lifetime.signal.aborted;
    const url = name => base + name + '?v=' + files[name].slice(0, 16);
    const controls = {};
    function addButton(key, text, action) {
        const el = document.createElement('button');
        el.type = 'button';
        el.textContent = text;
        el.dataset.action = key;
        el.addEventListener('click', action, { signal: lifetime.signal });
        tools.append(el);
        controls[key] = el;
    }

    function showControls() {
        clearTimeout(idle);
        root.removeAttribute('data-scene-idle');
        if (dinner) {
            idle = setTimeout(() => {
                if (!dinner || !active()) return;
                // Waking hidden controls with Enter or Space must not activate
                // the return button and reveal an account on a shared screen.
                if (tools.contains(document.activeElement)) document.activeElement.blur();
                root.setAttribute('data-scene-idle', '');
            }, 3000);
        }
    }

    function updateControls() {
        if (!loaded) return;
        controls.christmas.setAttribute('aria-pressed', String(theme === 'christmas'));
        controls.spring.setAttribute('aria-pressed', String(theme === 'spring'));
        controls.dinner.hidden = !dinner && !window.frontierPortal.canDisplay();
        controls.dinner.textContent = dinner ? '返回门户' : '聚餐背景';
        controls.pause.textContent = current?.failed ? '重试动画' : paused ? '继续动画' : '暂停动画';
    }

    function geometry() {
        return {
            width: Math.max(1, scene.clientWidth),
            height: Math.max(1, scene.clientHeight),
            dpr: window.devicePixelRatio || 1,
            stacked: getComputedStyle(scene).getPropertyValue('--scene-stacked').trim() === '1',
            paused, dinner,
            suspended: hidden || !permitted,
        };
    }

    function update() {
        if (!current) return;
        if (current.waiting && permitted && !hidden && (dinner || window.frontierPortal.panelReady())) {
            current.waiting = false;
            startGraphics(current, typeof Worker !== 'undefined' && 'transferControlToOffscreen' in HTMLCanvasElement.prototype);
        } else current.send?.(geometry());
    }

    function stopScene() {
        const old = current;
        current = null;
        old?.stop.abort();
        scene.replaceChildren();
        for (const key of ['engine', 'frames', 'triangles', 'resolution', 'average', 'heap']) delete scene.dataset[key];
    }

    function stopRenderer() {
        if (!active()) return;
        lifetime.abort();
        confirmation?.abort();
        clearTimeout(idle);
        clearTimeout(poll);
        clearTimeout(expiry);
        stopScene();
        style?.remove();
        bridge?.remove();
        tools.replaceChildren();
        tools.removeAttribute('role');
        tools.removeAttribute('aria-label');
        root.removeAttribute('data-theme');
        root.removeAttribute('data-dinner');
        root.removeAttribute('data-scene-idle');
        if (dinner) {
            // Never let a configuration change reveal private UI on a projector.
            const safe = document.createElement('button');
            safe.type = 'button';
            safe.textContent = '返回门户';
            safe.addEventListener('click', () => leaveDinner());
            tools.append(safe);
        }
    }

    function enterDinner() {
        if (!active() || !permitted || !window.frontierPortal.enterDinner()) return;
        dinner = true;
        root.setAttribute('data-dinner', '');
        // Leave a clean viewport even if the user agent denies fullscreen.
        try {
            root.requestFullscreen?.().catch(() => {});
        } catch { /* Full viewport layout remains active. */ }
        showControls();
        updateControls();
        update();
    }

    async function leaveDinner() {
        if (!dinner) return;
        dinner = false;
        try {
            if (document.fullscreenElement) await document.exitFullscreen();
        } catch { /* Remain scrubbed until the operator explicitly returns. */ }
        root.removeAttribute('data-dinner');
        showControls();
        if (active()) {
            updateControls();
            update();
        } else tools.replaceChildren();
        window.frontierPortal.exitDinner();
    }

    function loadFile(element, signal) {
        return new Promise((resolve, reject) => {
            function cancel() {
                element.remove();
                reject(new DOMException('Cancelled', 'AbortError'));
            }
            element.onload = () => {
                signal.removeEventListener('abort', cancel);
                resolve();
            };
            element.onerror = event => {
                signal.removeEventListener('abort', cancel);
                element.remove();
                reject(event);
            };
            signal.addEventListener('abort', cancel, { once: true });
            document.head.append(element);
        });
    }

    function loadMain() {
        if (!bootstrap) {
            bridge = document.createElement('script');
            bridge.src = url('render.js');
            bridge.nonce = tag.nonce;
            // Share one pending load, but let a later user retry recover
            // from a transient failure without reloading the account form.
            bootstrap = loadFile(bridge, lifetime.signal).catch(error => {
                bootstrap = bridge = null;
                throw error;
            });
        }
        return bootstrap;
    }

    async function startGraphics(instance, allowWorker) {
        if (instance !== current || !permitted || hidden) return;
        const canvas = document.createElement('canvas');
        const path = url(theme + '.wasm');
        const stop = new AbortController();
        instance.stop.signal.addEventListener('abort', () => stop.abort(), {once: true});
        scene.append(canvas);
        stop.signal.addEventListener('abort', () => canvas.remove(), {once: true});
        let ready = false;
        const notify = info => {
            if (current !== instance || stop.signal.aborted) return;
            if (info.type === 'restored') {
                mount();
                return;
            }
            if (info.type === 'lost-context' || info.type === 'loss') {
                // A context lost by the device can come back via its DOM event.
                // Keep that listener alive and present the matching still.
                if (info.type === 'loss') stop.abort();
                else canvas.classList.remove('painted');
                instance.send = null;
                scene.dataset.engine = 'still';
                if (info.type === 'loss' && allowWorker && !ready && permitted && !hidden) {
                    startGraphics(instance, false);
                    return;
                }
                instance.failed = true;
                if (instance.missingStill) stopRenderer();
                else updateControls();
                return;
            }
            ready = true;
            canvas.classList.add('painted');
            Object.assign(scene.dataset, {
                engine: allowWorker ? 'worker' : 'main',
                frames: String(info.frames),
                triangles: String(info.triangles),
                resolution: info.width + 'x' + info.height,
                average: info.average.toFixed(1),
                heap: String(info.memory),
            });
        };
        try {
            if (allowWorker) {
                const worker = new Worker(url('worker.js'));
                stop.signal.addEventListener('abort', () => {
                    worker.postMessage({ type: 'dispose' });
                    worker.terminate();
                }, { once: true });
                worker.onmessage = event => notify(event.data);
                worker.onerror = () => notify({ type: 'loss' });
                const surface = canvas.transferControlToOffscreen();
                worker.postMessage({
                    type: 'start', canvas: surface, wasm: path, view: geometry(),
                }, [surface]);
                instance.send = view => worker.postMessage({ type: 'view', view });
            } else {
                await loadMain();
                if (stop.signal.aborted) return;
                const engine = await window.festivalRenderer(canvas, path, geometry(), notify, stop.signal);
                if (stop.signal.aborted) return;
                instance.send = engine.update;
                update();
            }
        } catch { notify({ type: 'loss' }); }
    }

    function mount() {
        stopScene();
        if (!permitted || hidden || !active()) return;
        root.dataset.theme = theme;
        scene.setAttribute('aria-hidden', 'true');
        const instance = current = { stop: new AbortController() };
        const still = new Image();
        still.alt = '';
        still.addEventListener('error', () => {
            if (instance !== current) return;
            instance.missingStill = true;
            if (instance.failed || (reduced.matches && !consent)) stopRenderer();
        }, { signal: instance.stop.signal });
        still.src = url(theme + '.webp');
        instance.stop.signal.addEventListener('abort', () => still.removeAttribute('src'), { once: true });
        scene.append(still);
        scene.dataset.engine = 'still';
        updateControls();
        if (reduced.matches && !consent) return;
        // The still may accompany the loading message, but the form or
        // retry action must be usable before allocating a graphics context.
        instance.waiting = true;
        update();
    }

    function select(name) {
        if (theme === name || !permitted) return;
        theme = name;
        try { localStorage.setItem(themeKey, theme); } catch { /* Optional preference. */ }
        updateControls();
        mount();
    }

    async function start() {
        const res = await request(base + 'manifest.json?v=' + version, lifetime.signal, 'default');
        if (!res.ok) throw new Error('Unavailable');
        const bytes = await res.arrayBuffer();
        const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
        const fingerprint = Array.from(digest.subarray(0, 8), x => x.toString(16).padStart(2, '0')).join('');
        const manifest = JSON.parse(new TextDecoder().decode(bytes));
        if (manifest.version !== 1 || fingerprint !== version) throw new Error('Expired assets');
        files = manifest.files;
        for (const name of ['portal.js', 'worker.js', 'render.js', 'festival.css', 'christmas.wasm', 'spring.wasm', 'christmas.webp', 'spring.webp']) {
            if (!/^[a-f0-9]{64}$/.test(files[name])) throw new Error('Incomplete assets');
        }
        if (!active() || !permitted || hidden) { loading = false; return; }
        style = document.createElement('link');
        style.rel = 'stylesheet';
        style.href = url('festival.css');
        // Start the selected poster alongside the stylesheet, after the live
        // site check and manifest verification. Keep the form styled until mount.
        const poster = document.createElement('link');
        poster.rel = 'preload';
        poster.as = 'image';
        poster.href = url(theme + '.webp');
        document.head.append(poster);
        try { await loadFile(style, lifetime.signal); }
        finally { poster.remove(); }
        if (!active()) return;
        tools.setAttribute('role', 'group');
        tools.setAttribute('aria-label', '节日场景');
        addButton('christmas', '圣诞', () => select('christmas'));
        addButton('spring', '新春', () => select('spring'));
        addButton('pause', '暂停动画', () => {
            paused = current?.failed ? false : !paused;
            consent = !paused;
            updateControls();
            if (!paused && !current?.send) mount();
            else update();
        });
        addButton('dinner', '聚餐背景', () => dinner ? leaveDinner() : enterDinner());
        loaded = true;
        listen(window, 'portal-step', () => {
            updateControls();
            if (current?.waiting) queueMicrotask(update);
        });
        listen(window, 'resize', update);
        listen(reduced, 'change', () => {
            consent = false;
            paused = reduced.matches;
            updateControls();
            mount();
        });
        listen(document, 'fullscreenchange', () => {
            showControls();
            update();
        });
        for (const event of ['pointermove', 'pointerdown', 'keydown', 'focusin']) {
            listen(document, event, () => { if (dinner) showControls(); });
        }
        listen(document, 'keydown', event => {
            if (event.key === 'Escape' && dinner && document.fullscreenElement) {
                document.exitFullscreen().catch(() => {});
            }
        });
        updateControls();
        mount();
    }

    // Active pages confirm every 15 seconds. A failed check never extends
    // the last valid response, including after BFCache or a sleeping device.
    async function confirm() {
        if (hidden || !active() || confirmation) return;
        clearTimeout(poll);
        const attempt = confirmation = new AbortController();
        const deadline = setTimeout(() => attempt.abort(), 6500);
        try {
            const res = await request(state, attempt.signal, 'no-store');
            if (!res.ok) throw new Error('Unavailable');
            const data = await res.json();
            if (attempt !== confirmation || !active() || hidden) return;
            if (data.enabled !== true || String(data.revision) !== revision) {
                stopRenderer();
                return;
            }
            permitted = true;
            scene.hidden = false;
            validUntil = Date.now() + 55000;
            clearTimeout(expiry);
            expiry = setTimeout(stopRenderer, 55000);
            if (!loading && !loaded) {
                loading = true;
                start().catch(stopRenderer);
            }
            else if (loaded) {
                if (!current) mount();
                else update();
            }
        } catch {
            if (attempt === confirmation && Date.now() >= validUntil) stopRenderer();
        } finally {
            clearTimeout(deadline);
            if (confirmation === attempt) {
                confirmation = null;
                if (active() && !hidden) poll = setTimeout(confirm, 15000);
            }
        }
    }
    function suspend() {
        hidden = true;
        permitted = false;
        clearTimeout(poll);
        confirmation?.abort();
        confirmation = null;
        scene.hidden = true;
        update();
    }
    function resume() {
        hidden = document.hidden;
        if (!hidden) confirm();
    }
    listen(document, 'visibilitychange', () => document.hidden ? suspend() : resume());
    listen(window, 'pagehide', event => event.persisted ? suspend() : stopRenderer());
    listen(window, 'pageshow', event => { if (event.persisted) resume(); });
    if (window.frontierPortal) confirm();
    else listen(window, 'portal-ready', confirm);
})();
