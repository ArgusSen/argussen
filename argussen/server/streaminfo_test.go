package main

import (
	"testing"
	"time"

	"argus/media"
)

func TestMeter(t *testing.T) {
	m := &meter{}
	for range 75 { // 15 pictures a second for 5 s, with sound
		m.add(media.Packet{Data: make([]byte, 10000), HEVC: true})
		m.add(media.Packet{Data: make([]byte, 100), Audio: true})
	}
	m.mu.Lock()
	m.from = time.Now().Add(-meterWindow)
	m.mu.Unlock()
	m.add(media.Packet{Data: []byte{1}})
	if m.fps < 14.9 || m.fps > 15.1 || m.kbps < 1200 || m.kbps > 1220 {
		t.Errorf("%.1f pictures and %.0f kbit a second, want 15 and 1212", m.fps, m.kbps)
	}
	if m.pictures != 1 || m.hevc {
		t.Errorf("the new window: %d pictures, H.265 %v", m.pictures, m.hevc)
	}
}

func TestStreamInfoOffline(t *testing.T) {
	s := newTestServer(t)
	r := s.cams["a"]
	r.initProtos()
	if i := r.streamInfo("main"); i.Online || i.Sound != "off" || i.Via == "" {
		t.Errorf("never connected: %+v", i)
	}
	old := time.Now().Add(-time.Minute)
	r.meters = map[string]*meter{"main": {since: old, last: old, fps: 15}}
	if i := r.streamInfo("main"); i.Online || i.FPS != 0 || !i.Since.IsZero() {
		t.Errorf("silent for a minute: %+v", i)
	}
}
