package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

//go:embed VERSION
var versionData []byte

//go:embed static
var embeddedFiles embed.FS

var versionStr = func() string {
	if v := strings.TrimSpace(string(versionData)); v != "" {
		return v
	}
	return "dev"
}()

// asset is one embedded file, prepared once at startup: a content-hash ETag and, for text formats, a pre-compressed
// gzip copy, so serving it costs no hashing or compression per request.
type asset struct {
	body, gz     []byte
	etag, gzETag string
	ctype        string
}

type assetSet struct {
	files map[string]*asset // by URL path, e.g. "/js/app.js"
	index *asset
}

func loadAssets() (*assetSet, error) {
	sub, err := fs.Sub(embeddedFiles, "static")
	if err != nil {
		return nil, err
	}
	set := &assetSet{files: map[string]*asset{}}
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		if p == "index.html" {
			b = bytes.ReplaceAll(b, []byte("{{VERSION}}"), []byte(versionStr))
		}
		a := newAsset(p, b)
		set.files["/"+p] = a
		if p == "index.html" {
			set.index = a
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if set.index == nil {
		set.index = newAsset("index.html", []byte("<!DOCTYPE html><html><body>Error loading index.html</body></html>"))
	}
	return set, nil
}

func newAsset(name string, b []byte) *asset {
	sum := sha256.Sum256(b)
	tag := hex.EncodeToString(sum[:8])
	a := &asset{body: b, etag: `"` + tag + `"`, ctype: contentTypeFor(name)}
	if compressible(a.ctype) {
		if gz := gzipBytes(b); len(gz) < len(b) {
			a.gz, a.gzETag = gz, `"`+tag+`-gz"`
		}
	}
	return a
}

func contentTypeFor(name string) string {
	switch path.Ext(name) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}

func compressible(ctype string) bool {
	return strings.HasPrefix(ctype, "text/") || strings.Contains(ctype, "json") || strings.Contains(ctype, "svg") ||
		strings.Contains(ctype, "javascript")
}

// serve answers with 304 when the browser's copy is current; otherwise the gzip or identity body.
func (a *asset) serve(w http.ResponseWriter, r *http.Request, cacheControl string) {
	useGz := a.gz != nil && acceptsGzip(r)
	tag, body := a.etag, a.body
	if useGz {
		tag, body = a.gzETag, a.gz
	}
	h := w.Header()
	h.Set("ETag", tag)
	h.Set("Cache-Control", cacheControl)
	h.Set("Content-Type", a.ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	if a.gz != nil {
		h.Add("Vary", "Accept-Encoding")
	}
	if etagMatches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if useGz {
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		return
	}
	w.Write(body)
}

func etagMatches(ifNoneMatch, tag string) bool {
	if ifNoneMatch == "" {
		return false
	}
	for _, t := range strings.Split(ifNoneMatch, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == tag || t == "*" {
			return true
		}
	}
	return false
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		if _, q, ok := strings.Cut(strings.ReplaceAll(params, " ", ""), "q="); ok {
			f, err := strconv.ParseFloat(q, 64)
			return err == nil && f > 0
		}
		return true
	}
	return false
}

var gzipPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(nil, gzip.BestCompression); return w }}

func gzipBytes(b []byte) []byte {
	var buf bytes.Buffer
	gz := gzipPool.Get().(*gzip.Writer)
	gz.Reset(&buf)
	gz.Write(b)
	gz.Close()
	gzipPool.Put(gz)
	return buf.Bytes()
}

// writeBody writes a dynamic response, compressing it when the client accepts gzip and it is worth it. Compressing
// here (rather than in a middleware wrapping the ResponseWriter) means streaming endpoints can never be affected and
// bodiless responses never get a gzip header.
func writeBody(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Add("Vary", "Accept-Encoding")
	if len(body) >= 1024 && acceptsGzip(r) {
		body = gzipBytes(body)
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		return
	}
	w.Write(body)
}
