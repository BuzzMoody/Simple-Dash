package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

func init() { RegisterWidget("qbittorrent", newQbittorrent) }

// qbittorrentWidget reads speeds from /api/v2/transfer/info and keeps the torrent count with incremental
// /api/v2/sync/maindata updates (rid), so the full torrent list is only downloaded once instead of every poll.
// Credentials are optional (auth.username / auth.password); without them it relies on qBittorrent's
// "bypass authentication for clients on localhost / whitelisted subnets".
type qbittorrentWidget struct {
	client     *http.Client
	base       string
	user, pass string

	mu     sync.Mutex
	sid    string
	rid    int
	hashes map[string]struct{}
}

func newQbittorrent(cfg StandaloneWidgetConfig, d Deps) (Widget, error) {
	if cfg.URL == "" {
		return nil, ErrNoURL
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" {
		return nil, errors.New("url is not a valid absolute URL")
	}
	// Accept the old .../api/v2/sync/maindata URL as well as a bare base URL.
	if i := strings.Index(u.Path, "/api/v2"); i >= 0 {
		u.Path = u.Path[:i]
	}
	u.Path, u.RawQuery = strings.TrimRight(u.Path, "/"), ""
	return &qbittorrentWidget{
		client: d.Client, base: u.String(),
		user: cfg.Auth["username"], pass: cfg.Auth["password"],
		hashes: map[string]struct{}{},
	}, nil
}

type qbitTransferInfo struct {
	DlInfoSpeed int `json:"dl_info_speed"`
	UpInfoSpeed int `json:"up_info_speed"`
}

type qbitMainData struct {
	RID             int                        `json:"rid"`
	FullUpdate      bool                       `json:"full_update"`
	Torrents        map[string]json.RawMessage `json:"torrents"`
	TorrentsRemoved []string                   `json:"torrents_removed"`
}

func (w *qbittorrentWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	info, err := w.getJSONInfo(ctx)
	if err != nil {
		return nil, err
	}
	count, err := w.syncCount(ctx)
	if err != nil {
		return nil, err
	}

	dlMB := float64(info.DlInfoSpeed) / 1024 / 1024
	upMB := float64(info.UpInfoSpeed) / 1024 / 1024
	return []WidgetMetric{
		{Key: "download", Label: "Down", Value: dlMB, Formatted: formatSpeed(info.DlInfoSpeed), Icon: "download"},
		{Key: "upload", Label: "Up", Value: upMB, Formatted: formatSpeed(info.UpInfoSpeed), Icon: "upload"},
		{Key: "torrents", Label: "Torrents", Value: count, Formatted: formatNumber(count), Icon: "file-text"},
	}, nil
}

func (w *qbittorrentWidget) getJSONInfo(ctx context.Context) (qbitTransferInfo, error) {
	body, err := w.get(ctx, "/api/v2/transfer/info")
	if err != nil {
		return qbitTransferInfo{}, err
	}
	return decodeJSON[qbitTransferInfo](body)
}

func (w *qbittorrentWidget) syncCount(ctx context.Context) (int, error) {
	body, err := w.get(ctx, "/api/v2/sync/maindata?rid="+strconv.Itoa(w.rid))
	if err != nil {
		w.rid = 0 // resync from scratch next time
		return 0, err
	}
	md, err := decodeJSON[qbitMainData](body)
	if err != nil {
		w.rid = 0
		return 0, err
	}
	if md.FullUpdate {
		clear(w.hashes)
	}
	for h := range md.Torrents {
		w.hashes[h] = struct{}{}
	}
	for _, h := range md.TorrentsRemoved {
		delete(w.hashes, h)
	}
	w.rid = md.RID
	return len(w.hashes), nil
}

// get performs an authenticated GET, logging in when qBittorrent answers 403 and credentials are configured.
func (w *qbittorrentWidget) get(ctx context.Context, path string) ([]byte, error) {
	body, err := w.getOnce(ctx, path)
	var se *HTTPStatusError
	if errors.As(err, &se) && se.Code == http.StatusForbidden && w.user != "" {
		if err := w.login(ctx); err != nil {
			return nil, err
		}
		body, err = w.getOnce(ctx, path)
	}
	return body, err
}

func (w *qbittorrentWidget) getOnce(ctx context.Context, path string) ([]byte, error) {
	hdr := http.Header{}
	if w.sid != "" {
		hdr.Set("Cookie", "SID="+w.sid)
	}
	return fetchBody(ctx, w.client, w.base+path, hdr)
}

func (w *qbittorrentWidget) login(ctx context.Context) error {
	form := url.Values{"username": {w.user}, "password": {w.pass}}
	req, err := newRequest(ctx, http.MethodPost, w.base+"/api/v2/auth/login", strings.NewReader(form.Encode()),
		http.Header{"Content-Type": {"application/x-www-form-urlencoded"}})
	if err != nil {
		return err
	}
	body, resp, err := do(w.client, req)
	if err != nil {
		return err
	}
	for _, c := range resp.Cookies() {
		if c.Name == "SID" && strings.TrimSpace(string(body)) == "Ok." {
			w.sid = c.Value
			w.rid = 0
			return nil
		}
	}
	return fmt.Errorf("qbittorrent: %w", errAuthFailed)
}

func formatSpeed(bytesPerSec int) string {
	if mb := float64(bytesPerSec) / 1024 / 1024; mb >= 1 {
		return fmt.Sprintf("%.1f MB/s", mb)
	}
	return fmt.Sprintf("%.1f KB/s", float64(bytesPerSec)/1024)
}
