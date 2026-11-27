// Live updates over Server-Sent Events.
//
// The browser reconnects by itself (the server sends `retry: 3000`), so a dropped connection is not closed here.
// Only a fatal failure (EventSource.CLOSED, e.g. a non-200 answer) falls back to manual reconnects with exponential
// backoff and jitter. Every (re)connect starts with an `init` snapshot carrying the config revision; if it differs from
// the config this page holds, the page refetches it (the server may have restarted with a new config).

let source = null;
let knownRev = null;
let backoff = 1000;
let retryTimer = 0;

export const setKnownConfigRev = (rev) => {
    knownRev = rev || null;
};

const parse = (event) => {
    try {
        return JSON.parse(event.data);
    } catch (err) {
        console.error(`SSE ${event.type} parse error:`, err);
        return null;
    }
};

export const initSSE = (handlers) => {
    clearTimeout(retryTimer);
    source?.close();
    source = new EventSource('/api/status/stream');
    const es = source;

    es.addEventListener('open', () => {
        backoff = 1000;
        handlers.onConnection('live');
    });

    es.addEventListener('error', () => {
        if (es !== source) return;
        if (es.readyState === EventSource.CLOSED) {
            handlers.onConnection('offline');
            const delay = backoff + Math.random() * 500;
            backoff = Math.min(backoff * 2, 30000);
            retryTimer = setTimeout(() => initSSE(handlers), delay);
        } else {
            handlers.onConnection('reconnecting'); // the browser is retrying on its own
        }
    });

    es.addEventListener('init', (e) => {
        const data = parse(e);
        if (!data) return;
        const configChanged = knownRev !== null && !!data.config_rev && data.config_rev !== knownRev;
        handlers.onInit(data, configChanged);
    });

    es.addEventListener('services', (e) => {
        const data = parse(e);
        if (data) handlers.onServices(data);
    });

    es.addEventListener('widget', (e) => {
        const data = parse(e);
        if (data?.id) handlers.onWidget(data.id, data.result);
    });

    es.addEventListener('config_reload', (e) => {
        const data = parse(e);
        if (data) handlers.onConfigReload(data.config_rev);
    });

    es.addEventListener('config_error', (e) => {
        const data = parse(e);
        if (data) handlers.onConfigError(data.errors || []);
    });
};
