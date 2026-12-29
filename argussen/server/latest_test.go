package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLatestVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.3.1", "1.3.0", true}, {"1.10.0", "1.9.9", true}, {"1.3.0", "1.3.0", false}, {"1.2.5", "1.3.0", false}, {"1.3.0", "1.3.0-abc1234", false}, {"1.3.0", "dev", false}} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%s, %s) = %v", c.a, c.b, got)
		}
	}
	asked, answer := 0, `<html>`
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked++; w.Write([]byte(answer)) }))
	defer g.Close()
	old := latestURL
	latestURL = g.URL
	defer func() { latestURL, latestSeen.v = old, "" }()
	latestSeen.v = ""
	for _, answer = range []string{`<html>`, `{"tag_name":"<b>1.3.0</b>"}`} {
		if v, err := latestVersion(); err == nil {
			t.Errorf("%s gave %q", answer, v)
		}
	}
	answer = `{"tag_name":"v1.3.1"}`
	for range 3 {
		if v, err := latestVersion(); err != nil || v != "1.3.1" {
			t.Fatal(v, err)
		}
	}
	if asked != 3 {
		t.Errorf("GitHub was asked %d times", asked)
	}
}
