package main

import "testing"

func TestStateSound(t *testing.T) {
	for _, c := range []struct {
		audio bool
		log   map[string]string
		want  string
	}{
		{false, map[string]string{"sub": "aac"}, ""},
		{true, nil, ""},
		{true, map[string]string{"sub": ""}, "none"},
		{true, map[string]string{"main": "", "sub": "aac"}, "on"},
		{true, map[string]string{"main": "pcm_alaw"}, "on"},
	} {
		r := &CamRunner{cam: &Camera{Audio: c.audio}, audioLog: c.log}
		if got := r.State().Sound; got != c.want {
			t.Errorf("audio %v, log %v: sound %q, want %q", c.audio, c.log, got, c.want)
		}
	}
}
