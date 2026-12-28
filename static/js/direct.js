// Start only on authenticated business pages. The worker stores no user
// data and never handles administration, authentication or page navigation.
(() => {
    'use strict';
    const sw = navigator.serviceWorker;
    const active = () => sw?.controller && new URL(sw.controller.scriptURL).pathname === '/media-access.js';
    async function connect() {
        if (!sw || !window.isSecureContext) return false;
        if (active()) return true;
        try {
            await sw.register('/media-access.js', {scope: '/', updateViaCache: 'none'});
            if (active()) return true;
            return await new Promise(resolve => {
                function finish() {
                    sw.removeEventListener('controllerchange', finish);
                    clearTimeout(timer);
                    resolve(Boolean(active()));
                }
                const timer = setTimeout(finish, 8000);
                sw.addEventListener('controllerchange', finish);
            });
        } catch {
            // Local and Relay remain available. Direct always fails closed.
            return false;
        }
    }
    sw?.addEventListener('message', event => {
        if (event.source === sw.controller && event.data === 'public-session-recheck') {
            window.dispatchEvent(new Event('public-session-recheck'));
        }
    });
    window.publicMediaReady = connect();
})();
