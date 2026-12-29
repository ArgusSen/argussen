package main

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func makeTS(t *testing.T, path string, sound bool) {
	t.Helper()
	args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=64x48:rate=5"}
	if sound {
		args = append(args, "-f", "lavfi", "-i", "sine=sample_rate=16000", "-c:a", "aac")
	}
	args = append(args, "-t", "1", "-c:v", "libx264", "-f", "mpegts", path)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// Minutes with and without sound: the playlist stops at the change (players freeze there otherwise).
func TestSameTracks(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	initStore(&Config{Storage: dir})
	day := filepath.Join(dir, "rec", "c", "sub", "20261218")
	os.MkdirAll(day, 0o755)
	var segs []seg
	for i, sound := range []bool{true, true, false, false, true} {
		name := []string{"a", "b", "c", "d", "e"}[i] + ".ts"
		makeTS(t, filepath.Join(day, name), sound)
		if got := tsAudio(filepath.Join(day, name)); got != map[bool]int{true: 1, false: 0}[sound] {
			t.Errorf("%s: tsAudio %d, sound %v", name, got, sound)
		}
		segs = append(segs, seg{path: "c/sub/20261218/" + name})
	}
	if got := sameTracks(segs); len(got) != 2 {
		t.Errorf("with sound first: %d minutes, want 2 (until the sound stops)", len(got))
	}
	if got := sameTracks(segs[2:]); len(got) != 2 {
		t.Errorf("without sound first: %d minutes, want 2 (until the sound starts)", len(got))
	}
	if got := sameTracks(append([]seg{{path: "c/sub/20261218/missing.ts"}}, segs[2:4]...)); len(got) != 3 {
		t.Errorf("an unreadable minute must not cut the list: %d", len(got))
	}
	if got := tsAudio(filepath.Join(day, "missing.ts")); got != -1 {
		t.Errorf("missing file: %d", got)
	}
}

// The cut playlist: the last minute keeps its real length (up to the next file), and #ARGUS-NEXT tells the app where
// the minutes with the other tracks start.
func TestPlaylistCut(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	s := newTestServer(t)
	s.cams["a"].cam.Audio = true
	addUser(t, s, "anna", hashPassword("good password"), false, "a")
	tok, _, err := s.auth.Login("10.0.0.1", "anna", "good password", "test")
	if err != nil {
		t.Fatal(err)
	}
	day := filepath.Join(s.cfg.Storage, "rec", "a", "sub", "20261218")
	os.MkdirAll(day, 0o755)
	for name, sound := range map[string]bool{"151300": true, "151400": true, "151437": false, "151500": false} {
		makeTS(t, filepath.Join(day, name+".ts"), sound)
	}
	at := func(hms string) int64 {
		v, _ := time.Parse("20060102150405", "20261218"+hms)
		return v.UnixMilli()
	}
	get := func(from string) string {
		r := httptest.NewRequest("GET", "/api/play/a/sub?from="+strconv.FormatInt(at(from), 10)+"&to="+strconv.FormatInt(at("151600"), 10), nil)
		r.RemoteAddr = "10.0.0.1:5000"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", from, w.Code, w.Body)
		}
		return w.Body.String()
	}
	pl := get("151300")
	if !strings.Contains(pl, "#EXTINF:37.000,\n/api/rec/a/sub/20261218/151400.ts") || strings.Contains(pl, "151437.ts") {
		t.Errorf("cut at the sound change with the last minute's real length:\n%s", pl)
	}
	if !strings.Contains(pl, "#ARGUS-NEXT:"+strconv.FormatInt(at("151437"), 10)+"\n#EXT-X-ENDLIST") {
		t.Errorf("no #ARGUS-NEXT for the next minutes:\n%s", pl)
	}
	if pl := get("151437"); strings.Contains(pl, "#ARGUS-NEXT") || !strings.Contains(pl, "151500.ts") {
		t.Errorf("an uncut list has no #ARGUS-NEXT:\n%s", pl)
	}
}
