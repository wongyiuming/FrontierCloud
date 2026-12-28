// The page sends no identity, form data, network status, tokens or input events.
'use strict';
let controller, latest;
const stop = new AbortController();
self.onmessage = async event => {
    const msg = event.data;
    if (msg.type === 'dispose') {
        stop.abort();
        self.close();
    } else if (msg.type === 'view') {
        latest = msg.view;
        controller?.update(latest);
    } else if (msg.type === 'start' && !latest) {
        latest = msg.view;
        try {
            importScripts(msg.bridge);
            controller = await self.festivalRenderer(msg.canvas, msg.wasm, latest, value => self.postMessage(value), stop.signal);
            if (msg.view !== latest) controller.update(latest);
        } catch {
            self.postMessage({ type: 'loss' });
        }
    }
};
