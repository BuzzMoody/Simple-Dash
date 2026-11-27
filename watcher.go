package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	configDebounce     = 150 * time.Millisecond
	configPollFallback = 5 * time.Second
)

// watchConfig reloads config.yaml when it changes. Everything happens on this one goroutine, so reloads are
// serialised and the debounce timer needs no locking. It returns when ctx is cancelled.
func (a *App) watchConfig(ctx context.Context) {
	dir, name := filepath.Dir(a.configPath), filepath.Base(a.configPath)

	w, err := fsnotify.NewWatcher()
	if err == nil {
		if err = w.Add(dir); err != nil {
			w.Close()
		}
	}
	if err != nil {
		a.log.Warn("config watcher unavailable; polling instead", "err", err, "every", configPollFallback)
		a.pollConfig(ctx)
		return
	}
	defer w.Close()

	var debounce <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			// "..data" is the symlink Kubernetes swaps when a ConfigMap changes. Rename/Remove cover editors that
			// save by writing a temp file and renaming it over the original.
			base := filepath.Base(ev.Name)
			if (base == name || base == "..data") && ev.Has(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) {
				debounce = time.After(configDebounce)
			}
		case <-debounce:
			debounce = nil
			a.reloadConfig()
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			a.log.Warn("config watcher error", "err", err)
		}
	}
}

func (a *App) pollConfig(ctx context.Context) {
	t := time.NewTicker(configPollFallback)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.reloadConfig() // cheap: unchanged content is recognised by its hash
		}
	}
}
