import { state, setState } from './state.js';
import { initTheme } from './components/theme.js';
import { initClock, fetchWeather } from './components/weather.js';
import { initSearch } from './components/search.js';
import { initTooltips, initMobileMenu } from './components/tooltips.js';
import { renderServices, checkUrlVisibility, createThemedLogo, updateStatusIndicators, initCardTilt } from './components/services.js';
import { renderWidgets, updateWidget, reconcileWidgets } from './components/widgets.js';
import { initSSE, setKnownConfigRev } from './sse.js';

const headerTitle = document.getElementById('header-title');
const announcementsContainer = document.getElementById('announcements');
const buttonsContainer = document.getElementById('buttons');
const groupToggle = document.getElementById('group-toggle');
const layoutToggle = document.getElementById('layout-toggle');
const connectionPill = document.getElementById('connection-status');

const storeSet = (key, value) => {
    try {
        localStorage.setItem(key, value);
    } catch { /* storage blocked: the preference just isn't remembered */ }
};

const showErrorToast = (message) => {
    const toast = document.createElement('div');
    toast.className = 'announcement outage toast';
    toast.setAttribute('role', 'alert');
    toast.textContent = message;
    document.body.appendChild(toast);
    setTimeout(() => toast.remove(), 5000);
};

export const updateGroupToggleButton = () => {
    if (!groupToggle) return;
    const iconFolder = `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"></path></svg>`;
    const iconAZ = `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m3 16 4 4 4-4"/><path d="M7 20V4"/><path d="M20 8h-5"/><path d="M15 10V6.5a2.5 2.5 0 0 1 5 0V10"/><path d="M15 14h5l-5 6h5"/></svg>`;
    const text = state.groupBy === 'category' ? 'A-Z Sort' : 'Categories';
    const svg = state.groupBy === 'category' ? iconAZ : iconFolder;
    groupToggle.innerHTML = `${svg}<span>${text}</span>`;
    groupToggle.setAttribute('data-tooltip', state.groupBy === 'category' ? 'Sort Alphabetically' : 'Group by Categories');
};

export const updateLayoutToggleButton = () => {
    if (!layoutToggle) return;
    const iconList = `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="8" y1="6" x2="21" y2="6"></line><line x1="8" y1="12" x2="21" y2="12"></line><line x1="8" y1="18" x2="21" y2="18"></line><line x1="3" y1="6" x2="3.01" y2="6"></line><line x1="3" y1="12" x2="3.01" y2="12"></line><line x1="3" y1="18" x2="3.01" y2="18"></line></svg>`;
    const iconGrid = `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7" height="7"></rect><rect x="14" y="3" width="7" height="7"></rect><rect x="14" y="14" width="7" height="7"></rect><rect x="3" y="14" width="7" height="7"></rect></svg>`;
    const text = state.layout === 'grid' ? 'List' : 'Groups';
    const svg = state.layout === 'grid' ? iconList : iconGrid;
    layoutToggle.innerHTML = `${svg}<span>${text}</span>`;
    layoutToggle.setAttribute('data-tooltip', state.layout === 'grid' ? 'Switch to List View' : 'Switch to Groups View');

    document.body.classList.toggle('list-view', state.layout === 'list');
    if (groupToggle) groupToggle.style.display = state.layout === 'list' ? 'none' : 'flex';
};

const renderHeader = (config) => {
    if (config.header && headerTitle) {
        headerTitle.textContent = config.header;
        document.title = config.header;
    }
    if (config.header_colors && config.header_colors.length >= 2) {
        document.documentElement.style.setProperty('--header-color-1', config.header_colors[0]);
        document.documentElement.style.setProperty('--header-color-2', config.header_colors[1]);
    } else {
        document.documentElement.style.removeProperty('--header-color-1');
        document.documentElement.style.removeProperty('--header-color-2');
    }
};

