// The page sends no identity, form data, network status, tokens or input events.
'use strict';
let controller, latest;
const stop = new AbortController();
self.onmessage = async event => {
    const msg = event.data;
    if (stop.signal.aborted) return;
    if (msg.type === 'dispose') {
        stop.abort();
        self.close();
    } else if (msg.type === 'view' && latest) {
        latest = msg.view;
        controller?.update(latest);
    } else if (msg.type === 'start' && !latest) {
        latest = msg.view;
        try {
            controller = await self.festivalRenderer(msg.canvas, msg.wasm, latest, value => {
                if (!stop.signal.aborted) self.postMessage(value);
            }, stop.signal);
            if (!stop.signal.aborted && msg.view !== latest) controller.update(latest);
        } catch {
            if (!stop.signal.aborted) self.postMessage({ type: 'loss' });
        }
    }
};
