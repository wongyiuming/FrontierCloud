(function observeClientNetwork() {
    const embedded = document.getElementById('frontierCloudNetworkConfig');
    let config = {};
    if (embedded) {
        try { config = JSON.parse(embedded.textContent) || {}; } catch (_error) { /* Invalid config is reported as disabled. */ }
    }
    const configuredUrls = embedded ? config.stun_urls : window.frontierCloudStunUrls;
    // The server reserves slot zero for Master. Filtering an invalid URL
    // must not transfer that role to the next surviving Storage endpoint.
    const masterUrl = Array.isArray(configuredUrls) ? configuredUrls[0] : null;
    const urls = Array.isArray(configuredUrls)
        ? [...new Set(configuredUrls.filter(url => typeof url === 'string' && /^stun:(?:[a-z0-9.-]+|\[[0-9a-f:]+\]):\d{1,5}$/i.test(url)))] : [];
    const interval = Math.max(30000, Number(embedded ? config.interval_ms : window.frontierCloudWebrtcIntervalMs) || 30000);
    let busy = false;
    let stopped = false;
    let cancelPeer = null;
    let scheduled = null;
    let cancelReport = null;
    let visibilityEpoch = 0;

    async function report(addresses, failure = null) {
        window.frontierCloudObservedAddresses = [...addresses].slice(0, 8);
        window.dispatchEvent(new CustomEvent('frontiercloud-network-observation', {detail: {addresses: window.frontierCloudObservedAddresses, failure}}));
        const controller = new AbortController();
        let finish;
        const deadline = new Promise(resolve => { finish = resolve; });
        const abort = () => { controller.abort(); finish(); };
        cancelReport = abort;
        const timer = setTimeout(abort, 2000);
        try {
            await Promise.race([fetch('/api/v1/media/network-observation', {
                method: 'POST', headers: {'Content-Type': 'application/json'},
                body: JSON.stringify({addresses: [...addresses].slice(0, 8), failure}), signal: controller.signal,
            }), deadline]);
        } catch (_error) { /* Observation never blocks playback. */ }
        finally { clearTimeout(timer); cancelReport = null; }
    }

    function probeOne(url, addresses, gather) {
        return new Promise(resolve => {
            let peer;
            let timer;
            let finished = false;
            let sawIceError = false;
            let preparing = false;
            const controller = new AbortController();
            const finish = failure => {
                if (finished) return;
                finished = true;
                if (timer) clearTimeout(timer);
                controller.abort();
                if (peer) peer.close();
                cancelPeer = null;
                resolve(failure);
            };
            cancelPeer = () => finish('cancelled');
            try {
                // One URL in one live peer: browser ICE cannot fan out across nodes.
                peer = new RTCPeerConnection({iceServers: gather ? [{urls: url}] : [], iceTransportPolicy: 'all'});
                peer.createDataChannel('network-observation');
                peer.addEventListener('icecandidate', event => {
                    if (!event.candidate) { if (!preparing) finish(sawIceError ? 'ice_error' : 'no_srflx'); return; }
                    if (!gather) return;
                    const candidate = event.candidate;
                    if (candidate.type !== 'srflx' && !/\styp\ssrflx(?:\s|$)/.test(candidate.candidate || '')) return;
                    const parts = String(candidate.candidate || '').split(/\s+/);
                    const address = candidate.address || parts[4];
                    if (address && addresses.size < 8) addresses.add(address);
                });
                peer.addEventListener('icecandidateerror', () => { sawIceError = true; });
                peer.addEventListener('icegatheringstatechange', () => {
                    if (!preparing && peer.iceGatheringState === 'complete') finish(sawIceError ? 'ice_error' : 'no_srflx');
                });
                timer = setTimeout(() => finish('timeout'), 3000);
                peer.createOffer().then(async offer => {
                    if (finished) return;
                    const field = name => (offer.sdp || '').split(/\r?\n/).find(line => line.startsWith(name))?.slice(name.length);
                    const user = field('a=ice-ufrag:'), password = field('a=ice-pwd:'), mid = field('a=mid:');
                    preparing = !gather && Boolean(user && password && mid);
                    await peer.setLocalDescription(offer);
                    if (finished || !preparing) return;
                    const response = await fetch('/api/v1/media/network-observation', {
                        method: 'POST', signal: controller.signal, headers: {'Content-Type': 'application/json'},
                        body: JSON.stringify({prepare: {target: url, user, password}}),
                    });
                    if (finished) return;
                    if (!response.ok) {
                        preparing = false;
                        if (peer.iceGatheringState === 'complete') finish('no_srflx');
                        return;
                    }
                    const remote = await response.json();
                    if (finished) return;
                    if (!/^[A-Za-z0-9+/]{4,128}$/.test(remote.user) || !/^[A-Za-z0-9+/]{22,256}$/.test(remote.password)
                        || !/^\d{1,3}(\.\d{1,3}){3}$/.test(remote.address)) throw Error('invalid probe parameters');
                    const pin = Array.from(crypto.getRandomValues(new Uint8Array(32)), byte => byte.toString(16).padStart(2,'0')).join(':');
                    const port = Number(url.slice(url.lastIndexOf(':')+1));
                    const lines = ['v=0','o=- 1 1 IN IP4 0.0.0.0','s=-','t=0 0','a=group:BUNDLE '+mid,
                        'm=application 9 UDP/DTLS/SCTP webrtc-datachannel','c=IN IP4 0.0.0.0','a=mid:'+mid,
                        'a=ice-ufrag:'+remote.user,'a=ice-pwd:'+remote.password,'a=fingerprint:sha-256 '+pin,
                        'a=setup:passive','a=sctp-port:5000','a=candidate:1 1 UDP 2130706431 '+remote.address+' '+port+' typ host','a=end-of-candidates',''];
                    await peer.setRemoteDescription({type:'answer',sdp:lines.join('\r\n')});
                }).catch(() => finish('ice_error'));
            } catch (_error) { finish('unsupported'); }
        });
    }

    async function sweep() {
        if (stopped || document.hidden) return;
        const epoch = visibilityEpoch;
        if (!urls.length) { await report([], 'disabled'); return; }
        if (typeof RTCPeerConnection !== 'function') { await report([], 'unsupported'); return; }
        const addresses = new Set();
        let failure = urls.includes(masterUrl) ? 'no_srflx' : 'disabled';
        for (const url of urls) {
            if (stopped || document.hidden || epoch !== visibilityEpoch) return;
            const result = await probeOne(url, addresses, url === masterUrl);
            // Only the Master gathers a browser STUN result. Storage owns its
            // signed observation and can have recorded it before our timer closes ICE.
            if (url === masterUrl) failure = result;
            if (stopped || document.hidden || epoch !== visibilityEpoch) return;
            // Yield between nodes; no simultaneous candidate gathering or rounds.
            if (!stopped) await new Promise(resolve => setTimeout(resolve, 250));
        }
        // A separate peer lets Master verify return reachability without
        // treating its own ICE endpoint as the browser's gathering server.
        if (urls.includes(masterUrl) && !stopped && !document.hidden && epoch === visibilityEpoch) {
            await probeOne(masterUrl, addresses, false);
        }
        if (!stopped && !document.hidden && epoch === visibilityEpoch) await report(addresses, addresses.size ? null : failure);
    }
    // A Web Lock serializes active sweeps but is released on navigation.
    // Share only a coarse deadline, never addresses, ICE data or user IDs.
    const cooldownKey = 'frontiercloud-stun-next-check';
    function deferNextSweep() {
        try {
            window.localStorage?.setItem(cooldownKey, String(Math.ceil((Date.now() + interval) / 1000)));
        } catch { /* Storage may be unavailable. The page timer still applies. */ }
    }

    async function sweepIfDue() {
        if (stopped || document.hidden) return;
        try {
            const remaining = Number(window.localStorage?.getItem(cooldownKey)) * 1000 - Date.now();
            if (remaining > 0 && remaining < interval + 1000) return remaining;
        } catch { /* Privacy mode can disable storage. */ }
        // Cover navigation during an outstanding probe, then start the full
        // cooldown after the last preparation or report has settled.
        deferNextSweep();
        try { await sweep(); }
        finally { deferNextSweep(); }
    }

    async function probe() {
        if (busy || stopped || document.hidden) return;
        busy = true;
        let delay;
        try {
            if (typeof navigator !== 'undefined' && navigator.locks) {
                // Read and update the shared deadline inside the origin lease.
                delay = await navigator.locks.request('frontiercloud-stun-observation', {ifAvailable: true},
                    lock => lock ? sweepIfDue() : undefined);
            } else { delay = await sweepIfDue(); }
        } finally {
            busy = false;
            if (!stopped && !document.hidden) scheduled = setTimeout(probe, delay || interval);
        }
    }
    if (window.addEventListener) {
        window.addEventListener('pagehide', () => {
            visibilityEpoch++;
            stopped = true;
            if (scheduled) clearTimeout(scheduled);
            if (cancelPeer) cancelPeer();
            if (cancelReport) cancelReport();
        });
        window.addEventListener('pageshow', event => {
            if (!event.persisted) return;
            stopped = false;
            if (scheduled) clearTimeout(scheduled);
            // Resume only after a cooldown; an older cancelled sweep must finish first.
            if (!busy) scheduled = setTimeout(probe, interval);
        });
    }
    if (document.addEventListener) {
        document.addEventListener('visibilitychange', () => {
            visibilityEpoch++;
            if (scheduled) clearTimeout(scheduled);
            if (document.hidden) {
                if (cancelPeer) cancelPeer();
                if (cancelReport) cancelReport();
            } else if (!stopped && !busy) {
                scheduled = setTimeout(probe, interval);
            }
        });
    }
    probe();
})();

(function loadTemporaryPlaybackContinuityDiagnostics() {
    const retireAt = Date.parse('2026-10-15T00:00:00Z');
    if (Date.now() >= retireAt || typeof PLAYER_KIND === 'undefined' || PLAYER_KIND !== 'audio') return;
    if (document.getElementById('frontierCloudPlaybackContinuityDiagnostics')) return;
    const script = document.createElement('script');
    script.id = 'frontierCloudPlaybackContinuityDiagnostics';
    script.src = '/static/js/playback-continuity-diagnostics.js';
    script.async = true;
    document.head.appendChild(script);
})();
