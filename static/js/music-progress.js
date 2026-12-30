(() => {
    'use strict';

    const endpoint = '/api/v1/karaoke/account/listening-position';
    const policy = {credentials:'same-origin', cache:'no-store', redirect:'error'};
    const options = (signal, timeout) => ({
        ...policy, signal:signal ? AbortSignal.any([signal, AbortSignal.timeout(timeout)]) : AbortSignal.timeout(timeout),
    });
    const validCounter = n => Number.isSafeInteger(n) && n >= 0;
    let active;

    function csrf() {
        try {
            const key = location.protocol === 'https:' ? '__Host-karaoke_csrf=' : 'karaoke_csrf=';
            const pair = document.cookie.split('; ').find(item => item.startsWith(key));
            return pair ? decodeURIComponent(pair.slice(key.length)) : '';
        } catch { return ''; }
    }

    async function read(scope, signal) {
        const session = window.FrontierPublicSession;
        const cookie = csrf();
        if (!scope || !cookie || (session && (scope !== session.scope || cookie !== session.csrf()))) {
            throw new DOMException('Session changed', 'SecurityError');
        }
        const response = await (session || window).fetch(endpoint, options(signal, 6000));
        if (response.status === 401 || response.status === 403) throw new DOMException('Session ended', 'SecurityError');
        if (!response.ok) throw new Error('Progress unavailable');
        const data = await response.json();
        signal?.throwIfAborted();
        if (typeof data?.scope !== 'string') throw new Error('Invalid progress proof');
        if (data.scope !== scope || csrf() !== cookie) throw new DOMException('Session changed', 'SecurityError');
        if (!validCounter(data.generation) || !validCounter(data.revision)) {
            throw new Error('Invalid progress proof');
        }
        return data;
    }

    function writerID() {
        if (crypto.randomUUID) return crypto.randomUUID();
        const bytes = crypto.getRandomValues(new Uint8Array(16));
        bytes[6] = (bytes[6] & 15) | 64;
        bytes[8] = (bytes[8] & 63) | 128;
        const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
        return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-');
    }

    function current(owner) {
        return !!owner && (owner === active || owner.closing) && !owner.session.signal.aborted &&
            owner.session === window.FrontierPublicSession && owner.csrf && owner.csrf === csrf();
    }

    function retire(owner) {
        if (!owner) return;
        if (owner === active) active = null;
        owner.closing = false;
        clearTimeout(owner.retry);
        owner.next = owner.sending = null;
    }

    // Capture the fence on explicit user intent. Never re-read it during
    // reconnect or an automatic transition, even after losing a race.
    function begin(record) {
        const session = window.FrontierPublicSession;
        if (!session?.scope || session.signal.aborted || session.csrf() !== csrf()) return;
        const previous = active;
        // Drain a final old-track sample already queued behind an in-flight
        // heartbeat. No retry from a retired generation can reclaim a song.
        let drain = previous?.flight;
        if (previous?.next && !previous.retry) {
            previous.closing = true;
            drain ||= previous.ready;
        } else retire(previous);
        const owner = active = {
            session, csrf:session.csrf(), writer:writerID(), sequence:0, delay:1000,
        };
        const acquire = async () => {
            if (drain) await drain;
            retire(previous);
            if (!current(owner)) return;
            const snapshot = record || await read(session.scope, session.signal);
            if (!current(owner) || snapshot.scope !== session.scope || !validCounter(snapshot.generation)) return;
            owner.generation = snapshot.generation;
            return send(owner);
        };
        owner.ready = acquire().catch(() => retire(owner));
    }

    function sample({media, position_ms, duration_ms, state}, urgent = false) {
        const owner = active;
        if (!current(owner) || !media?.content_version || !(media.resource_id || media.media_id) ||
            !validCounter(position_ms) || !validCounter(duration_ms) || duration_ms === 0 ||
            (state === 'completed' ? position_ms !== duration_ms : position_ms >= duration_ms) ||
            !['playing', 'paused', 'completed'].includes(state)) return;
        owner.next = {
            resource_id:media.resource_id || media.media_id, content_version:media.content_version,
            position_ms, duration_ms, state,
        };
        if (urgent) clearTimeout(owner.retry);
        if (urgent || !owner.retry) return send(owner);
    }

    function send(owner) {
        if (!current(owner) || owner.generation === undefined || owner.flight || !(owner.next || owner.sending)) {
            return owner?.flight;
        }
        clearTimeout(owner.retry);
        owner.retry = null;
        // A response can be lost after commit. Repeat exactly that packet
        // before sending the newest observation with the next sequence.
        if (!owner.sending) {
            owner.sending = {
                scope:owner.session.scope, writer:owner.writer, generation:owner.generation,
                sequence:++owner.sequence, ...owner.next,
            };
            owner.next = null;
        }
        owner.flight = post(owner).finally(() => {
            owner.flight = null;
            if (current(owner) && !owner.retry) return send(owner);
        });
        return owner.flight;
    }

    async function post(owner) {
        const body = owner.sending;
        try {
            const response = await owner.session.fetch(endpoint, {
                ...options(owner.session.signal, 5000), method:'POST', keepalive:true,
                headers:{'Content-Type':'application/json', 'X-Karaoke-CSRF':owner.csrf},
                body:JSON.stringify(body),
            });
            if (!current(owner)) return;
            if (response.status >= 400 && response.status < 500 && response.status !== 429) {
                if (response.status === 403) void owner.session.verify();
                retire(owner);
                return;
            }
            if (!response.ok) throw new Error('Progress not acknowledged');
            const ack = await response.json();
            if (!current(owner)) return;
            if (ack.scope !== body.scope || ack.sequence !== body.sequence || !validCounter(ack.revision) ||
                ack.generation !== body.generation + Number(body.sequence === 1)) {
                retire(owner);
                return;
            }
            owner.generation = ack.generation;
            owner.sending = null;
            owner.delay = 1000;
            if (body.state === 'completed') retire(owner);
        } catch {
            if (!current(owner)) return;
            if (owner.closing) return retire(owner);
            owner.retry = setTimeout(() => send(owner), owner.delay);
            owner.delay = Math.min(30000, owner.delay * 2);
        }
    }

    const flushEvent = 'frontier-music-flush';
    let channel;
    try { channel = new BroadcastChannel(flushEvent); } catch {}
    function localFlush() {
        window.dispatchEvent(new Event(flushEvent));
        return send(active) || active?.ready;
    }
    if (channel) channel.onmessage = event => {
        if (event.data?.ask && current(active)) {
            Promise.resolve(localFlush()).finally(() => channel.postMessage({done:event.data.ask}));
        }
    };
    // Logout is initiated on a different page. Bound the wait, including
    // the case where the only tab with a writer is frozen or already gone.
    function flush() {
        if (!channel) return Promise.race([localFlush(), new Promise(resolve => setTimeout(resolve, 900))]);
        return new Promise(resolve => {
            const ask = writerID();
            const finish = () => {
                channel.removeEventListener('message', receive);
                clearTimeout(timer);
                resolve();
            };
            const receive = event => { if (event.data?.done === ask) finish(); };
            const timer = setTimeout(finish, 900);
            channel.addEventListener('message', receive);
            channel.postMessage({ask});
        });
    }

    window.addEventListener('online', () => send(active));
    window.addEventListener('public-session-ended', () => retire(active));
    window.FrontierMusicProgress = Object.freeze({
        read, csrf, begin, sample, flush,
        login: (...args) => window.FrontierMusicResume?.login(...args),
        confirmed: scope => window.FrontierMusicResume?.confirmed(scope),
        account: scope => window.FrontierMusicResume?.account(scope),
        cancel: () => window.FrontierMusicResume?.cancel(),
    });
})();
