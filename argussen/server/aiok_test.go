package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// /api/status says when the AI does not answer – and that it is well again after the next answer.
func TestStatusShowsAIFault(t *testing.T) {
	s := newTestServer(t)
	up := false
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			http.Error(w, "no", 500)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "predictions": []any{}})
	}))
	defer ai.Close()
	s.cfg.BlueOnyx = ai.URL
	s.ev.Feed(s.cams["a"].cam, &Frame{W: 8, H: 8, YUV: make([]byte, 96), At: time.Now()}, false, nil) // makes the camera's state
	for _, want := range []bool{false, true} {
		up = want
		s.ev.analyze(s.cams["a"].cam, &Frame{W: 8, H: 8, YUV: make([]byte, 96), At: time.Now()})
		if got := s.sysStats()["ai_ok"]; got != want {
			t.Errorf("ai_ok = %v, want %v", got, want)
		}
	}
}
