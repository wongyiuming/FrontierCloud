(() => {
    'use strict';
    const scope = document.querySelector('meta[name="public-session-scope"]').content;
    const changeEvent = 'fc:public:changed';
    const resumeKey = 'frontier:plain:resume:' + scope;
    const lifetime = new AbortController();
    const signal = lifetime.signal;
    const statusURL = '/api/v1/karaoke/account/status';
    let pending = null;
    let away = false;
    let verification = null;
    const sessionCSRF = readCSRF();
    let covered = false;
    // The server admitted this very document. Later confirmations never
    // extend the absolute expiry of the public session.
    let confirmedAt = Date.now();
    function canReuse() {
        const age = Date.now() - confirmedAt;
        return !!scope && !covered && !away && !signal.aborted && !!sessionCSRF &&
            sessionCSRF === readCSRF() && age >= 0 && age < 25000;
    }
    function invalidateBuffers() {
        confirmedAt = 0;
        window.dispatchEvent(new Event('public-session-buffer-clear'));
    }

    function clear(retire = false) {
        try {
            for (let i = sessionStorage.length - 1; i >= 0; i--) {
                const key = sessionStorage.key(i);
                if (key.startsWith('frontier:plain:catalog:') ||
                    (key.startsWith('frontier:hidden-reveal:') && (retire || !key.endsWith(':' + scope))) ||
                    (key.startsWith('frontier:plain:resume:') && (retire || key !== resumeKey))) {
                    sessionStorage.removeItem(key);
                }
            }
        } catch {}
    }
    clear();
    function saveResume(snapshot) {
        if (signal.aborted || !scope) return;
        try { sessionStorage.setItem(resumeKey, JSON.stringify({...snapshot, at: Date.now()})); } catch {}
    }
    function takeResume() {
        if (signal.aborted || !scope) return;
        try {
            const value = sessionStorage.getItem(resumeKey);
            sessionStorage.removeItem(resumeKey);
            const snapshot = JSON.parse(value);
            if (snapshot && Date.now() - snapshot.at <= 15 * 60 * 1000) return snapshot;
        } catch {}
    }
    function retire(retry = false) {
        if (signal.aborted) return;
        lifetime.abort();
        clearInterval(poll);
        verification?.abort();
        clear(true);
        document.documentElement.hidden = true;
        window.dispatchEvent(new Event('public-session-ended'));
        for (const media of document.querySelectorAll('audio,video')) {
            media.pause();
            media.removeAttribute('src');
            media.load();
        }
        if ('mediaSession' in navigator) navigator.mediaSession.metadata = null;
        document.body?.replaceChildren();
        if (!retry) {
            location.replace('/auth?return_to=' + encodeURIComponent(location.pathname + location.search));
            return;
        }
        // A failed check on history restore must reveal neither a stale page
        // nor a false sign-out. Only a fresh navigation can resume this view.
        document.title = '无法确认登录状态';
        const recover = document.createElement('button');
        recover.textContent = '暂时无法确认登录状态，点击重试';
        recover.addEventListener('click', () => location.reload());
        document.body.append(recover);
        document.documentElement.hidden = false;
        recover.focus();
    }

    function verify() {
        if (signal.aborted || away) return Promise.resolve(false);
        if (pending) return pending;
        const check = verification = new AbortController();
        const timeout = setTimeout(() => check.abort(), 10000);
        pending = fetch(statusURL, {credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal: check.signal})
            .then(async response => {
                if (response.status === 401) return {authenticated: false};
                if (!response.ok) throw new Error();
                return response.json();
            })
            .then(status => {
                if (away || signal.aborted || verification !== check) return false;
                if (typeof status.authenticated !== 'boolean' || status.available === false) throw new Error();
                if (!status.authenticated || !scope || status.scope !== scope) {
                    retire();
                    return false;
                }
                confirmedAt = Date.now();
                if (covered && !document.hidden) {
                    covered = false;
                    document.documentElement.hidden = false;
                }
                return true;
            })
            .catch(() => {
                if (!away && !signal.aborted && verification === check) {
                    invalidateBuffers();
                    if (covered && !document.hidden) retire(true);
                }
                return false;
            })
            .finally(() => {
                clearTimeout(timeout);
                if (verification === check) pending = verification = null;
            });
        return pending;
    }

    async function request(url, options = {}) {
        signal.throwIfAborted();
        const combined = options.signal ? AbortSignal.any([options.signal, signal]) : signal;
        const response = await fetch(url, {...options, signal: combined});
        signal.throwIfAborted();
        if (response.status === 401) void verify();
        return response;
    }
    function cover() {
        covered = true;
        document.documentElement.hidden = true;
        invalidateBuffers();
        verification?.abort();
        verification = pending = null;
    }
    function changed() {
        if (signal.aborted || away) return;
        cover();
        void verify();
    }
    function readCSRF() {
        const key = location.protocol === 'https:' ? '__Host-karaoke_csrf=' : 'karaoke_csrf=';
        const value = document.cookie.split('; ').find(item => item.startsWith(key));
        return value ? decodeURIComponent(value.slice(key.length)) : '';
    }
    window.FrontierPublicSession = Object.freeze({scope, fetch: request, verify, signal, canReuse, csrf: () => sessionCSRF, saveResume, takeResume});
    let channel;
    try { channel = new BroadcastChannel(changeEvent); } catch {}
    if (channel) channel.onmessage = changed;
    window.addEventListener('public-session-recheck', verify);
    window.addEventListener('storage', event => { if (event.key === changeEvent) changed(); });
    window.addEventListener('pagehide', () => {
        away = true;
        cover();
    });
    window.addEventListener('pageshow', event => {
        away = false;
        if (event.persisted) changed();
    });
    document.addEventListener('visibilitychange', () => {
        if (signal.aborted || away) return;
        // Keep the player alive under the cover. A poll started before this
        // transition, even if successful, cannot uncover a restored page.
        if (document.hidden) cover();
        else changed();
    });
    function linkAccount() {
        const entry = document.getElementById('personal-entry');
        if (entry) entry.href = '/account?return_to=' + encodeURIComponent(location.pathname + location.search);
    }
    document.addEventListener('DOMContentLoaded', linkAccount, {once: true});
    window.addEventListener('music-resume-ready', linkAccount);
    if (document.hidden) cover();
    const poll = setInterval(() => { if (!away) void verify(); }, 20000);
})();