// Announcements from config, plus any config problems the server reports (invalid widgets, a rejected reload).
const renderAnnouncements = () => {
    if (!announcementsContainer) return;
    announcementsContainer.innerHTML = '';
    const anns = state.config?.announcements || [];
    anns.forEach((ann) => {
        const el = document.createElement('div');
        el.className = `announcement ${ann.type || 'default'}`;
        el.textContent = ann.text;
        announcementsContainer.appendChild(el);
    });
    if (state.configErrors.length) {
        const el = document.createElement('div');
        el.className = 'announcement outage config-errors';
        el.setAttribute('role', 'alert');
        const title = document.createElement('strong');
        title.textContent = 'Configuration problem';
        const list = document.createElement('ul');
        state.configErrors.forEach((msg) => {
            const li = document.createElement('li');
            li.textContent = msg;
            list.appendChild(li);
        });
        el.append(title, list);
        announcementsContainer.appendChild(el);
    }
};

const renderButtons = (config) => {
    if (!buttonsContainer) return;
    buttonsContainer.innerHTML = '';
    (config.buttons || []).forEach((btn) => {
        const el = document.createElement('a');
        el.className = 'btn';
        el.href = btn.url;
        if (config.new_tabs !== false) {
            el.target = '_blank';
            el.rel = 'noopener noreferrer';
        }
        if (btn.name) el.setAttribute('data-tooltip', btn.name);

        const logo = createThemedLogo(btn.logo_light || btn.logo, btn.logo_dark || btn.logo, btn.name, 'btn-logo', 'btn-logo-wrapper', btn.icon, 'margin-right: 0.3rem;');
        if (logo) {
            el.appendChild(logo);
        } else if (btn.icon) {
            const iconSpan = document.createElement('span');
            iconSpan.style.marginRight = '0.3rem';
            iconSpan.textContent = btn.icon;
            el.appendChild(iconSpan);
        }
        const nameSpan = document.createElement('span');
        nameSpan.textContent = btn.name;
        el.appendChild(nameSpan);
        buttonsContainer.appendChild(el);
    });
};

const versionMeta = document.querySelector('meta[name="version"]');
const appVersion = versionMeta && versionMeta.content !== '{{VERSION}}' ? versionMeta.content : 'dev';
const displayVersion = appVersion === 'dev' ? 'vdev' : (appVersion.includes('.') && !appVersion.startsWith('v') ? `v${appVersion}` : appVersion);

// Releases are fetched once per page load, not on every config reload.
const releasesPromise = appVersion === 'dev'
    ? Promise.resolve([])
    : fetch('/api/releases').then((r) => (r.ok ? r.json() : [])).catch(() => []);

const parseMarkdownLinks = (text) => {
    const frag = document.createDocumentFragment();
    text = text.replace(/&copy;/gi, '©').replace(/&bull;/gi, '•').replace(/&middot;/gi, '·').replace(/&mdash;/gi, '—').replace(/&ndash;/gi, '–');
    const regex = /\[([^\]]+)\]\(([^)]+)\)/g;
    let lastIdx = 0;
    let match;
    while ((match = regex.exec(text)) !== null) {
        if (match.index > lastIdx) frag.appendChild(document.createTextNode(text.substring(lastIdx, match.index)));
        const a = document.createElement('a');
        a.href = match[2];
        a.target = '_blank';
        a.rel = 'noopener noreferrer';
        a.textContent = match[1];
        frag.appendChild(a);
        lastIdx = regex.lastIndex;
    }
    if (lastIdx < text.length) frag.appendChild(document.createTextNode(text.substring(lastIdx)));
    return frag;
};

const buildChangelog = (release) => {
    const popup = document.createElement('div');
    popup.className = 'changelog-popup';
    popup.id = 'changelog-popup';
    // A native popover: light-dismiss (outside click, Esc) and focus return come from the browser, so no
    // document-level click listener is needed.
    popup.setAttribute('popover', '');

    const header4 = document.createElement('h4');
    const clSpan = document.createElement('span');
    clSpan.textContent = 'Changelog';
    const tagSpan = document.createElement('span');
    tagSpan.textContent = release.tag_name;
    header4.append(clSpan, document.createTextNode(' '), tagSpan);
    popup.appendChild(header4);

    const contentWrapper = document.createElement('div');
    contentWrapper.className = 'changelog-content-wrapper';
    const ul = document.createElement('ul');
    ul.className = 'changelog-list';
    const bodyText = (release.body || 'No release notes available.').replace(/\*\*Full Changelog\*\*: .*/g, '');
    bodyText.split('\n').forEach((raw) => {
        const line = raw.trim();
        if (!line) return;
        const itemText = line.replace(/^[*-]\s+/, '');
        const li = document.createElement('li');
        const match = itemText.match(/\b([a-f0-9]{7,40})\b/i);
        if (match) {
            const i = document.createElement('i');
            i.textContent = match[0];
            li.append(document.createTextNode(itemText.substring(0, match.index)), i, document.createTextNode(itemText.substring(match.index + match[0].length)));
        } else {
            li.textContent = itemText;
        }
        ul.appendChild(li);
    });
    contentWrapper.appendChild(ul);
    popup.appendChild(contentWrapper);
    return popup;
};

