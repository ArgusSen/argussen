package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"

	"argus/media"
)

// Sound must never cost the picture: two runs with sound that gave none are followed by one without.
func TestSoundGuard(t *testing.T) {
	r := &CamRunner{cam: &Camera{ID: "guardcam", Audio: true}}
	r.soundGuard("sub", "aac", false)
	if !r.wantSound("sub") {
		t.Fatal("one empty run can be the camera restarting: the sound must stay")
	}
	r.soundGuard("sub", "aac", false)
	if r.wantSound("sub") || !r.wantSound("main") {
		t.Fatal("no picture with sound: the next run of that stream must be without")
	}
	r.soundGuard("sub", "", true)
	if !r.wantSound("sub") {
		t.Fatal("after a run without sound, sound is tried again")
	}
	r.soundGuard("sub", "aac", false)
	r.soundGuard("sub", "aac", true)
	r.soundGuard("sub", "aac", false)
	if !r.wantSound("sub") {
		t.Fatal("only two empty runs in a row count")
	}
}

func TestSoundSwitch(t *testing.T) {
	run := func(s *soundSwitch, seconds int, track, sound bool) (restart bool) {
		for i := 0; i < seconds*10; i++ {
			if s.frame(s.last+100_000, track) || sound && s.sound(track) {
				return true
			}
		}
		return false
	}
	var s soundSwitch
	if run(&s, 600, true, true) {
		t.Error("steady sound must not restart the stream")
	}
	if run(&s, 9, true, false) || !run(&s, 3, true, false) {
		t.Error("the sound stopped: restart after 10 s")
	}
	s = soundSwitch{}
	if run(&s, 60, false, false) || run(&s, 60, false, true) {
		t.Error("sound that starts late must not restart the stream over and over")
	}
	s = soundSwitch{}
	if run(&s, 400, false, false) || !run(&s, 1, false, true) {
		t.Error("the microphone was switched on: restart")
	}
	s = soundSwitch{}
	run(&s, 5, true, true)
	if s.frame(s.last-1000, true) || s.frame(s.last+3_600_000_000, true) {
		t.Error("a jump in the camera's clock is not silence")
	}
}

func TestValidADTS(t *testing.T) {
	good := []byte{0xff, 0xf1, 0x60, 0x40, 0x01, 0x1f, 0xfc, 0, 0} // 16 kHz, mono, 8 bytes
	if !media.ValidADTS(good) {
		t.Fatal("good sound refused")
	}
	for name, c := range map[string]struct {
		i int
		b byte
	}{"sample rate": {2, 0x7c}, "channels": {3, 0x00}, "length": {4, 0xff}, "sync": {0, 0}} {
		bad := append([]byte(nil), good...)
		bad[c.i] = c.b
		if media.ValidADTS(bad) {
			t.Errorf("bad %s accepted", name)
		}
	}
}

// A camera that announces sound but sends none must count as one without sound (seen on a Reolink E1 Pro over RTSP).
func TestProbeSoundThatNeverComes(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("no ffmpeg")
	}
	h264, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=10", "-t", "5",
		"-c:v", "libx264", "-g", "10", "-bf", "0", "-bsf:v", "dump_extra", "-f", "h264", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, sends := range []bool{true, false} {
		var ts []byte
		m := media.TSMuxer{Audio: true}
		var clock media.Clock
		if sends {
			for i := 0; i < 5; i++ {
				ts = m.Append(ts, media.Packet{Key: true, Data: h264}.At(clock.Video(uint32(i+1)*1_000_000)), 0)
				for j := 0; j < 16; j++ {
					a := []byte{0xff, 0xf1, 0x60, 0x40, 0x01, 0x7f, 0xfc, 0x01, 0x18, 0x20, 0x07}
					ts = m.Append(ts, media.Packet{Audio: true, Data: a}.At(clock.Audio(a)), 0)
				}
			}
		} else {
			for i := 0; i < 5; i++ {
				ts = m.Append(ts, media.Packet{Key: true, Data: h264}.At(clock.Video(uint32(i+1)*1_000_000)), 0)
			}
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(ts) }))
		w, _, _, audio, err := probeStream(context.Background(), srv.URL+"/a.ts", true)
		srv.Close()
		if err != nil || w != 320 || (audio == "aac") != sends {
			t.Errorf("camera sends sound %v: got %q, width %d, %v", sends, audio, w, err)
		}
	}
}
