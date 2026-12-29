package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"argus/media"
)

// More detail: a white square in the full-resolution picture must come back as one box in the right place, in the sub
// stream's size – also when it stands in the middle (seen in both halves) and when the picture is upright.
func TestDetail(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	buildDecoder(t)
	asked := 0
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { // "sees" what is white
		asked++
		var f Frame
		f.W, _ = strconv.Atoi(r.FormValue("width"))
		f.H, _ = strconv.Atoi(r.FormValue("height"))
		b, _ := io.ReadAll(r.Body)
		x1, y1, x2, y2 := f.W, f.H, 0, 0
		for i, v := range b[:f.W*f.H] {
			if v > 180 {
				x1, y1, x2, y2 = min(x1, i%f.W), min(y1, i/f.W), max(x2, i%f.W+1), max(y2, i/f.W+1)
			}
		}
		p := []map[string]any{}
		if x2 > 0 {
			p = append(p, map[string]any{"label": "person", "confidence": 0.9, "x_min": x1, "y_min": y1, "x_max": x2, "y_max": y2})
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "predictions": p})
	}))
	defer ai.Close()
	labels := map[string]string{"person": "person"}
	for _, tc := range []struct {
		name, enc, size, box string // box: x:y:w:h in the full picture
		w, h                 int    // the sub stream
		want                 [4]int
	}{
		{"left", "libx264", "2560x1920", "80:960:80:160", 640, 480, [4]int{20, 240, 40, 280}},
		{"right", "libx265", "2560x1440", "2400:80:80:160", 640, 360, [4]int{600, 20, 620, 60}},
		{"middle", "libx264", "2560x1920", "1240:960:80:160", 640, 480, [4]int{310, 240, 330, 280}},
		{"upright", "libx264", "960x1280", "480:1160:80:80", 480, 640, [4]int{240, 580, 280, 620}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enc := "-c:v " + tc.enc
			if tc.enc == "libx265" {
				enc += " -x265-params log-level=error"
			}
			b := strings.Split(tc.box, ":")
			out, err := exec.Command("bash", "-c", "ffmpeg -nostdin -loglevel error -f lavfi -i color=gray:size="+tc.size+":rate=5,drawbox=x="+b[0]+":y="+b[1]+":w="+b[2]+":h="+b[3]+
				":color=white:t=fill -t 1 "+enc+" -f mpegts -").Output()
			if err != nil {
				t.Fatal(err)
			}
			h := liveFor("detail-"+tc.name, "main")
			if err := media.ReadTS(bytes.NewReader(out), h.add); err != nil {
				t.Fatal(err)
			}
			f := &Frame{W: tc.w, H: tc.h, YUV: make([]byte, tc.w*tc.h*3/2), At: time.Now()}
			asked = 0
			boxes, pic, ok, err := detectDetail(ai.URL, "detail-"+tc.name, f, labels, 0.5)
			if !ok || err != nil || len(boxes) != 1 || asked != 2 {
				t.Fatalf("ok %v, asked %d times: %+v %v", ok, asked, boxes, err)
			}
			for i, v := range []int{boxes[0].X1, boxes[0].Y1, boxes[0].X2, boxes[0].Y2} {
				if d := v - tc.want[i]; d < -2 || d > 2 {
					t.Errorf("box %+v, want %v", boxes[0], tc.want)
				}
			}
			at := func(x, y int) byte { return pic.YUV[y*pic.W+x] }
			if pic.W != tc.w || pic.H != tc.h || len(pic.YUV) != len(f.YUV) || at((tc.want[0]+tc.want[2])/2, (tc.want[1]+tc.want[3])/2) < 200 || at(tc.want[0]-8, tc.want[1]-8) > 150 {
				t.Error("the thumbnail's picture does not fit the box")
			}
			h.keyAt = time.Now().Add(-2 * detailMaxAge) // a key frame that is too old: the small picture is used
			if _, _, ok, err := detectDetail(ai.URL, "detail-"+tc.name, f, labels, 0.5); ok || err != nil {
				t.Errorf("old key frame: ok %v, %v", ok, err)
			}
		})
	}
	// nothing from the camera, or something broken: the small picture is used
	f := &Frame{W: 8, H: 8}
	liveFor("detail-broken", "main").add(media.Packet{Key: true, Data: []byte("y")})
	for _, cam := range []string{"detail-none", "detail-broken"} {
		if _, _, ok, err := detectDetail(ai.URL, cam, f, labels, 0.5); ok || err != nil {
			t.Errorf("%s: ok %v, %v", cam, ok, err)
		}
	}
}