let footerAbort = null;

const renderFooter = (config) => {
    const footerEl = document.getElementById('footer');
    if (!footerEl) return;
    footerAbort?.abort(); // drops every listener the previous render added
    footerAbort = new AbortController();
    const { signal } = footerAbort;

    const repoLink = `[${displayVersion}](https://github.com/BuzzMoody/Simple-Dash)`;
    const footerText = config.footer ? `${config.footer} • ${repoLink}` : repoLink;

    footerEl.innerHTML = '';
    const footerTextSpan = document.createElement('span');
    footerTextSpan.id = 'footer-text';
    footerTextSpan.style.opacity = '0.7';
    footerTextSpan.appendChild(parseMarkdownLinks(footerText));
    footerEl.appendChild(footerTextSpan);

    const changelogContainer = document.createElement('span');
    changelogContainer.id = 'changelog-container';
    footerEl.appendChild(changelogContainer);

    const updateIndicator = document.createElement('span');
    updateIndicator.id = 'update-indicator';
    footerEl.appendChild(updateIndicator);

    releasesPromise.then((releases) => {
        if (signal.aborted || !Array.isArray(releases) || !releases.length) return;
        const latest = releases[0];
        const current = appVersion.replace(/^v/, '');
        const latestNumber = latest.tag_name.replace(/^v/, '');

        if (latestNumber !== current) {
            const updateA = document.createElement('a');
            updateA.href = latest.html_url;
            updateA.target = '_blank';
            updateA.rel = 'noopener noreferrer';
            updateA.className = 'update-indicator';
            updateA.setAttribute('data-tooltip', `Update Available: ${displayVersion} → v${latestNumber}`);
            updateA.textContent = 'Update';
            updateIndicator.appendChild(updateA);
        }

        const release = releases.find((r) => r.tag_name.replace(/^v/, '') === current) || latest;
        const popup = buildChangelog(release);
        const btn = document.createElement('button');
        btn.className = 'changelog-btn';
        btn.type = 'button';
        btn.setAttribute('data-tooltip', 'Changelog');
        btn.setAttribute('aria-label', 'Changelog');
        btn.setAttribute('popovertarget', popup.id);
        btn.innerHTML = `<svg viewBox="0 0 24 24" width="16" height="16" stroke="currentColor" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"></path><polyline points="14 2 14 8 20 8"></polyline><line x1="16" y1="13" x2="8" y2="13"></line><line x1="16" y1="17" x2="8" y2="17"></line><polyline points="10 9 9 9 8 9"></polyline></svg>`;

        // The top layer has no positioned ancestor, so anchor the popup above its button when it opens.
        popup.addEventListener('beforetoggle', (e) => {
            if (e.newState !== 'open') return;
            const r = btn.getBoundingClientRect();
            const width = Math.min(500, window.innerWidth - 32);
            const left = Math.min(Math.max(16, r.left + r.width / 2 - width / 2), window.innerWidth - width - 16);
            popup.style.width = `${width}px`;
            popup.style.left = `${left}px`;
            popup.style.bottom = `${window.innerHeight - r.top + 8}px`;
        }, { signal });

        changelogContainer.append(btn, popup);
    });
};

const renderDashboard = (config) => {
    renderHeader(config);
    renderAnnouncements();
    renderButtons(config);
    renderFooter(config);

    if (config.favicon && config.favicon.endsWith('.svg')) {
        let link = document.querySelector("link[rel~='icon']");
        if (!link) {
            link = document.createElement('link');
            link.rel = 'icon';
            document.head.appendChild(link);
        }
        link.href = `logos/${config.favicon}`;
        link.type = 'image/svg+xml';
    }

    renderServices(config.services || []);
    reconcileWidgets(config); // keeps existing widget cards; no flash or layout shift on reload
};

