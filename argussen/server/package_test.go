package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func packageServer(t *testing.T, preds []map[string]any, calls *atomic.Int32) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			calls.Add(1)
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "predictions": preds})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func pred(label string, conf float64, x1, y1, x2, y2 int) map[string]any {
	return map[string]any{"label": label, "confidence": conf, "x_min": x1, "y_min": y1, "x_max": x2, "y_max": y2}
}

// The package model: hits under the limit and hits covering most of the picture (the infrared pictures from above
// that the model called "package" with up to 98 %) are dropped; other labels are ignored.
func TestPackageBoxes(t *testing.T) {
	srv := packageServer(t, []map[string]any{
		pred("package", 0.93, 100, 300, 180, 380), // a real package (small)
		pred("package", 0.60, 10, 10, 40, 40),     // under 75 %
		pred("package", 0.98, 0, 0, 640, 470),     // the whole picture
		pred("empty", 0.99, 0, 0, 10, 10),         // the model's unused second class
	}, nil)
	got, err := packageBoxes(srv.URL, []byte("jpg"), 640, 480, 0.75)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Label != "package" || got[0].Conf != 0.93 {
		t.Fatalf("want only the small package at 93 %%, got %+v", got)
	}
	// exactly 40 % of the picture is still kept, a little more is not
	srv2 := packageServer(t, []map[string]any{pred("package", 0.9, 0, 0, 320, 384), pred("package", 0.9, 0, 0, 330, 384)}, nil)
	got, _ = packageBoxes(srv2.URL, []byte("jpg"), 640, 480, 0.75)
	if len(got) != 1 || got[0].X2 != 320 {
		t.Fatalf("the 40 %% limit: got %+v", got)
	}
}

// "package" can only be chosen with a package model, is never on by default, and a stored choice stays valid.
func TestPackageObject(t *testing.T) {
	s := newTestServer(t)
	st := s.ev.settings
	s.cfg.BlueOnyx = "http://127.0.0.1:1"
	if contains(st.allObjects(), "package") {
		t.Error("without a package model, package must not be offered")
	}
	s.cfg.AIPackage = "http://127.0.0.1:2"
	if !contains(st.allObjects(), "package") {
		t.Error("with a package model, package must be offered")
	}
	if contains(st.Get("a").Objects, "package") {
		t.Error("package must not be on by default")
	}
	cs := st.Get("a")
	cs.Objects = append(cs.Objects, "package")
	if err := st.Set("a", cs); err != nil {
		t.Fatal(err)
	}
	s.cfg.AIPackage = ""
	cs = st.Get("a")
	if err := st.Set("a", cs); err != nil {
		t.Errorf("a stored package choice must stay valid when the package model is removed: %v", err)
	}
}

// A camera with only "package" chosen: motion sends the picture to the package model (not to the main AI), a hit
// opens a package event, and the same package lying still does not make a new event after the old one has closed.
func TestPackageEvent(t *testing.T) {
	s := newTestServer(t)
	var mainCalls, pkgCalls atomic.Int32
	mainAI := packageServer(t, []map[string]any{pred("person", 0.9, 1, 1, 4, 7)}, &mainCalls)
	pkgAI := packageServer(t, []map[string]any{pred("package", 0.9, 1, 5, 3, 7)}, &pkgCalls)
	s.cfg.BlueOnyx, s.cfg.AIPackage, s.cfg.PackageMinConf = mainAI.URL, pkgAI.URL, 0.75
	s.cfg.Motion.AIInterval = 1
	cam := s.cams["a"].cam
	cs := s.ev.settings.Get("a")
	cs.Objects = []string{"package"}
	if err := s.ev.settings.Set("a", cs); err != nil {
		t.Fatal(err)
	}
	var got []Event
	s.ev.OnEvent = func(e Event) { got = append(got, e) }
	frame := func(at time.Time) *Frame { return &Frame{W: 8, H: 8, YUV: make([]byte, 96), At: at} }
	wait := func() {
		for i := 0; i < 200; i++ {
			s.ev.mu.Lock()
			busy := s.ev.st["a"] != nil && s.ev.st["a"].aiBusy
			s.ev.mu.Unlock()
			if !busy {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("the AI did not finish")
	}
	now := time.Now()
	s.ev.Feed(cam, frame(now), true, nil)
	wait()
	if mainCalls.Load() != 0 || pkgCalls.Load() != 1 {
		t.Fatalf("only the package model must be asked: main %d, package %d", mainCalls.Load(), pkgCalls.Load())
	}
	if len(got) != 0 {
		t.Fatalf("one sighting is not enough – the package must be seen lying still: %+v", got)
	}
	s.ev.Feed(cam, frame(now.Add(2*time.Second)), true, nil)
	wait()
	if len(got) != 0 {
		t.Fatalf("2 s later is still too early: %+v", got)
	}
	s.ev.Feed(cam, frame(now.Add(4*time.Second)), true, nil)
	wait()
	if len(got) == 0 || len(got[len(got)-1].Labels) != 1 || got[len(got)-1].Labels[0] != "package" {
		t.Fatalf("want a package event after it lay still for 4 s, got %+v", got)
	}
	// the motion stops (event closes); 20 min later someone passes – the package still lies there
	s.ev.Feed(cam, frame(now.Add(5*time.Second)), false, nil)
	n := len(got)
	later := now.Add(20 * time.Minute)
	s.ev.Feed(cam, frame(later), true, nil)
	wait()
	s.ev.Feed(cam, frame(later.Add(time.Second)), true, nil)
	wait()
	s.ev.Feed(cam, frame(later.Add(2*time.Minute)), true, nil)
	wait()
	for _, e := range got[n:] {
		if e.ID != got[n-1].ID {
			t.Fatalf("the package lying still must not make a new event: %+v", got[n:])
		}
	}
}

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

// A box that moves (carried by someone) is never confirmed as a package; one that stays put is, after 3 s.
func TestStillPackages(t *testing.T) {
	st := &camEvState{}
	at := time.Unix(1000, 0)
	box := func(x int) Box { return Box{Label: "package", Conf: 0.6, X1: x, Y1: 100, X2: x + 50, Y2: 150} }
	person := Box{Label: "person", Conf: 0.9, X1: 0, Y1: 0, X2: 10, Y2: 10}
	for i := 0; i < 10; i++ { // carried: 40 px further each second
		got := stillPackages(st, []Box{box(100 + 40*i), person}, at.Add(time.Duration(i)*time.Second))
		if len(got) != 1 || got[0].Label != "person" {
			t.Fatalf("second %d: a moving box must not count (other objects stay): %+v", i, got)
		}
	}
	st = &camEvState{}
	if got := stillPackages(st, []Box{box(300)}, at); len(got) != 0 {
		t.Fatalf("first sighting: %+v", got)
	}
	if got := stillPackages(st, []Box{box(302)}, at.Add(3*time.Second)); len(got) != 1 {
		t.Fatalf("after 3 s in the same place it is a package: %+v", got)
	}
	// seen every 30 s it stays a package (also after more than 2 minutes) …
	for i := 1; i <= 8; i++ {
		if got := stillPackages(st, []Box{box(301)}, at.Add(3*time.Second+time.Duration(i)*30*time.Second)); len(got) != 1 {
			t.Fatalf("a package seen now and then must stay confirmed (%d): %+v", i, got)
		}
	}
	// … but not seen for more than 2 minutes, it is forgotten and starts again
	if got := stillPackages(st, []Box{box(302)}, at.Add(10*time.Minute)); len(got) != 0 {
		t.Fatalf("an old sighting must be forgotten: %+v", got)
	}
}
