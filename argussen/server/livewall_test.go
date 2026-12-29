package main

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Two cameras in one response; the second comes later, and starts again after having been away.
func TestLiveWall(t *testing.T) {
	buildDecoder(t)
	s := newTestServer(t)
	for _, id := range []string{"a", "b"} {
		if err := cams.Save(&Camera{ID: id, Name: id, Host: "192.168.1.2", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	addUser(t, s, "boss", hashPassword("password-1"), true, "*")
	addUser(t, s, "guest", hashPassword("password-1"), false, "a")
	web := httptest.NewServer(s.routes())
	defer func() { web.CloseClientConnections(); web.Close() }()
	ask := func(user, list string) *http.Response {
		tok, _, err := s.auth.Login("192.168.1.9", user, "password-1", "t")
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
		t.Cleanup(stop)
		r, _ := http.NewRequestWithContext(ctx, "GET", web.URL+"/api/livewall?cams="+list, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	if c := ask("guest", "a,b").StatusCode; c != 404 {
		t.Errorf("a camera the user may not see: %d", c)
	}
	if c := ask("boss", "a,nothing").StatusCode; c != 404 {
		t.Errorf("an unknown camera: %d", c)
	}

	video := testVideo(t, "3")
	a, b := liveFor("a", "sub"), liveFor("b", "sub")
	defer a.reset()
	defer b.reset()
	for _, p := range video[:len(video)/2] {
		a.add(p)
	}
	body := ask("boss", "a,b").Body
	next := func() (cam, kind int, data []byte) {
		t.Helper()
		h := make([]byte, 6)
		if _, err := io.ReadFull(body, h); err != nil {
			t.Fatal(err)
		}
		data = make([]byte, binary.BigEndian.Uint32(h[2:]))
		if _, err := io.ReadFull(body, data); err != nil {
			t.Fatal(err)
		}
		return int(h[0]), int(h[1]), data
	}
	start := func(want int) {
		t.Helper()
		cam, kind, data := next()
		codec, mp4, _ := strings.Cut(string(data), "\n")
		if cam != want || kind != 0 || !strings.HasPrefix(codec, "avc1.") || len(mp4) < 8 || mp4[4:8] != "ftyp" {
			t.Fatalf("camera %d, kind %d, codec %q: want the start of camera %d", cam, kind, codec, want)
		}
	}
	start(0)
	for _, p := range video[len(video)/2:] {
		a.add(p)
	}
	if cam, kind, data := next(); cam != 0 || kind != 1 || string(data[4:8]) != "moof" {
		t.Fatalf("camera %d, kind %d", cam, kind)
	}
	// read on until camera b appears
	for _, p := range video[:len(video)/2] {
		b.add(p)
	}
	for {
		if cam, kind, _ := next(); cam == 1 && kind == 0 {
			break
		}
	}
	b.reset() // it was cut off …
	for _, p := range video[:len(video)/2] {
		b.add(p)
	}
	start(1) // … and is back
}