export const fetchConfig = async () => {
    try {
        const response = await fetch('/api/config', { cache: 'no-store' });
        if (!response.ok) throw new Error(`Network error (${response.status})`);
        const data = await response.json();
        setState({ config: data, configErrors: data.config_errors || [] });
        setKnownConfigRev(data.config_rev);
        if (data.show_weather) fetchWeather();
        renderDashboard(data);
    } catch (error) {
        console.error('fetchConfig error:', error);
        if (!state.config) setState({ config: false });
        showErrorToast('Could not fetch configuration from the server.');
    }
};

// ---------- connection status ----------

let lastEventAt = null;
let liveFadeTimer = 0;

const timeOf = (d) => d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });

const setConnection = (status) => {
    setState({ connection: status });
    document.body.classList.toggle('stream-offline', status !== 'live');
    if (!connectionPill) return;
    connectionPill.dataset.state = status;
    const text = connectionPill.querySelector('.connection-text');
    clearTimeout(liveFadeTimer);
    connectionPill.classList.remove('faded');
    if (status === 'live') {
        text.textContent = 'Live';
        liveFadeTimer = setTimeout(() => connectionPill.classList.add('faded'), 3000);
    } else if (status === 'reconnecting') {
        text.textContent = 'Reconnecting…';
    } else if (status === 'offline') {
        text.textContent = lastEventAt ? `Offline · last update ${timeOf(lastEventAt)}` : 'Offline';
    } else {
        text.textContent = 'Connecting…';
    }
    connectionPill.setAttribute('aria-label', `Live updates: ${text.textContent}`);
};

const touch = () => { lastEventAt = new Date(); };

const sseHandlers = {
    onConnection: setConnection,
    onInit: (data, configChanged) => {
        touch();
        state.widgetsData = { ...(data.widgets || {}) };
        if (configChanged) {
            fetchConfig(); // the server restarted with a different config while we were away
        } else {
            renderWidgets(state.widgetsData);
        }
        if (data.services) updateStatusIndicators(data.services);
    },
    onServices: (services) => {
        touch();
        updateStatusIndicators(services);
    },
    onWidget: (id, result) => {
        touch();
        updateWidget(id, result);
    },
    onConfigReload: () => {
        touch();
        fetchConfig();
    },
    onConfigError: (errors) => {
        touch();
        const prefix = errors.length ? ['config.yaml was not applied:'] : [];
        setState({ configErrors: [...prefix, ...errors] });
        renderAnnouncements();
    },
};

// ---------- bootstrap ----------

document.addEventListener('DOMContentLoaded', () => {
    initTheme();
    initClock();
    initSearch();
    initTooltips();
    initMobileMenu();
    initCardTilt(document.getElementById('services-container'));

    updateGroupToggleButton();
    updateLayoutToggleButton();

    groupToggle?.addEventListener('click', () => {
        const nextGroup = state.groupBy === 'category' ? 'none' : 'category';
        storeSet('simpledash-groupby', nextGroup);
        setState({ groupBy: nextGroup });
        updateGroupToggleButton();
        if (state.config) renderServices(state.config.services || []);
    });

    layoutToggle?.addEventListener('click', () => {
        const nextLayout = state.layout === 'grid' ? 'list' : 'grid';
        storeSet('simpledash-layout', nextLayout);
        setState({ layout: nextLayout });
        updateLayoutToggleButton();
        if (state.config) renderServices(state.config.services || []);
    });

    let isDesktop = window.innerWidth >= 1200;
    let resizeTimeout;
    window.addEventListener('resize', () => {
        clearTimeout(resizeTimeout);
        resizeTimeout = setTimeout(() => {
            const nowDesktop = window.innerWidth >= 1200;
            if (nowDesktop !== isDesktop) {
                isDesktop = nowDesktop;
                if (state.layout === 'list' && state.config) renderServices(state.config.services || []);
            } else {
                checkUrlVisibility();
            }
        }, 50);
    });

    fetchConfig().then(() => initSSE(sseHandlers));
});
