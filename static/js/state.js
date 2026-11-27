// Shared UI state for Simple Dash: a plain module object. Renderers read it directly and are called explicitly; there
// is no subscription mechanism (the old one was never used).

const getStorageItem = (key, fallback) => {
    try {
        return localStorage.getItem(key) || fallback;
    } catch {
        return fallback; // storage blocked (private mode, sandboxed preview)
    }
};

export const state = {
    config: null,
    theme: getStorageItem('simpledash-theme', 'dark'),
    groupBy: getStorageItem('simpledash-groupby', 'category'), // 'category' | 'none'
    layout: getStorageItem('simpledash-layout', 'grid'),       // 'grid' | 'list'
    searchQuery: '',
    serviceStatus: {},
    previousServiceStatus: null,
    widgetsData: {},       // last result per widget id, so a config reload re-renders without waiting for a poll
    configErrors: [],      // problems reported by the server (shown as announcements)
    connection: 'connecting',
};

export const setState = (updates) => Object.assign(state, updates);
