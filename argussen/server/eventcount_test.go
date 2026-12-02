package main

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// The number of events per day: only the user's cameras, the day's limits, the label and protected filters.
func TestCountEvents(t *testing.T) {
	s := newTestServer(t)
	addUser(t, s, "anna", hashPassword("good password"), false, "a")
	tok, _, err := s.auth.Login("10.0.0.1", "anna", "good password", "test")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	add := func(cam string, at time.Time, labels string, keep int) {
		if _, err := s.ev.db.Exec(`INSERT INTO events(cam,start,end,labels,score,keep) VALUES(?,?,?,?,0.9,?)`, cam, at.UnixMilli(), at.Add(10*time.Second).UnixMilli(), labels, keep); err != nil {
			t.Fatal(err)
		}
	}
	add("a", day.Add(time.Hour), "person", 0)
	add("a", day.Add(2*time.Hour), "car,person", 1)
	add("a", day.Add(3*time.Hour), "car", 0)
	add("a", day.Add(-time.Minute), "person", 0)           // the day before
	add("a", day.Add(24*time.Hour), "person", 0)           // the next day (the end is not included)
	add("b", day.Add(time.Hour), "person", 0)              // a camera she may not see
	add("a", day.Add(4*time.Hour), "personnel,carport", 0) // not "person" or "car"
	h := s.routes()
	count := func(extra string) (int, int) {
		r := httptest.NewRequest("GET", "/api/events/count?from="+strconv.FormatInt(day.UnixMilli(), 10)+"&to="+strconv.FormatInt(day.Add(24*time.Hour).UnixMilli(), 10)+extra, nil)
		r.RemoteAddr = "10.0.0.1:5000"
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct{ Count int }
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out.Count
	}
	for _, c := range []struct {
		extra string
		want  int
	}{{"", 4}, {"&label=person", 1 + 1}, {"&label=car", 2}, {"&keep=1", 1}, {"&cam=b", 0}, {"&cam=a,b", 4}} {
		if code, n := count(c.extra); code != 200 || n != c.want {
			t.Errorf("%q: %d %d, want 200 %d", c.extra, code, n, c.want)
		}
	}
	if code, _ := count("&label=per%25"); code != 400 {
		t.Errorf("a label with a wildcard must be refused: %d", code)
	}
}
