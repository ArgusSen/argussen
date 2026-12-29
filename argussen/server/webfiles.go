package main

// The web screens' files, compressed (gzip) for browsers that can – about a quarter of the size at the first load.

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
)

var webTypes = map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".html": "text/html; charset=utf-8"}

func webFiles(dir http.Dir) http.Handler {
	plain := http.FileServer(dir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Accept-Encoding")
		name := path.Clean("/" + r.URL.Path)
		if name == "/" {
			name = "/index.html"
		}
		ctype := webTypes[path.Ext(name)]
		if ctype == "" || r.Method != http.MethodGet || r.Header.Get("Range") != "" || !acceptsGzip(r) ||
			strings.HasSuffix(r.URL.Path, "/index.html") { // (FileServer sends that one to "./")
			plain.ServeHTTP(w, r)
			return
		}
		f, err := dir.Open(name)
		if err != nil {
			plain.ServeHTTP(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() || notChanged(r, st.ModTime()) {
			plain.ServeHTTP(w, r) // 304 without compressing anything
			return
		}
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		if _, err := io.Copy(gz, f); err != nil || gz.Close() != nil {
			plain.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Content-Encoding", "gzip")
		http.ServeContent(w, r, name, st.ModTime(), bytes.NewReader(b.Bytes()))
	})
}

func acceptsGzip(r *http.Request) bool {
	for _, e := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		if n, q, _ := strings.Cut(strings.TrimSpace(e), ";"); n == "gzip" {
			return !strings.HasPrefix(strings.TrimSpace(q), "q=0") || strings.Contains(q, "q=0.")
		}
	}
	return false
}

func notChanged(r *http.Request, mod time.Time) bool {
	t, err := http.ParseTime(r.Header.Get("If-Modified-Since"))
	return err == nil && !mod.Truncate(time.Second).After(t)
}
