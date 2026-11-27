package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// releasesTimeout applies to a client of its own: the probe client's 3s would cut GitHub calls short.
const releasesTimeout = 10 * time.Second

func (a *App) refreshReleases(ctx context.Context) {
	// On the first run, a fresh enough disk cache saves a GitHub call (and its rate limit) on every restart.
	if a.releases.Load() == nil {
		if info, err := os.Stat(a.releasesCache); err == nil && time.Since(info.ModTime()) < time.Hour {
			if body, err := os.ReadFile(a.releasesCache); err == nil {
				a.releases.Store(&body)
				return
			}
		}
	}

	hdr := http.Header{"Accept": {"application/vnd.github+json"}}
	if rt := a.rt.Load(); rt != nil && rt.Config.GithubToken != "" {
		hdr.Set("Authorization", "Bearer "+rt.Config.GithubToken)
	}
	ctx, cancel := context.WithTimeout(ctx, releasesTimeout)
	defer cancel()
	body, err := fetchBody(ctx, a.releasesClient, a.releasesURL, hdr)
	if err != nil {
		if ctx.Err() == nil {
			a.log.Warn("could not fetch releases", "err", err)
		}
		return
	}
	a.releases.Store(&body)
	if err := os.MkdirAll(filepath.Dir(a.releasesCache), 0o755); err != nil {
		a.log.Debug("releases cache dir", "err", err)
		return
	}
	if err := os.WriteFile(a.releasesCache, body, 0o644); err != nil {
		a.log.Debug("releases cache write", "err", err)
	}
}
