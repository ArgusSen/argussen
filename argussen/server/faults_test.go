package main

import (
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDamagedDatabase(t *testing.T) {
	p := filepath.Join(t.TempDir(), "argus.db")
	db, err := openCheckedDB(p)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 500 {
		db.Exec(`INSERT INTO events(cam,start,labels) VALUES('door',?,?)`, i, strings.Repeat("x", 100))
	}
	if err := copyDB(p); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p + ".backup"); fi.Mode().Perm() != 0o600 {
		t.Errorf("the copy's rights: %v", fi.Mode())
	}
	db.Close()
	good, _ := os.ReadFile(p + ".backup")
	bad := append([]byte(nil), good...)
	for i := 4096; i < len(bad)-4096; i++ {
		bad[i] ^= 0x5a
	}
	count := func(what string) {
		t.Helper()
		db, err := openCheckedDB(p)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		defer db.Close()
		var n int
		if db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&n); n != 500 {
			t.Errorf("%s: %d events, want 500", what, n)
		}
	}
	for what, b := range map[string][]byte{"middle": bad, "start": append(make([]byte, 100), good[100:]...), "cut": good[:len(good)/2], "empty": {}} {
		os.WriteFile(p, b, 0o600)
		count(what)
	}
	// the power went in the middle of the exchange
	os.Rename(p, p+".new")
	count("exchange")

	// a damaged database is never copied over the good copy, and the running one can still be copied
	os.WriteFile(p, bad, 0o600)
	if err := copyDB(p); !damaged(err) {
		t.Errorf("copy of a damaged database: %v", err)
	}
	if b, _ := os.ReadFile(p + ".backup"); string(b) != string(good) {
		t.Error("the good copy was changed")
	}
	// no copy, or a damaged one: nothing is thrown away
	for _, c := range [][]byte{nil, bad} {
		os.Remove(p + ".backup")
		if c != nil {
			os.WriteFile(p+".backup", c, 0o600)
		}
		if _, err := openCheckedDB(p); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Errorf("without a good copy: %v", err)
		}
		if b, _ := os.ReadFile(p); string(b) != string(bad) {
			t.Error("the damaged file was changed")
		}
	}
	// a disk that is full or does not answer is not a damaged database
	if damaged(errors.New("disk I/O error")) || damaged(syscall.ENOSPC) {
		t.Error("another fault counts as damage")
	}
}

func TestGuarded(t *testing.T) {
	if err := guarded("test", func() error { var m map[string]int; m["x"] = 1; return nil }); err == nil {
		t.Error("a panic must become an error")
	}
	if err := guarded("test", func() error { return nil }); err != nil {
		t.Error(err)
	}
}

func TestWatchSelf(t *testing.T) {
	s := newTestServer(t)
	web := httptest.NewServer(s.routes())
	defer web.Close()
	s.cfg.Listen = strings.TrimPrefix(web.URL, "http://")
	if !s.answers() {
		t.Fatal("a healthy server does not answer")
	}
	s.ev.mu.Lock()
	if withTimeout("self-test", 200*time.Millisecond, s.answers) {
		t.Error("a lock that is never given back was not noticed")
	}
	s.ev.mu.Unlock()
}

// The drive hangs just as an event's picture is written: the events go on, and nobody looks for files there any more.
func TestEventPictureOnAHangingDrive(t *testing.T) {
	s := newTestServer(t)
	store.local = t.TempDir()
	defer func() { store.local = "" }()
	now := time.Now()
	dir := filepath.Join(store.main, "events", now.UTC().Format("20060102"))
	os.MkdirAll(dir, 0o755)
	pipe := filepath.Join(dir, "a-1.jpg")
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan bool)
	go func() {
		for range 3 { // the first waits 3 s, the others not at all
			s.ev.mu.Lock()
			s.ev.save(&Event{Cam: "a", Start: now}, []byte("jpg"), true)
			s.ev.mu.Unlock()
		}
		done <- true
	}()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("the events hang with the drive")
	}
	time.Sleep(2500 * time.Millisecond)
	if r := store.Roots(); len(r) != 1 || r[0] != store.local {
		t.Errorf("the hanging drive is still searched: %v", r)
	}
	f, _ := os.Open(pipe) // the drive answers again
	defer f.Close()
	for i := 0; hung(store.main) && i < 50; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if len(store.Roots()) != 2 {
		t.Error("the drive answers again but is not searched")
	}
}

