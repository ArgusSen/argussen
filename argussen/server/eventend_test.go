package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// An event must also end when the camera is cut off, and when the AI answers after the motion has stopped.
func TestEventEnds(t *testing.T) {
	s := newTestServer(t)
	answer := make(chan bool)
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-answer
		json.NewEncoder(w).Encode(map[string]any{"success": true, "predictions": []map[string]any{
			{"label": "person", "confidence": 0.9, "x_min": 1, "y_min": 1, "x_max": 4, "y_max": 7}}})
	}))
	defer ai.Close()
	s.cfg.BlueOnyx = ai.URL
	cam := s.cams["a"].cam
	feed := func(at time.Time, moving bool) {
		s.ev.Feed(cam, &Frame{W: 8, H: 8, YUV: make([]byte, 96), At: at}, moving, nil)
	}
	wait := func() { // for the AI's answer to be handled
		answer <- true
		for range 400 {
			s.ev.mu.Lock()
			busy := s.ev.st["a"].aiBusy
			s.ev.mu.Unlock()
			if !busy {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("the AI did not finish")
	}
	check := func(what string, n int, end time.Time) {
		t.Helper()
		evs, err := s.ev.ListEvents([]string{"a"}, time.Now().Add(48*time.Hour), 10)
		if err != nil || len(evs) != n || !evs[0].End.Equal(time.UnixMilli(end.UnixMilli())) {
			t.Fatalf("%s: want %d events, the newest ended %v: %+v %v", what, n, end, evs, err)
		}
	}
	at := time.Now()
	feed(at, true)
	wait()
	check("ongoing", 1, time.Time{})
	s.ev.Stopped("a")
	check("camera cut off", 1, at)
	// back after 10 s: the same event goes on
	at = at.Add(10 * time.Second)
	feed(at, true)
	wait()
	s.ev.Stopped("a")
	check("back within 30 s", 1, at)
	// an hour later: the AI answers after the motion has stopped
	at = at.Add(time.Hour)
	feed(at, true)
	feed(at.Add(time.Second), false)
	wait()
	check("late answer", 2, at)
	s.ev.Stopped("unknown camera")
}
