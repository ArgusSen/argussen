package main

import (
	"testing"
	"time"
)

// A press without anything going on: one closed event of its own with the label "doorbell"; the second message of
// the same press (the camera repeats the state) gives no new event; "none" switches the ringing off.
func TestDoorbellPressMakesOneEvent(t *testing.T) {
	s := newTestServer(t)
	var got []Event
	s.ev.OnEvent = func(e Event) { got = append(got, e) }
	rn := s.runner("a")
	rn.onAlarm([]string{"visitor"})
	rn.onAlarm([]string{"visitor"})
	if !rn.State().Ringing {
		t.Fatal("not ringing after a press")
	}
	if len(got) != 1 || len(got[0].Labels) != 1 || got[0].Labels[0] != "doorbell" {
		t.Fatalf("events: %+v", got)
	}
	if got[0].End.IsZero() || got[0].End.Sub(got[0].Start) != bellHold {
		t.Errorf("the event is not closed after %v: %v – %v", bellHold, got[0].Start, got[0].End)
	}
	if evs, _ := s.ev.ListEvents([]string{"a"}, time.Now().Add(time.Hour), 10); len(evs) != 1 {
		t.Errorf("%d events stored", len(evs))
	}
	rn.onAlarm(nil) // "none"
	if rn.State().Ringing {
		t.Error("still ringing after none")
	}
	rn.onAlarm([]string{"md"}) // motion on the camera is not a press
	if rn.State().Ringing || len(got) != 1 {
		t.Error("motion was taken as a press")
	}
	rn.onAlarm([]string{"visitor"}) // a new press: a new event
	if len(got) != 2 {
		t.Errorf("a second press gave %d events in all", len(got))
	}
}

// A press during an event: the label is added to it (no event of its own).
func TestDoorbellPressDuringEvent(t *testing.T) {
	s := newTestServer(t)
	cam := s.runner("a").cam
	open := &Event{Cam: "a", Start: time.Now().Add(-5 * time.Second), Labels: []string{"person"}}
	s.ev.save(open, nil, false)
	s.ev.st["a"] = &camEvState{open: open}
	var got []Event
	s.ev.OnEvent = func(e Event) { got = append(got, e) }
	s.ev.Doorbell(cam, time.Now(), nil)
	s.ev.Doorbell(cam, time.Now(), nil)
	if len(got) != 1 || got[0].ID != open.ID || len(got[0].Labels) != 2 || got[0].Labels[0] != "doorbell" || got[0].Labels[1] != "person" {
		t.Fatalf("events: %+v", got)
	}
	if evs, _ := s.ev.ListEvents([]string{"a"}, time.Now().Add(time.Hour), 10); len(evs) != 1 {
		t.Errorf("%d events stored – want only the open one", len(evs))
	}
}

// What is known about a camera is remembered in the database and forgotten when its address or login changes.
func TestDoorbellRemembered(t *testing.T) {
	s := newTestServer(t)
	c := &Camera{ID: "bell", Host: "192.168.1.9", Kind: "reolink", user: "admin", pass: "x"}
	if isDoorbell(s.ev.settings, c) {
		t.Fatal("a doorbell before it was asked")
	}
	s.ev.settings.SetKV("doorbell:bell", bellKey(c)+"|1")
	bells.Lock()
	delete(bells.m, "bell") // as after a restart
	bells.Unlock()
	if !isDoorbell(s.ev.settings, c) {
		t.Fatal("the stored answer was not used")
	}
	c2 := *c
	c2.pass = "new"
	if isDoorbell(s.ev.settings, &c2) {
		t.Error("still a doorbell after the login changed (it must be asked again)")
	}
	onvif := &Camera{ID: "bell", Host: "192.168.1.9", Kind: "onvif", user: "admin", pass: "x"}
	if isDoorbell(s.ev.settings, onvif) {
		t.Error("an ONVIF camera taken as a Reolink doorbell")
	}
}

// The camera's login only goes to its HTTP API on the local network – never to a camera over the internet (the
// router there would get it).
func TestCameraAPIOnlyOnTheLocalNetwork(t *testing.T) {
	for host, want := range map[string]bool{"192.168.1.20": true, "10.0.0.5": true, "172.20.1.4": true, "127.0.0.1": true, "127.0.0.1:8443": true, "203.0.113.7:443": false,
		"203.0.113.7": false, "198.51.100.7": false, "8.8.8.8": false, "no-such-host.invalid": false} {
		if got := cameraAPIAllowed(host); got != want {
			t.Errorf("%s: %v, want %v", host, got, want)
		}
	}
	far := &Camera{ID: "far", Host: "203.0.113.7", Kind: "reolink", user: "admin", pass: "x"}
	if dnSupported(far) || bellSupported(far) {
		t.Error("a camera over the internet would get its login sent to the HTTP API")
	}
}
