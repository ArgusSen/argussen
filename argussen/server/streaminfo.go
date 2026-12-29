package main

// What comes from a camera right now: codec, picture size, measured pictures and bits per second, sound, since when, and how much
// of today is recorded – shown for each camera under Settings → (camera) → Status.
//
//	GET /api/admin/cameras/{id}/streams  → {"main": {…}, "sub": {…}}

import (
	"math"
	"net/http"
	"sync"
	"time"

	"argus/media"
)

const meterWindow = 5 * time.Second

// meter counts one stream's packets. It belongs to one connection: a new one starts again from nothing.
type meter struct {
	mu            sync.Mutex
	since         time.Time // the first packet
	last          time.Time
	hevc          bool
	from          time.Time // the window being counted
	pictures, all int
	fps, kbps     float64 // the last whole window
}

func (m *meter) add(p media.Packet) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if m.since.IsZero() {
		m.since, m.from = now, now
	}
	if d := now.Sub(m.from); d >= meterWindow {
		m.fps, m.kbps = float64(m.pictures)/d.Seconds(), float64(m.all)*8/1000/d.Seconds()
		m.from, m.pictures, m.all = now, 0, 0
	}
	m.last = now
	m.all += len(p.Data)
	if !p.Audio {
		m.pictures++
		m.hevc = p.HEVC
	}
}

type streamInfo struct {
	Online   bool      `json:"online"`
	Via      string    `json:"via"`
	Codec    string    `json:"codec"`
	Width    int       `json:"width"`
	Height   int       `json:"height"`
	FPS      float64   `json:"fps"`  // measured; 0 = not yet
	Kbps     float64   `json:"kbps"` // measured, with sound
	Sound    string    `json:"sound"`
	Since    time.Time `json:"since"`
	Recorded int       `json:"recorded_s"` // seconds of today (from midnight here)
}

func (r *CamRunner) streamInfo(stream string) streamInfo {
	r.mu.Lock()
	m, sound := r.meters[stream], "off"
	if r.cam.Audio {
		sound = r.audioLog[stream] // "" = the camera sends none
	}
	r.mu.Unlock()
	i := streamInfo{Via: r.proto(stream), Sound: sound}
	if m == nil {
		return i
	}
	m.mu.Lock()
	i.Online = !m.last.IsZero() && time.Since(m.last) < noVideo
	i.Since, i.FPS, i.Kbps, i.Codec = m.since, math.Round(m.fps*10)/10, math.Round(m.kbps), "H.264"
	if m.hevc {
		i.Codec = "H.265"
	}
	m.mu.Unlock()
	if !i.Online {
		return streamInfo{Via: i.Via, Sound: sound}
	}
	if key, ok := liveFor(r.cam.ID, stream).newestKey(); ok {
		i.Width, i.Height, _ = pictures.size(key)
	}
	return i
}

func (l *liveStream) newestKey() (media.Packet, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.gop) == 0 {
		return media.Packet{}, false
	}
	return l.gop[0], true
}

// recordedToday: how many seconds of today there are recordings of. The folder is read at most once a minute per stream.
func (s *Server) recordedToday(cam, stream string) int {
	recordedMu.Lock()
	defer recordedMu.Unlock()
	k := cam + "/" + stream
	if c, ok := recordedCache[k]; ok && time.Since(c.at) < time.Minute {
		return c.seconds
	}
	n := time.Now().In(localTZ)
	segs, sum := s.segments(cam, stream, time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, localTZ), n), 0.0
	for i := range segs {
		sum += segDur(segs, i)
	}
	recordedCache[k] = recorded{time.Now(), int(sum)}
	return int(sum)
}

type recorded struct {
	at      time.Time
	seconds int
}

var (
	recordedMu    sync.Mutex
	recordedCache = map[string]recorded{}
)

func (s *Server) camStreams(w http.ResponseWriter, r *http.Request) {
	rn := s.runner(r.PathValue("id"))
	if rn == nil {
		jsonErr(w, http.StatusNotFound, "the camera is not running")
		return
	}
	out := map[string]streamInfo{}
	for _, st := range []string{"main", "sub"} {
		i := rn.streamInfo(st)
		i.Recorded = s.recordedToday(rn.cam.ID, st)
		out[st] = i
	}
	writeJSON(w, out)
}
