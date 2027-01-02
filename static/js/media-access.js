'use strict';

// A fresh, independent header follows each media redirect. The Master binds
// the holder and the signed ticket to the authenticated request. Neither the
// session nor the CSRF token is forwarded to a cross-origin storage endpoint.
self.addEventListener('install', event => event.waitUntil(self.skipWaiting()));
self.addEventListener('activate', event => event.waitUntil(self.clients.claim()));

const mediaPath = /^\/api\/v1\/(?:media\/stream|karaoke\/(?:stream|account\/recordings\/[a-f0-9]{32}\/(?:stream|download)))$/;

async function readMedia(request, clientId) {
    const headers = new Headers();
    for (const field of ['Accept', 'Range', 'If-Range', 'If-Modified-Since', 'If-None-Match']) {
        if (request.headers.has(field)) headers.set(field, request.headers.get(field));
    }
    const nonce = crypto.getRandomValues(new Uint8Array(32));
    headers.set('X-Media-Holder', btoa(String.fromCharCode(...nonce))
        .replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, ''));
    const response = await fetch(request.url, {
        method: request.method, headers, cache: 'no-store', mode: 'cors',
        credentials: 'same-origin', referrerPolicy: 'no-referrer', signal: request.signal
    });
    if (response.status === 401 && clientId) {
        const client = await self.clients.get(clientId);
        client?.postMessage('public-session-recheck');
    }
    // Some native players use the final response URL for the next byte
    // range. A storage URL alone lacks the holder bound to that request.
    // Keep the element on the original entry URL and stream the same body.
    if (response.redirected && (request.destination === 'audio' || request.destination === 'video')) {
        return new Response(response.body, {
            status: response.status, statusText: response.statusText, headers: response.headers,
        });
    }
    return response;
}

self.addEventListener('fetch', event => {
    const request = event.request;
    if (request.method !== 'GET' && request.method !== 'HEAD') return;
    const url = new URL(request.url);
    if (url.origin === self.location.origin && mediaPath.test(url.pathname)) {
        event.respondWith(readMedia(request, event.clientId));
    }
});
