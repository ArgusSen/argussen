package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAIDevice(t *testing.T) {
	asked := 0
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Write([]byte(`{"gpu":true,"name":"chip","note":""}`))
	}))
	defer ai.Close()
	aiDeviceAt = time.Time{}
	for range 3 {
		if got := string(aiDevice(ai.URL)); got != `{"gpu":true,"name":"chip","note":""}` {
			t.Fatal(got)
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times in 5 s", asked)
	}
	if aiDevice("http://192.168.1.5:32168") != nil || aiDevice("") != nil {
		t.Error("another AI server was asked")
	}
}

func TestChooseAI(t *testing.T) {
	defer aiNow.Store(nil)
	s := newTestServer(t)
	for _, id := range []string{"a", "b"} {
		if err := cams.Save(&Camera{ID: id, Name: id, Host: "192.168.1.2", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	addUser(t, s, "boss", hashPassword("password-1"), true, "*")
	addUser(t, s, "guest", hashPassword("password-1"), false, "*")
	put := func(user, body string) int {
		tok, _, _ := s.auth.Login("192.168.1.9", user, "password-1", "t")
		r := httptest.NewRequest("PUT", "/api/admin/ai", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		return w.Code
	}
	check := func(what, ai, run string) {
		t.Helper()
		b, _ := os.ReadFile(filepath.Join(s.cfg.Data, "ai-run"))
		if s.cfg.AI() != ai || strings.TrimSpace(string(b)) != run {
			t.Errorf("%s: %q and %q, want %q and %q", what, s.cfg.AI(), b, ai, run)
		}
	}
	st := s.ev.settings
	st.applyAI()
	check("nothing chosen", "", "off")
	s.cfg.AIMode, s.cfg.AIURL = "external", "http://10.0.0.2:32168" // from the app's options before 1.3.0
	st.applyAI()
	check("from the configuration", "http://10.0.0.2:32168", "off")
	if c := put("guest", `{"mode":"none"}`); c != 403 {
		t.Errorf("not an administrator: %d", c)
	}
	for _, bad := range []string{`{"mode":"x"}`, `{"mode":"external","url":"10.0.0.2"}`, `{"mode":"external","url":"file:///etc/passwd"}`, `{"mode":"external","url":""}`} {
		if c := put("boss", bad); c != 400 {
			t.Errorf("%s: %d", bad, c)
		}
	}
	put("boss", `{"mode":"none"}`)
	check("none", "", "off")
	// without AI, motion makes the events – also for a camera with other objects, which are kept
	set := func(id string, objects ...string) {
		cs := st.Get(id)
		cs.Objects = objects
		if err := st.Set(id, cs); err != nil {
			t.Fatal(err)
		}
	}
	set("a", "motion")
	set("b", "person")
	if o := st.Get("b").Objects; !slices.Equal(o, []string{"motion"}) {
		t.Errorf("without AI: %v", o)
	}
	put("boss", `{"mode":"builtin"}`)
	check("built-in", builtinURL, "processor")
	if a, b := st.Get("a").Objects, st.Get("b").Objects; !slices.Equal(a, st.aiObjects()) || !slices.Equal(b, []string{"person"}) {
		t.Errorf("objects with the AI: %v and %v", a, b)
	}
	put("boss", `{"gpu":true}`)
	check("graphics chip", builtinURL, "graphics")
	set("a", "motion") // chosen while there is an AI: stays
	put("boss", `{"mode":"external","url":" https://ai.example/ "}`)
	check("own server", "https://ai.example", "off")
	if o := st.Get("a").Objects; !slices.Equal(o, []string{"motion"}) {
		t.Errorf("a choice was changed: %v", o)
	}

	root := t.TempDir()
	dev := filepath.Join(root, "sys/class/drm/renderD128/device")
	os.MkdirAll(dev, 0o755)
	os.WriteFile(filepath.Join(dev, "vendor"), []byte("0x8086\n"), 0o644)
	if intelChip(root) {
		t.Error("the chip is in the machine, but ArgusSen has no access to it")
	}
	os.MkdirAll(filepath.Join(root, "dev/dri"), 0o755)
	os.WriteFile(filepath.Join(root, "dev/dri/renderD128"), nil, 0o644)
	if runtime.GOARCH == "amd64" && !intelChip(root) {
		t.Error("the chip was not found")
	}
}
