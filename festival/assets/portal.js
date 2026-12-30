// The core portal owns the authenticated form, theme, still and live permit.
// Each verified package gets an independent, disposable animation controller.
(() => {
    'use strict';
    const tag = document.currentScript;
    const scene = document.querySelector('#portal-scene');
    if (!tag || !scene) return;
    const base = '/static/festival/';
    const asset = name => base + name + '?v=' + config.files[name].slice(0, 16);
    const integrity = name => 'sha256-' + btoa(String.fromCharCode(...config.files[name].match(/../g).map(v => parseInt(v, 16))));
    const canDraw = () => config && !document.hidden && Date.now() < config.validUntil;
    const metrics = ['frames', 'time', 'triangles', 'resolution', 'average', 'heap'];
    let config, packageKey, poster, bridge, current, listeners, observer;
    let retry, failures = 0, elapsed = 0, generation = 0;

    function status(engine, failed = false) {
        const changed = scene.dataset.engine !== engine || !!scene.dataset.failed !== failed;
        if (engine) scene.dataset.engine = engine;
        else delete scene.dataset.engine;
        if (failed) scene.dataset.failed = 'true';
        else delete scene.dataset.failed;
        if (engine !== 'worker' && engine !== 'main') {
            for (const key of metrics) delete scene.dataset[key];
        }
        if (changed) window.dispatchEvent(new Event('festival-engine'));
    }

    function stop() {
        const old = current;
        current = null;
        if (!old) return;
        clearTimeout(old.watch);
        old.stop.abort();
        old.canvas.remove();
    }

    function suspend() {
        config = null;
        clearTimeout(retry);
        retry = null;
        stop();
        if (poster && !poster.isConnected) {
            poster.removeAttribute('src');
            poster = null;
        }
        status('still');
    }

    function destroy() {
        suspend();
        listeners?.abort();
        observer?.disconnect();
        listeners = observer = packageKey = null;
        bridge?.remove();
        bridge = null;
        poster?.remove();
        poster = null;
        failures = elapsed = 0;
        status(null);
    }

    function loadPoster() {
        // The decoded core still stays visible even when the optional full
        // resolution poster fails to load or a hidden document cancels it.
        const image = poster = new Image();
        image.alt = '';
        image.src = asset(config.theme + '.webp');
        image.decode().then(() => {
            if (poster !== image || !canDraw() || !image.naturalWidth || !image.naturalHeight) return;
            scene.prepend(image);
        }).catch(() => {
            if (poster === image) poster = null;
        });
    }

    function loadMain(signal) {
        if (bridge?.festivalRenderer) return Promise.resolve(bridge.festivalRenderer);
        return new Promise((resolve, reject) => {
            const script = document.createElement('script');
            script.dataset.festivalBridge = '';
            script.src = asset('render.js');
            script.integrity = integrity('render.js');
            script.nonce = tag.nonce;
            function cancel() {
                script.remove();
                reject(new Error('Bridge unavailable'));
            }
            signal.addEventListener('abort', cancel, {once:true});
            script.onload = script.onerror = () => {
                signal.removeEventListener('abort', cancel);
                script.onload = script.onerror = null;
                if (signal.aborted || !script.festivalRenderer) return cancel();
                bridge = script;
                resolve(script.festivalRenderer);
            };
            document.head.append(script);
        });
    }

    function fail(instance) {
        if (current !== instance) return;
        stop();
        if (!canDraw() || config.paused) {
            status('still');
            return;
        }
        if (instance.worker) {
            // A worker can stop after producing frames without firing onerror.
            // Retire it first. Never transfer the old surface a second time.
            status('still');
            reconcile(false);
            return;
        }
        const timer = retry = setTimeout(() => {
            if (retry !== timer) return;
            retry = null;
            reconcile();
        }, Math.min(30000, 1500 * 2 ** Math.min(failures++, 5)));
        status('still', true);
    }

    function watch(instance, ms) {
        clearTimeout(instance.watch);
        const timer = instance.watch = setTimeout(() => {
            if (instance.watch === timer && current === instance && !config.paused) fail(instance);
        }, ms);
    }

    function receive(instance, info) {
        if (current !== instance) return;
        if (!canDraw()) return suspend();
        if (info.type === 'expired') {
            // A permit renewal can cross a worker notification in flight.
            if (info.validUntil !== config.validUntil) instance.send?.(instance.view);
            return;
        }
        if (info.type !== 'frame') return fail(instance);
        if (info.generation !== instance.view.generation || config.paused) return;
        if (!(info.width > 0 && info.height > 0 && info.triangles > 0) ||
            !Number.isFinite(info.time) || !Number.isFinite(info.average) ||
            !Number.isSafeInteger(info.frames) || info.frames <= instance.frames || info.time === instance.time) return;
        instance.frames = info.frames;
        const first = instance.time === undefined;
        elapsed = instance.time = info.time;
        // Require two distinct completed samples from this surface and view
        // before revealing it. Keep the still underneath at all times.
        if (first) return;
        failures = 0;
        watch(instance, 7000);
        Object.assign(scene.dataset, {
            frames: String(info.frames), time: String(info.time),
            triangles: String(info.triangles), resolution: info.width + 'x' + info.height,
            average: info.average.toFixed(1), heap: String(info.memory),
        });
        instance.canvas.style.visibility = '';
        instance.canvas.classList.add('painted');
        status(instance.worker ? 'worker' : 'main');
    }

    async function start(view, allowWorker) {
        const canvas = document.createElement('canvas');
        const stop = new AbortController();
        const worker = allowWorker && typeof Worker !== 'undefined' && !!canvas.transferControlToOffscreen;
        const instance = current = {canvas, stop, worker, view, frames:0};
        const notify = value => receive(instance, value);
        const wasm = asset(config.theme + '.wasm');
        canvas.style.visibility = 'hidden';
        scene.append(canvas);
        watch(instance, 12000);
        try {
            if (worker) {
                const thread = new Worker(asset('worker.js'));
                stop.signal.addEventListener('abort', () => {
                    thread.onmessage = thread.onerror = thread.onmessageerror = null;
                    thread.terminate();
                }, {once:true});
                thread.onmessage = event => notify(event.data);
                thread.onerror = thread.onmessageerror = () => fail(instance);
                const surface = canvas.transferControlToOffscreen();
                thread.postMessage({type:'start', canvas:surface, wasm, view}, [surface]);
                instance.send = next => thread.postMessage({type:'view', view:next});
            } else {
                const render = await loadMain(stop.signal);
                if (current !== instance || !canDraw()) return;
                const initial = instance.view;
                const engine = await render(canvas, wasm, initial, notify, stop.signal);
                if (current !== instance) return;
                instance.send = engine.update;
                if (initial !== instance.view) engine.update(instance.view);
            }
        } catch { fail(instance); }
    }

    function reconcile(allowWorker = true) {
        if (!canDraw()) return;
        if (!poster) loadPoster();
        if (retry || (!current && config.paused)) return;
        if (!current && !config.dinner && !window.frontierPortal?.panelReady?.() &&
            !document.querySelector('#portal-error')) return;
        const width = scene.clientWidth, height = scene.clientHeight;
        if (!width || !height) {
            stop();
            status('still');
            return;
        }
        const view = {
            width, height, dpr: window.devicePixelRatio || 1,
            stacked: getComputedStyle(scene).getPropertyValue('--scene-stacked').trim() === '1',
            dinner: config.dinner, paused: config.paused, validUntil: config.validUntil,
            integrity: integrity(config.theme + '.wasm'), time: elapsed, generation,
        };
        if (!current) {
            view.generation = ++generation;
            start(view, allowWorker);
            return;
        }
        const last = current.view;
        const resized = ['width','height','dpr','stacked','dinner'].some(k => view[k] !== last[k]);
        if (view.paused && (!current.canvas.classList.contains('painted') || resized)) {
            stop();
            status('still');
            return;
        }
        if (resized || last.paused !== view.paused) {
            view.generation = ++generation;
            current.time = undefined;
            clearTimeout(current.watch);
            if (!view.paused) watch(current, 12000);
            if (resized) {
                current.canvas.style.visibility = 'hidden';
                current.canvas.classList.remove('painted');
                status('still');
            }
        }
        current.view = view;
        try { current.send?.(view); }
        catch { fail(current); }
    }

    function update(next) {
        if (document.hidden || !Number.isFinite(next.validUntil) || next.validUntil <= Date.now()) return suspend();
        const key = [next.version, next.revision, next.theme].join('/');
        if (packageKey && packageKey !== key) destroy();
        packageKey = key;
        if (!listeners) {
            listeners = new AbortController();
            const refresh = () => reconcile();
            for (const name of ['resize', 'portal-step', 'portal-ready']) {
                window.addEventListener(name, refresh, {signal:listeners.signal});
            }
            if (typeof ResizeObserver !== 'undefined') {
                observer = new ResizeObserver(refresh);
                observer.observe(scene);
            }
        }
        config = next;
        if (next.retry || next.paused) {
            clearTimeout(retry);
            retry = null;
            failures = 0;
        }
        if (!current && !retry) status('still');
        reconcile();
    }

    tag.frontierFestival = {update, suspend, destroy};
})();
