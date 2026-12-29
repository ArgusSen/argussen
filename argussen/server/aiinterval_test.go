package main

import (
	"testing"
	"time"
)

// While an event the AI has confirmed is open, pictures go to the AI every 2 s instead of every second; a motion-only
// event (nothing confirmed yet) keeps the fast pace.
func TestAIIntervalOpenEvent(t *testing.T) {
	s := newTestServer(t)
	s.cfg.Motion.AIInterval, s.cfg.Motion.AIIntervalOpen = 1, 2
	st := &camEvState{}
	if got := s.ev.aiInterval(st); got != time.Second {
		t.Errorf("no event: want 1 s, got %v", got)
	}
	st.open = &Event{Labels: []string{"motion"}}
	if got := s.ev.aiInterval(st); got != time.Second {
		t.Errorf("motion-only event: want 1 s, got %v", got)
	}
	st.open = &Event{Labels: []string{"motion", "person"}}
	if got := s.ev.aiInterval(st); got != 2*time.Second {
		t.Errorf("confirmed event: want 2 s, got %v", got)
	}
	s.cfg.Motion.AIIntervalOpen = 0 // not set in an old argus.json that has its own motion block
	if got := s.ev.aiInterval(st); got != time.Second {
		t.Errorf("without ai_interval_open_seconds: want the normal 1 s, got %v", got)
	}
}

// Settings from before 1.3.0 may have "package" chosen: it is dropped, the rest stays and can be saved again.
func TestStoredPackageIsDropped(t *testing.T) {
	s := newTestServer(t)
	s.cfg.BlueOnyx = "http://10.0.0.2:32168" // without AI, the objects are not shown
	js := `{"sensitivity":5,"min_confidence":50,"objects":["package","person"],"zones":[{"id":"z1","name":"Door","kind":"zone","points":[[0,0],[1,0],[1,1]],"objects":["package"]}]}`
	if _, err := s.ev.db.Exec(`INSERT OR REPLACE INTO cam_settings(cam,json) VALUES('a',?)`, js); err != nil {
		t.Fatal(err)
	}
	st, err := newSettings(s.ev.db, s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	cs := st.Get("a")
	if len(cs.Objects) != 1 || cs.Objects[0] != "person" || len(cs.Zones) != 1 || len(cs.Zones[0].Objects) != 0 {
		t.Errorf("%+v", cs)
	}
	if err := st.Set("a", cs); err != nil {
		t.Error(err)
	}
}
