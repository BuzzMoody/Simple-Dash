import { state } from '../state.js';
import { updateTooltipContent } from './theme.js';
import { getMetricSVG } from '../icons.js';

// The server sends each metric's final label, formatted value and tone; this module only renders them.

const widgetCards = new Map();   // widget id -> card element
const metricRefs = new Map();    // `${id}\u0000${key}` -> { item, label, value, sr }
const slotRefs = new WeakMap();  // value element -> { mask, digits }
const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)');

let cachedContainer = null;
export const getWidgetsContainer = () => {
    if (cachedContainer?.isConnected) return cachedContainer;
    let wc = document.getElementById('widgets-container');
    if (!wc) {
        const sc = document.getElementById('services-container');
        if (!sc) return null;
        wc = document.createElement('div');
        wc.id = 'widgets-container';
        wc.className = 'widgets-container';
        sc.parentNode.insertBefore(wc, sc);
    }
    cachedContainer = wc;
    return wc;
};

// ---------- slot-machine digits ----------

const DIGIT_TEMPLATE = (() => {
    const d = document.createElement('div');
    d.className = 'slot-digit';
    for (const ch of [' ', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9']) {
        const c = document.createElement('div');
        c.className = 'slot-char';
        c.textContent = ch;
        d.append(c);
    }
    return d;
})();

const isSlotChar = (ch) => (ch >= '0' && ch <= '9') || ch === ' ';
// The mask keeps every non-digit character, so "+$5" -> "-$5" (a structural change) rebuilds the slot.
const maskOf = (str) => str.replace(/[0-9 ]/g, '0');

const buildSlot = (el, str) => {
    const slot = document.createElement('div');
    slot.className = 'slot-machine';
    slot.setAttribute('aria-hidden', 'true');
    const digits = [];
    for (let i = 0; i < str.length; i++) {
        const ch = str[i];
        if (isSlotChar(ch)) {
            const d = DIGIT_TEMPLATE.cloneNode(true);
            digits.push(d);
            slot.append(d);
        } else {
            const s = document.createElement('div');
            s.className = 'slot-char';
            s.textContent = ch; // text, never markup: the value comes from an upstream API
            digits.push(null);
            slot.append(s);
        }
    }
    el.querySelector('.slot-machine')?.remove();
    el.append(slot);
    const ref = { mask: maskOf(str), digits };
    slotRefs.set(el, ref);
    return ref;
};

// setSlot rolls each digit to its new position using cached element references (no document lookups).
const setSlot = (el, str, animate) => {
    let ref = slotRefs.get(el);
    if (!ref || ref.mask !== maskOf(str)) {
        ref = buildSlot(el, str);
        animate = false; // new digits have no previous position to roll from
    }
    const transition = animate ? 'transform 1.5s cubic-bezier(0.2, 0.8, 0.2, 1)' : 'none';
    for (let i = 0; i < str.length; i++) {
        const d = ref.digits[i];
        if (!d) continue;
        const idx = str[i] === ' ' ? 0 : str.charCodeAt(i) - 47; // ' ' -> 0, '0' -> 1 ... '9' -> 10
        d.style.transition = transition;
        d.style.transform = `translateY(calc(-100% / 11 * ${idx}))`;
    }
};

// Pulses are started after all DOM writes, with one batched style read, using the Web Animations API (no forced
// layout to restart a CSS transition).
const runPulses = (els) => {
    if (!els.length) return;
    const colours = els.map((el) => getComputedStyle(el).color);
    els.forEach((el, i) => {
        el.animate(
            [
                { color: `color-mix(in srgb, ${colours[i]} 50%, #fff)`, transform: 'scale(1.08)' },
                { color: colours[i], transform: 'scale(1)' },
            ],
            { duration: 400, easing: 'ease-out' },
        );
    });
};

// ---------- status badge ----------

const relativeTime = (iso) => {
    const t = Date.parse(iso);
    if (Number.isNaN(t)) return '';
    const s = Math.max(0, Math.round((Date.now() - t) / 1000));
    if (s < 60) return 'just now';
    if (s < 3600) return `${Math.floor(s / 60)}m ago`;
    if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
    return `${Math.floor(s / 86400)}d ago`;
};

const updateBadge = (card, result) => {
    let badge = card.querySelector('.widget-badge');
    const status = result.status || 'ok';
    if (status === 'ok') {
        badge?.remove();
        return;
    }
    if (!badge) {
        badge = document.createElement('span');
        badge.className = 'widget-badge';
        card.append(badge);
    }
    badge.dataset.status = status;
    badge.dataset.updatedAt = result.updated_at || '';
    badge.textContent = status === 'stale' ? `⚠ ${relativeTime(result.updated_at)}` : '✕ Unavailable';
    badge.title = result.error || '';
    badge.setAttribute('aria-label', status === 'stale'
        ? `Data from ${relativeTime(result.updated_at)}: ${result.error || 'update failed'}`
        : `Unavailable: ${result.error || 'update failed'}`);
};

// Keep "3m ago" honest while a widget stays stale.
setInterval(() => {
    document.querySelectorAll('.widget-badge[data-status="stale"]').forEach((b) => {
        b.textContent = `⚠ ${relativeTime(b.dataset.updatedAt)}`;
    });
}, 30000);

// ---------- cards ----------

const placeCard = (container, card, id) => {
    // Keep cards in config order even though per-widget updates arrive in any order.
    const ids = (state.config?.widgets || []).map((w) => w.id);
    const after = ids.slice(ids.indexOf(id) + 1);
    const next = after.map((wid) => widgetCards.get(wid)).find((c) => c?.isConnected);
    container.insertBefore(card, next || null);
};

// syncLink makes the whole card a link when the widget has `link:` in config. A transparent anchor is laid over the
// card (rather than turning the card into an <a>), so the link can come and go on a config reload without a rebuild.
const syncLink = (card, wConfig) => {
    let a = card.querySelector(':scope > .widget-link');
    if (!wConfig.link) {
        a?.remove();
        card.tabIndex = 0;
        return;
    }
    if (!a) {
        a = document.createElement('a');
        a.className = 'widget-link';
        card.append(a);
    }
    a.href = wConfig.link; // validated by the server as http(s)
    if (state.config?.new_tabs !== false) {
        a.target = '_blank';
        a.rel = 'noopener noreferrer';
    } else {
        a.removeAttribute('target');
        a.removeAttribute('rel');
    }
    a.setAttribute('aria-label', `Open ${wConfig.name || 'widget'}`);
    card.removeAttribute('tabindex'); // the link takes keyboard focus instead of the card
};

const ensureCard = (wConfig) => {
    let card = widgetCards.get(wConfig.id);
    if (card?.isConnected) return card;
    const container = getWidgetsContainer();
    if (!container) return null;

    card = document.createElement('div');
    card.id = wConfig.id;
    card.className = 'widget-card stagger-in';
    card.tabIndex = 0;

    const tooltipBox = document.createElement('div');
    tooltipBox.className = 'tooltip-box';
    updateTooltipContent(tooltipBox, wConfig.name || 'Widget');
    card.append(tooltipBox);

    const metrics = document.createElement('div');
    metrics.className = 'widget-metrics';
    card.append(metrics);

    syncLink(card, wConfig);
    widgetCards.set(wConfig.id, card);
    placeCard(container, card, wConfig.id);
    return card;
};

const ensureMetric = (card, id, metric) => {
    const key = `${id}\u0000${metric.key}`;
    let refs = metricRefs.get(key);
    if (refs?.item.isConnected) return refs;

    const item = document.createElement('div');
    item.className = 'metric-item';
    item.dataset.key = metric.key;

    const icon = document.createElement('span');
    icon.className = 'metric-icon';
    icon.innerHTML = getMetricSVG(metric.icon || metric.key); // static markup from icons.js

    const label = document.createElement('span');
    label.className = 'metric-label';

    const value = document.createElement('span');
    value.className = 'metric-value';
    const sr = document.createElement('span');
    sr.className = 'sr-only'; // what screen readers announce; the slot machine is aria-hidden
    value.append(sr);

    item.append(icon, label, value);
    card.querySelector('.widget-metrics').append(item);
    refs = { item, label, value, sr };
    metricRefs.set(key, refs);
    return refs;
};

const renderWidget = (wConfig, result, pulses) => {
    const card = ensureCard(wConfig);
    if (!card) return;
    const id = wConfig.id;
    const status = result.status || 'ok';
    const error = status === 'ok' ? '' : (result.error || '');

    if (card.dataset.status !== status || card.dataset.error !== error) {
        card.dataset.status = status;
        card.dataset.error = error;
        updateTooltipContent(card.querySelector('.tooltip-box'), wConfig.name || 'Widget', error);
    }
    updateBadge(card, result);

    const wrapper = card.querySelector('.widget-metrics');
    const metrics = result.metrics || [];
    let placeholder = wrapper.querySelector('.metric-placeholder');
    if (!metrics.length) {
        if (!placeholder && status === 'error') {
            placeholder = document.createElement('div');
            placeholder.className = 'metric-item metric-placeholder';
            placeholder.innerHTML = '<span class="metric-value">—</span>';
            wrapper.append(placeholder);
        }
        return;
    }
    placeholder?.remove();

    const seen = new Set();
    const animateAllowed = !reduceMotion.matches;
    for (const metric of metrics) {
        seen.add(metric.key);
        const refs = ensureMetric(card, id, metric);
        const label = metric.label ?? '';
        if (refs.label.textContent !== label) refs.label.textContent = label;

        const tone = metric.tone || '';
        if ((refs.value.dataset.tone || '') !== tone) refs.value.dataset.tone = tone;

        const formatted = String(metric.formatted ?? '');
        if (refs.sr.textContent !== formatted) refs.sr.textContent = formatted;

        const prev = refs.value.dataset.val;
        if (prev === formatted) continue;
        refs.value.dataset.val = formatted;
        const animate = prev !== undefined && animateAllowed;
        setSlot(refs.value, formatted, animate);
        if (animate) pulses.push(refs.value);
    }

    // Drop metrics the widget no longer reports (e.g. its type changed in config).
    wrapper.querySelectorAll('.metric-item[data-key]').forEach((item) => {
        if (!seen.has(item.dataset.key)) {
            metricRefs.delete(`${id}\u0000${item.dataset.key}`);
            item.remove();
        }
    });
};

// renderWidgets renders a full snapshot (the SSE init event, or a re-render after a config reload).
export const renderWidgets = (widgetsData) => {
    const widgets = state.config?.widgets;
    if (!widgets) return;
    const pulses = [];
    for (const wConfig of widgets) {
        const result = widgetsData?.[wConfig.id];
        if (result) renderWidget(wConfig, result, pulses);
    }
    runPulses(pulses);
};

// updateWidget renders one widget's update (the SSE widget event).
export const updateWidget = (id, result) => {
    if (!result) return;
    state.widgetsData[id] = result;
    const wConfig = state.config?.widgets?.find((w) => w.id === id);
    if (!wConfig) return;
    const pulses = [];
    renderWidget(wConfig, result, pulses);
    runPulses(pulses);
};

// reconcileWidgets brings the existing cards in line with a new config without tearing them down: removed widgets
// go, renamed ones get a new tooltip, order follows the config, and everything re-renders from the last data at once.
export const reconcileWidgets = (config) => {
    const wanted = new Map((config.widgets || []).map((w) => [w.id, w]));
    for (const [id, card] of widgetCards) {
        if (!wanted.has(id)) {
            card.remove();
            widgetCards.delete(id);
            delete state.widgetsData[id];
            for (const key of metricRefs.keys()) {
                if (key.startsWith(`${id}\u0000`)) metricRefs.delete(key);
            }
        }
    }
    const container = getWidgetsContainer();
    for (const [id, wConfig] of wanted) {
        const card = widgetCards.get(id);
        if (!card || !container) continue;
        updateTooltipContent(card.querySelector('.tooltip-box'), wConfig.name || 'Widget', card.dataset.error || '');
        syncLink(card, wConfig);
        container.append(card); // moves the node into config order; no rebuild
    }
    renderWidgets(state.widgetsData);
};
