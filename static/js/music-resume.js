(() => {
    'use strict';
    const progress = window.FrontierMusicProgress;
    if (!progress) return;
    const home = '/api/v1/media';
    const category = home + '/music/category';
    const atHome = () => location.pathname === home || location.pathname === home + '/';
    const visitKey = 'fc:music:visit';
    const promptKey = 'fc:music:prompts';
    const cooldown = 120000;
    const recovery = 'fc:music:confirm';
    const originalURL = location.href;
    const initial = window.FrontierPublicSession;
    const scopeTag = 'meta[name="public-session-scope"]';
    const loaded = new Map();
    let page, visit, pendingCodes, mounted;
    let peers;
    try { peers = new BroadcastChannel(visitKey); } catch {}

    // A tab keeps its visit across navigation, even with no-referrer.
    // The browser releases shared presence locks when documents go away.
    function leave() {
        if (!visit) return;
        visit.release?.();
        visit = null;
    }
    function continuing(scope) {
        try {
            const seen = sessionStorage.getItem(visitKey) === scope;
            sessionStorage.setItem(visitKey, scope);
            return seen;
        } catch { return false; }
    }
    // Keep only recent display times, keyed independently of login scope.
    // A suppressed attempt never extends the two-minute window.
    function recentPrompts() {
        const now = Date.now();
        try {
            const stored = JSON.parse(localStorage.getItem(promptKey) || '[]');
            const recent = new Map(stored.filter(([, at]) => at <= now && now - at < cooldown));
            if (recent.size !== stored.length) {
                if (recent.size) localStorage.setItem(promptKey, JSON.stringify([...recent]));
                else localStorage.removeItem(promptKey);
            }
            return recent;
        } catch { return new Map(); }
    }
    if (peers) peers.onmessage = ({data}) => {
        if (!data?.scope) return;
        if (data.confirmed && pendingCodes === data.scope) pendingCodes = null;
        if (data.blocked) pendingCodes = data.scope;
        if (data.query && pendingCodes === data.scope) peers.postMessage({scope:data.scope, blocked:true});
        if (!visit || data.scope !== visit.scope) return;
        if (data.query && (visit.joined || visit.id < data.query)) peers.postMessage({scope:visit.scope, present:true});
        if (data.present) visit.other = true;
    };
    async function join(scope) {
        if (visit?.scope === scope) return false;
        leave();
        const member = visit = {scope, id:crypto.getRandomValues(new Uint32Array(1))[0], joined:false};
        const seen = continuing(scope);
        if (navigator.locks?.query) {
            try {
                return await navigator.locks.request('fc:music:entry', {signal:AbortSignal.timeout(1500)}, async () => {
                    const name = 'fc:music:active:' + scope;
                    const {held} = await navigator.locks.query();
                    if (visit !== member) return false;
                    const released = new Promise(resolve => { member.release = resolve; });
                    await new Promise((resolve, reject) => {
                        navigator.locks.request(name, {mode:'shared'}, () => {
                            member.joined = true;
                            resolve();
                            return released;
                        }).catch(reject);
                    });
                    return visit === member && !seen && !held.some(lock => lock.name === name);
                });
            } catch { /* Restricted storage can also disable Web Locks. */ }
        }
        if (peers) {
            peers.postMessage({scope, query:member.id});
            await new Promise(resolve => setTimeout(resolve, 100));
        }
        member.joined = true;
        return visit === member && !seen && !member.other;
    }
    function login(scope, waitForCodes) {
        leave();
        pendingCodes = waitForCodes ? scope : null;
        try {
            sessionStorage.removeItem(visitKey);
            if (pendingCodes) localStorage.setItem(recovery, pendingCodes);
            else localStorage.removeItem(recovery);
        } catch {}
        if (pendingCodes) peers?.postMessage({scope, blocked:true});
    }
    function confirmed(scope) {
        if (pendingCodes === scope) pendingCodes = null;
        try { if (localStorage.getItem(recovery) === scope) localStorage.removeItem(recovery); } catch {}
        peers?.postMessage({scope, confirmed:true});
    }
    async function awaitingConfirmation(scope) {
        if (pendingCodes === scope) return true;
        try { return localStorage.getItem(recovery) === scope; } catch {
            if (peers) {
                peers.postMessage({scope, query:'confirmation'});
                await new Promise(resolve => setTimeout(resolve, 100));
            }
            return pendingCodes === scope;
        }
    }

    function time(ms) {
        const seconds = Math.floor(ms / 1000);
        const two = value => String(value).padStart(2, '0');
        return (seconds >= 3600 ? Math.floor(seconds / 3600) + ':' : '') +
            two(Math.floor(seconds / 60) % 60) + ':' + two(seconds % 60);
    }
    function playable(p) {
        return p && typeof p.title === 'string' && p.title && typeof p.resource_id === 'string' && p.resource_id &&
            /^[a-f0-9]{64}$/.test(p.content_version) && typeof p.path === 'string' && p.path.startsWith('music/') &&
            !/[\\?#\x00-\x1f]/.test(p.path) && !p.path.split('/').some(part => !part || part === '.' || part === '..') &&
            Number.isSafeInteger(p.track_number) && p.track_number > 0 && ['paused','playing'].includes(p.state) &&
            Number.isSafeInteger(p.duration_ms) && Number.isSafeInteger(p.position_ms) &&
            p.position_ms >= 0 && p.position_ms < p.duration_ms;
    }
    function live(task) {
        return page === task && !document.hidden && task.cookie === progress.csrf() &&
            !task.controller?.signal.aborted && !window.FrontierPublicSession?.signal.aborted;
    }
    function stale(task, signal, error) {
        if (signal.aborted || page !== task) return true;
        if (task.cookie === progress.csrf() && error?.name !== 'SecurityError') return false;
        finish(false);
        void window.FrontierPublicSession?.verify();
        return true;
    }
    function hide(task) {
        clearTimeout(task.poll);
        task.controller?.abort();
        task.dialog?.close();
        task.dialog?.remove();
        task.dialog = null;
    }
    function finish(allowTarget) {
        const task = page;
        if (!task) return;
        page = null;
        hide(task);
        task.resolve(allowTarget && !mounted);
    }
    function dismiss(task) {
        if (task !== page) return;
        finish(true);
        if (mounted) location.replace(originalURL);
    }
    function element(tag, text, name) {
        const node = document.createElement(tag);
        node.textContent = text;
        if (name) node.className = name;
        return node;
    }
    function present(task, record, message = '') {
        const dialog = task.dialog || element('dialog', '', 'music-resume');
        const p = record.position;
        const valid = playable(p);
        const title = element('h2', valid ? '这次想从哪里开始？' : '上次的曲目暂时无法播放');
        title.id = 'music-resume-title';
        const info = element('div', '');
        info.id = 'music-resume-info';
        const status = element('p', message);
        status.setAttribute('role', 'status');
        const close = element('button', '×', 'resume-close');
        close.setAttribute('aria-label', '关闭');
        close.addEventListener('click', () => dismiss(task));
        const actions = element('div', '', 'resume-actions');
        const back = element('button', '前往首页');
        back.addEventListener('click', () => {
            const stay = atHome();
            finish(stay);
            if (!stay) location.assign(home);
        });
        actions.append(back);
        if (valid) {
            const label = element('p', '上次听到《' + p.title + '》');
            const path = p.path.split('/').slice(1).join(' / ');
            const detail = element('p', '音乐 / ' + path + ' · 第 ' + p.track_number + ' 首', 'resume-path');
            const elapsed = element('p', '已听 ');
            const seconds = element('strong', time(p.position_ms));
            elapsed.append(seconds, ' / ' + time(p.duration_ms));
            info.append(label, detail, elapsed);
            const confirm = element('button', '继续上次位置', 'resume-confirm');
            confirm.addEventListener('click', async () => {
                if (!live(task) || confirm.disabled) return;
                confirm.disabled = true;
                clearTimeout(task.poll);
                const selectedVideo = task.video ||= document.createElement('video');
                selectedVideo.playsInline = true;
                const signal = task.controller.signal;
                status.textContent = '正在确认最新进度…';
                try {
                    const latest = await progress.read(task.scope, signal);
                    if (signal.aborted || !live(task)) return;
                    const next = latest.position;
                    if (!playable(next)) {
                        if (!next && !latest.unavailable) return dismiss(task);
                        return present(task, latest, '请确认曲目仍可访问。');
                    }
                    if (next.resource_id !== p.resource_id || next.content_version !== p.content_version ||
                        next.title !== p.title || next.path !== p.path) {
                        return present(task, latest, '另一台设备已切换曲目，请重新确认。');
                    }
                    seconds.textContent = time(next.position_ms);
                    status.textContent = '正在从 ' + seconds.textContent + ' 加载…';
                    await openPlayer(task, latest, signal);
                    if (signal.aborted || !live(task)) return;
                    progress.begin(latest);
                    await window.FrontierStartMusic({record:latest, signal, video:selectedVideo});
                    if (!signal.aborted && live(task)) finish(false);
                } catch (error) {
                    if (stale(task, signal, error) || !live(task)) return;
                    status.textContent = error.name === 'NotAllowedError' ?
                        '浏览器阻止了播放，请点击重试。' : '暂时无法续播，请检查网络后重试。';
                    confirm.textContent = '从 ' + seconds.textContent + ' 重试播放';
                    confirm.disabled = false;
                    confirm.focus();
                }
            });
            actions.append(confirm);
            const update = async () => {
                const signal = task.controller.signal;
                try {
                    const latest = await progress.read(task.scope, signal);
                    if (signal.aborted || confirm.disabled || !live(task)) return;
                    const next = latest.position;
                    if (!next && !latest.unavailable) return dismiss(task);
                    if (!playable(next) || next.resource_id !== p.resource_id || next.content_version !== p.content_version ||
                        next.title !== p.title || next.path !== p.path || next.track_number !== p.track_number) {
                        return present(task, latest, '进度已更新，请确认当前曲目。');
                    }
                    seconds.textContent = time(next.position_ms);
                } catch (error) {
                    if (stale(task, signal, error)) return;
                    if (live(task) && !confirm.disabled) status.textContent = '暂时无法更新进度，继续时将重新确认。';
                }
                if (!signal.aborted && live(task) && !confirm.disabled) task.poll = setTimeout(update, 4000);
            };
            task.poll = setTimeout(update, 4000);
        }
        dialog.replaceChildren(title, close, info, status, actions);
        if (!task.dialog) {
            task.dialog = dialog;
            dialog.setAttribute('aria-labelledby', title.id);
            dialog.setAttribute('aria-describedby', info.id);
            dialog.addEventListener('cancel', event => { event.preventDefault(); dismiss(task); });
            document.body.append(dialog);
            dialog.showModal();
        }
        back.focus();
    }

    // Use only the admitted music page and the known static player assets.
    // Inline source and nonce values from the fetched document never run.
    async function openPlayer(task, record, signal) {
        const p = record.position;
        const target = category + '?' + new URLSearchParams({path:p.path, direct:'true', track:p.resource_id});
        const response = await fetch(target, {
            signal:AbortSignal.any([signal, AbortSignal.timeout(10000)]),
            credentials:'same-origin', redirect:'error', cache:'no-store',
        });
        if (!response.ok || !response.headers.get('Content-Type')?.startsWith('text/html')) throw new Error();
        // Parse in a template's inert owner document. Some browsers process
        // even a detached DOMParser document's styles against the portal CSP.
        const source = document.createElement('template').content.ownerDocument.createElement('html');
        source.innerHTML = await response.text();
        const head = source.querySelector(':scope > head');
        const body = source.querySelector(':scope > body');
        const meta = source.querySelector(scopeTag);
        if (!live(task) || signal.aborted || meta?.content !== task.scope || !body?.classList.contains('audio-player-page')) {
            throw new Error();
        }
        const config = JSON.parse(body.querySelector('#player-config').textContent);
        const catalog = new URL(config.url, location.href);
        if (catalog.origin !== location.origin || catalog.pathname !== home + '/catalog/media' ||
            catalog.searchParams.get('path') !== p.path || catalog.searchParams.get('media_type') !== 'music' ||
            catalog.searchParams.has('include_hidden') || !catalog.searchParams.get('playback_session_id')) throw new Error();

        const asset = (url, path) => {
            const parsed = new URL(url, location.href);
            return parsed.origin === location.origin && parsed.pathname === path &&
                !parsed.username && !parsed.password && !parsed.hash && (!parsed.search || /^\?v=[a-f0-9]{16}$/.test(parsed.search));
        };
        const scripts = [...source.querySelectorAll('script[src]')];
        const back = source.querySelector('a.back-btn');
        function script(name) {
            if (loaded.has(name)) return loaded.get(name);
            const path = '/static/js/' + name + '.js';
            const item = scripts.find(node => asset(node.getAttribute('src'), path));
            if (!item) throw new Error();
            // Download independent assets concurrently while preserving
            // classic script execution order and a single player instance.
            const loading = new Promise((resolve, reject) => {
                const tag = document.createElement('script');
                tag.async = false;
                tag.src = item.getAttribute('src');
                tag.onload = resolve;
                tag.onerror = () => { tag.remove(); loaded.delete(name); reject(new Error()); };
                document.head.append(tag);
            });
            loaded.set(name, loading);
            return loading;
        }
        if (!document.querySelector(scopeTag)) {
            const scope = document.createElement('meta');
            scope.name = 'public-session-scope';
            scope.content = task.scope;
            document.head.append(scope);
        }
        if (!window.FrontierPublicSession) await script('public-session');
        const session = window.FrontierPublicSession;
        if (!live(task) || signal.aborted || session.scope !== task.scope || session.csrf() !== task.cookie) throw new Error();
        const reuse = document.body.classList.contains('audio-player-page');
        if (!mounted) {
            const controls = ['a#personal-entry', 'div#playerSection', 'div#playerSidebar', 'section#fullscreenLyrics']
                .map(selector => body.querySelector(':scope > ' + selector));
            const urls = [...head.querySelectorAll('link[rel=stylesheet]')].map(link => link.getAttribute('href'));
            const styles = ['player','lyrics-window'].map(name => urls.find(href => asset(href, '/static/css/' + name + '.css')));
            const excluded = 'script,style,link,meta,iframe,object,embed,[nonce],[style]';
            if (!reuse && (styles.some(href => !href) ||
                controls.some(item => !item || item.matches(excluded) || item.querySelector(excluded)))) throw new Error();
            window.dispatchEvent(new Event('music-resume-enter'));
            if (!reuse) {
                for (const style of document.head.querySelectorAll('style,link[rel=stylesheet]')) {
                    if (!style.href || !asset(style.href, '/static/css/music-resume.css')) style.remove();
                }
                for (const href of styles) {
                    const link = document.createElement('link');
                    link.rel = 'stylesheet';
                    link.href = href;
                    document.head.append(link);
                }
                for (const item of [...document.body.children]) if (item !== task.dialog) item.remove();
                document.documentElement.className = '';
                for (const key of ['mode','preferred','theme','revision','dinner','sceneIdle']) {
                    delete document.documentElement.dataset[key];
                }
                document.body.className = 'audio-player-page';
                document.body.prepend(...controls);
                window.frontierCloudCatalogConfig = window.frontierCloudCatalogRevealKind = null;
            }
            mounted = true;
            history.pushState({music:true}, '', target);
            window.addEventListener('popstate', () => location.reload(), {once:true});
        } else history.replaceState({music:true}, '', target);
        if (back) document.querySelector('a.back-btn').setAttribute('href', back.getAttribute('href'));
        const label = document.getElementById('playerDirectoryLabel');
        if (label) label.textContent = p.path.split('/').slice(1).join('/');
        document.title = head.querySelector('title').textContent;
        Object.assign(window, {
            PLAYER_KIND:'audio', PAGE_TITLE:document.title, currentMediaList:[], FrontierPlayerDeferred:true,
            frontierCloudPlayerCatalogConfig:config, playbackSessionId:catalog.searchParams.get('playback_session_id'),
        });
        window.dispatchEvent(new Event('music-resume-ready'));
        const names = [];
        if (!window.publicMediaReady) names.push('direct');
        if (!window.FrontierCatalogCache) names.push('media-browser');
        if (!window.FrontierStartMusic) names.push('player');
        if (!reuse || loaded.size) names.push('audio-continuous-stream', 'lyrics-window', 'player-layout', 'player-directory-label', 'business-navigation');
        await Promise.all(names.map(script));
        signal.throwIfAborted();
        if (!live(task) || !await session.verify()) throw new Error();
        window.FrontierPlayerLayout?.expand();
    }

    async function check(task) {
        if (page !== task || document.hidden || task.dialog || task.checking) return;
        const controller = task.controller = new AbortController();
        const {signal} = controller;
        task.checking = true;
        try {
            if (!task.scope) {
                const response = await fetch('/api/v1/karaoke/account/status', {
                    method:'POST', headers:{'X-Karaoke-CSRF':task.cookie},
                    signal:AbortSignal.any([signal, AbortSignal.timeout(5000)]), credentials:'same-origin',
                    redirect:'error', cache:'no-store',
                });
                const data = await response.json();
                if (!response.ok || !data.authenticated || !data.scope || data.available === false) throw new Error();
                task.scope = data.scope;
            }
            if (!live(task) || await awaitingConfirmation(task.scope)) throw new Error();
            if (stale(task, signal) || !live(task)) return;
            if (!task.claimed) {
                task.claimed = await join(task.scope);
                if (!task.claimed) throw new Error();
            }
            if (stale(task, signal) || !live(task)) return;
            const record = await progress.read(task.scope, signal);
            if (stale(task, signal) || !live(task)) return;
            if (!record.position && !record.unavailable) return finish(true);
            const recent = recentPrompts();
            const key = record.prompt_scope || task.scope;
            if (recent.has(key)) return finish(true);
            present(task, record);
            recent.set(key, Date.now());
            try { localStorage.setItem(promptKey, JSON.stringify([...recent])); } catch {}
        } catch (error) {
            if (stale(task, signal, error)) return;
            if (page === task && !signal.aborted) finish(true);
        } finally {
            if (task.controller === controller) task.checking = false;
        }
    }

    function offer(scope) {
        if (page) return page.result;
        const cookie = progress.csrf();
        if (!cookie) return Promise.resolve(true);
        const task = page = {cookie, scope};
        task.result = new Promise(resolve => { task.resolve = resolve; });
        void check(task);
        return task.result;
    }
    function pause() {
        if (!page) return;
        if (page.dialog) page.interrupted = true;
        hide(page);
        page.checking = false;
    }
    function resume() {
        if (page && page.cookie !== progress.csrf()) finish(false);
        if (page?.interrupted && !document.hidden) return dismiss(page);
        if (page) void check(page);
    }
    const changed = () => {
        if (page) finish(false);
        leave();
    };
    try {
        const change = new BroadcastChannel('fc:public:changed');
        change.onmessage = changed;
    } catch {}
    window.addEventListener('storage', event => { if (event.key === 'fc:public:changed') changed(); });
    window.addEventListener('public-session-ended', changed);
    window.addEventListener('pagehide', () => { pause(); leave(); });
    window.addEventListener('pageshow', event => { if (event.persisted) resume(); });
    document.addEventListener('visibilitychange', () => document.hidden ? pause() : resume());
    for (const type of ['pointerdown', 'keydown', 'input', 'click']) {
        document.addEventListener(type, () => { if (page && !page.dialog) finish(true); }, {capture:true});
    }

    const target = initial || atHome() ? offer(initial?.scope) : Promise.resolve(true);
    if (initial && document.getElementById('artplayer')) {
        window.FrontierPlayerDeferred = true;
        window.addEventListener('DOMContentLoaded', async () => {
            if (await target && !initial.signal.aborted) window.FrontierInitPlayer?.();
        }, {once:true});
    }
    window.FrontierMusicResume = Object.freeze({login, confirmed, target, account:offer, cancel:() => finish(false)});
})();
