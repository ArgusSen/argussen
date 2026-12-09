package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The fast live view: ffmpeg's fragmented MP4 on fd 3 is split into an init segment and one fragment per frame,
// with the key frames found (a test picture with a key frame every 10th frame).
func TestMSEFragments(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	for _, tc := range []struct{ enc, want string }{{"libx264", "avc1."}, {"libx265", "hev1."}} {
		t.Run(tc.enc, func(t *testing.T) {
			enc := "-c:v " + tc.enc + " -g 10"
			if tc.enc == "libx265" {
				enc += " -x265-params log-level=error"
			}
			// a camera: a test picture in real time as MPEG-TS into ffmpeg with the fast live view's output on fd 3
			mux := exec.Command("bash", "-c", "ffmpeg -nostdin -loglevel error -re -f lavfi -i testsrc2=size=320x240:rate=10 -t 3 "+enc+
				" -f mpegts - | ffmpeg -nostdin -loglevel error -f mpegts -i pipe:0 "+strings.Join(mseArgs(), " "))
			pr, pw, _ := os.Pipe()
			mux.ExtraFiles = []*os.File{pw}
			if err := mux.Start(); err != nil {
				t.Fatal(err)
			}
			pw.Close()
			h := &mseHub{viewers: map[*mseViewer]struct{}{}}
			var frags, keys int
			done := make(chan struct{})
			// a viewer that counts what it gets (joined as soon as the hub is ready)
			go func() {
				defer close(done)
				feedMSE(pr, h)
			}()
			var v *mseViewer
			var gop []mseFrag
			for i := 0; i < 250 && v == nil; i++ {
				v, _, _, gop, _ = h.join()
				time.Sleep(20 * time.Millisecond)
			}
			for _, f := range gop {
				frags++
				if f.key {
					keys++
				}
			}
			if v == nil {
				t.Fatal("the hub never became ready")
			}
			go mux.Wait()
			timeout := time.After(15 * time.Second)
		loop:
			for {
				select {
				case f, ok := <-v.ch:
					if !ok {
						break loop
					}
					frags++
					if f.key {
						keys++
					}
				case <-done:
					// drain what is left
					for {
						select {
						case f := <-v.ch:
							frags++
							if f.key {
								keys++
							}
						default:
							break loop
						}
					}
				case <-timeout:
					t.Fatal("timeout")
				}
			}
			if !strings.HasPrefix(h.codec, tc.want) {
				t.Errorf("codec %q, want %s…", h.codec, tc.want)
			}
			if h.frames < 28 || h.keys < 3 || h.keys > 4 {
				t.Errorf("hub: %d fragments, %d key frames (3 s at 10 fps, a key frame every 10th)", h.frames, h.keys)
			}
			if frags < 1 || keys != 1 {
				t.Errorf("viewer: %d fragments, %d key frames (it starts at a key frame)", frags, keys)
			}
			t.Logf("%s: codec %s, hub %d fragments/%d key frames, viewer %d fragments, init %d bytes", tc.enc, h.codec, h.frames, h.keys, frags, len(h.init))
		})
	}
}

func TestMoofKeyAndCodec(t *testing.T) {
	// an avcC box: version 1, profile 0x64 (High), compatibility 0, level 0x28 (4.0)
	if c := mp4Codec([]byte("....avcC\x01\x64\x00\x28")); c != "avc1.640028" {
		t.Errorf("avc: %q", c)
	}
	// an hvcC box: Main profile, compatibility flag 1 and 2 set, constraint 0x90, level 93 (3.1)
	hv := []byte("....hvcC\x01\x01\x60\x00\x00\x00\x90\x00\x00\x00\x00\x00\x5d")
	if c := mp4Codec(hv); c != "hev1.1.6.L93.90" {
		t.Errorf("hevc: %q", c)
	}
}

// The fragments must be exactly the moof+mdat pairs ffmpeg wrote (they are read straight into one buffer).
func TestMSEFragmentBytes(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	out, err := exec.Command("bash", "-c", "ffmpeg -nostdin -loglevel error -f lavfi -i testsrc2=size=320x240:rate=10 -t 3 "+
		"-c:v libx264 -g 10 -f mpegts - | ffmpeg -nostdin -loglevel error -f mpegts -i pipe:0 "+
		strings.Join(mseArgs()[:len(mseArgs())-1], " ")+" pipe:1").Output()
	if err != nil {
		t.Fatal(err)
	}
	// the boxes as they are in ffmpeg's output
	var boxes [][]byte
	var types []string
	for r := bytes.NewReader(out); r.Len() > 0; {
		typ, b, err := readBox(r)
		if err != nil {
			t.Fatal(err)
		}
		types, boxes = append(types, typ), append(boxes, b)
	}
	var init []byte
	var pairs [][]byte // moof+mdat
	var keyAt []int    // indexes in pairs that are key frames
	for i, typ := range types {
		switch typ {
		case "ftyp", "moov":
			init = append(init, boxes[i]...)
		case "mdat":
			if i > 0 && types[i-1] == "moof" {
				if moofKey(boxes[i-1]) {
					keyAt = append(keyAt, len(pairs))
				}
				pairs = append(pairs, append(append([]byte(nil), boxes[i-1]...), boxes[i]...))
			}
		}
	}
	if len(pairs) < 28 || len(keyAt) < 3 {
		t.Fatalf("ffmpeg gave %d fragments, %d key frames", len(pairs), len(keyAt))
	}
	h := &mseHub{viewers: map[*mseViewer]struct{}{}}
	feedMSE(bytes.NewReader(out), h)
	_, gotInit, _, gop, _ := h.join()
	if !bytes.Equal(gotInit, init) {
		t.Fatalf("init: %d bytes, want %d", len(gotInit), len(init))
	}
	want := pairs[keyAt[len(keyAt)-1]:] // the hub keeps the fragments from the newest key frame
	if len(gop) != len(want) {
		t.Fatalf("%d fragments since the key frame, want %d", len(gop), len(want))
	}
	for i := range want {
		if !bytes.Equal(gop[i].data, want[i]) || gop[i].key != (i == 0) {
			t.Fatalf("fragment %d differs (key %v)", i, gop[i].key)
		}
	}
}

// Without skip_trailer the MP4 muxer keeps an index entry per fragment until the stream ends – about 50 MB a day for
// every stream (measured 2026-12-08). The option must stay.
func TestMSEArgsNoGrowingIndex(t *testing.T) {
	if !strings.Contains(strings.Join(mseArgs(), " "), "skip_trailer") {
		t.Fatal("mseArgs without skip_trailer: ffmpeg's memory grows all day")
	}
}