func TestClip(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	s := newTestServer(t)
	addUser(t, s, "boss", hashPassword("password-1"), true, "*")
	tok, _, err := s.auth.Login("192.168.1.9", "boss", "password-1", "t")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Minute)
	for i := range 2 {
		at := start.Add(time.Duration(i) * time.Minute)
		p := filepath.Join(store.main, "rec", "a", "main", at.Format("20060102"), at.Format("150405")+".ts")
		os.MkdirAll(filepath.Dir(p), 0o700)
		if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=s=64x64:r=5:d=60", "-f", "lavfi", "-i", "sine=d=60", "-c:v", "libx264", "-g", "5", "-c:a", "aac", p).CombinedOutput(); err != nil {
			t.Skipf("no test video: %v %s", err, b)
		}
		os.Chmod(p, 0o600) // a NAS may let nobody else read it
	}
	for name, b := range map[string][]byte{"30": nil, "45": make([]byte, 5000)} { // left by a power cut
		at := start.Format("1504") + name + ".ts"
		os.WriteFile(filepath.Join(store.main, "rec", "a", "main", start.Format("20060102"), at), b, 0o644)
	}
	s.ev.db.Exec(`INSERT INTO events(cam,start,end,labels) VALUES('a',?,?,'person')`, start.Add(50*time.Second).UnixMilli(), start.Add(70*time.Second).UnixMilli())
	r := httptest.NewRequest("GET", "/api/events/1/clip.mp4", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Range", "bytes=0-99")
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, r)
	if w.Code != 206 || w.Body.Len() != 100 {
		t.Fatalf("part of a clip: %d %d bytes", w.Code, w.Body.Len())
	}
	r.Header.Del("Range")
	w = httptest.NewRecorder()
	s.routes().ServeHTTP(w, r)
	out := filepath.Join(t.TempDir(), "c.mp4")
	os.WriteFile(out, w.Body.Bytes(), 0o644)
	b, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name:format=duration", "-of", "csv", out).CombinedOutput()
	if w.Code != 200 || !strings.Contains(string(b), "h264") || !strings.Contains(string(b), "aac") || w.Header().Get("Content-Type") != "video/mp4" {
		t.Errorf("clip: %d %s", w.Code, b)
	}
	t.Logf("%s", b)
}

func TestRemoveEmpty(t *testing.T) {
	s := newTestServer(t)
	old := emptyAge
	emptyAge = 50 * time.Millisecond
	defer func() { emptyAge = old }()
	dir := filepath.Join(store.main, "rec", "a", "main", "20260101")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "100000.ts"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "100100.ts"), []byte("video"), 0o644)
	os.WriteFile(filepath.Join(dir, "note.txt"), nil, 0o644)
	future := time.Now().UTC().Add(time.Hour) // stands for the file being written
	now := filepath.Join(store.main, "rec", "a", "main", future.Format("20060102"), future.Format("150405")+".ts")
	os.MkdirAll(filepath.Dir(now), 0o755)
	os.WriteFile(now, nil, 0o644)
	s.removeEmpty()
	for p, want := range map[string]bool{filepath.Join(dir, "100000.ts"): false, filepath.Join(dir, "100100.ts"): true, filepath.Join(dir, "note.txt"): true, now: true} {
		if fileExists(p) != want {
			t.Errorf("%s exists: %v, want %v", p, !want, want)
		}
	}
}
