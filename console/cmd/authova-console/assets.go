package main

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

func (b *bff) serveAssets(w http.ResponseWriter, r *http.Request) {

	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	if b.staticFS == nil {
		problem(w, 503, "static_unavailable")
		return
	}
	file := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if file == "" {
		file = "index.html"
	}
	info, e := fs.Stat(b.staticFS, file)
	if e != nil {
		// Only a missing extensionless SPA route may use the entry page.
		// Assets and filesystem failures must never become HTML success.
		if !errors.Is(e, fs.ErrNotExist) {
			problem(w, 503, "static_unavailable")
			return
		}
		if strings.HasPrefix(file, "assets/") || file == "assets" || path.Ext(file) != "" {
			problem(w, 404, "static_not_found")
			return
		}
		file = "index.html"
	} else if info.IsDir() {
		problem(w, 404, "static_not_found")
		return
	}
	asset, e := b.staticFS.Open(file)
	if e != nil {
		problem(w, 503, "static_unavailable")
		return
	}
	defer asset.Close()
	info, e = asset.Stat()
	seeker, ok := asset.(io.ReadSeeker)
	if e != nil || !ok {
		problem(w, 503, "static_unavailable")
		return
	}
	http.ServeContent(w, r, file, info.ModTime(), seeker)
	return
}
