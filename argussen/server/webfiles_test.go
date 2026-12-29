package main

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "web")
	os.Mkdir(dir, 0o755)
	js := strings.Repeat("let a = 1;\n", 5000)
	os.WriteFile(filepath.Join(dir, "app.js"), []byte(js), 0o644)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>"), 0o644)
	os.WriteFile(filepath.Join(root, "secret.js"), []byte("secret"), 0o644)
	h := webFiles(http.Dir(dir))
	get := func(p string, hd ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", p, nil)
		for i := 0; i < len(hd); i += 2 {
			r.Header.Set(hd[i], hd[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := get("/app.js", "Accept-Encoding", "gzip, br")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Body.Len() > len(js)/5 {
		t.Fatalf("not compressed: %d %v %d bytes", w.Code, w.Header(), w.Body.Len())
	}
	gz, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(gz); string(b) != js {
		t.Fatal("other content after unpacking")
	}
	if w304 := get("/app.js", "Accept-Encoding", "gzip", "If-Modified-Since", w.Header().Get("Last-Modified")); w304.Code != 304 {
		t.Fatalf("expected 304, got %d", w304.Code)
	}
	for _, enc := range []string{"", "br", "gzip;q=0"} {
		if w := get("/app.js", "Accept-Encoding", enc); w.Header().Get("Content-Encoding") != "" || w.Body.String() != js {
			t.Fatalf("Accept-Encoding %q: not the plain file", enc)
		}
	}
	if w := get("/", "Accept-Encoding", "gzip"); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("start page: %d %v", w.Code, w.Header())
	}
	for _, p := range []string{"/../secret.js", "/%2e%2e/secret.js", "/x/../../secret.js", "/missing.js"} {
		if w := get(p, "Accept-Encoding", "gzip"); w.Code == 200 {
			t.Fatalf("%s was served", p)
		}
	}
}
