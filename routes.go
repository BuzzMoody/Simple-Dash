package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// contentSecurityPolicy: every image is served from /logos or inlined, so img-src no longer allows any host.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; " +
	"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; " +
	"img-src 'self' data:; connect-src 'self' https://api.open-meteo.com https://get.geojs.io; frame-ancestors 'none';"

func (a *App) Router() http.Handler {
	logosDir := filepath.Join(filepath.Dir(a.configPath), "logos")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/config", a.handleConfig)
	mux.HandleFunc("GET /api/status/stream", a.handleStream)
	mux.HandleFunc("GET /api/releases", a.handleReleases)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) { a.handleFavicon(w, r, logosDir) })
	mux.Handle("GET /logos/", http.StripPrefix("/logos/", http.FileServer(noDirFS{http.Dir(logosDir)})))
	mux.HandleFunc("GET /", a.handleStatic)
	return mux
}

type configResponse struct {
	*Config
	Rev          string   `json:"config_rev"`
	ConfigErrors []string `json:"config_errors,omitempty"`
}

func (a *App) handleConfig(w http.ResponseWriter, r *http.Request) {
	rt := a.rt.Load()
	w.Header().Set("Cache-Control", "no-store")
	writeBody(w, r, "application/json", mustJSON(configResponse{Config: rt.Config, Rev: rt.Rev, ConfigErrors: a.configErrors()}))
}

func (a *App) handleReleases(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=3600")
	body := []byte("[]")
	if data := a.releases.Load(); data != nil {
		body = *data
	}
	writeBody(w, r, "application/json", body)
}

func (a *App) handleFavicon(w http.ResponseWriter, r *http.Request, logosDir string) {
	cfg := a.rt.Load().Config
	if cfg.Favicon == "" {
		http.NotFound(w, r)
		return
	}
	base := filepath.Clean(logosDir)
	p := filepath.Clean(filepath.Join(base, cfg.Favicon))
	if !strings.HasPrefix(p, base+string(filepath.Separator)) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, p)
}

// handleStatic serves the embedded frontend. "no-cache" means "revalidate", and the content-hash ETag turns every
// unchanged file into a tiny 304, so repeat loads are cheap but always current.
func (a *App) handleStatic(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/" || p == "/index.html" {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		a.assets.index.serve(w, r, "no-cache")
		return
	}
	as, ok := a.assets.files[p]
	if !ok {
		http.NotFound(w, r)
		return
	}
	as.serve(w, r, "no-cache")
}

// noDirFS hides directory listings under /logos/.
type noDirFS struct{ fs http.FileSystem }

func (n noDirFS) Open(name string) (http.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	stat, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if stat.IsDir() {
		f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}
