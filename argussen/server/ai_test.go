package main

import (
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// ArgusSen's own AI gets the frame as it is; another AI server gets a JPEG, and is only tried once with the frame.
func TestDetectRawOrJPEG(t *testing.T) {
	const answer = `{"success":true,"predictions":[{"label":"person","confidence":0.9,"x_min":1,"y_min":2,"x_max":3,"y_max":4},{"label":"dog","confidence":0.9},{"label":"person","confidence":0.3}]}`
	f := &Frame{W: 16, H: 8, YUV: make([]byte, 16*8*3/2)}
	f.YUV[5] = 77
	var raw, jpg int
	ok := true
	handler := func(own bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/vision/detection/yuv420p":
				raw++
				if !own {
					http.NotFound(w, r)
					return
				}
				b, _ := io.ReadAll(r.Body)
				if r.FormValue("width") != "16" || r.FormValue("height") != "8" || len(b) != len(f.YUV) || b[5] != 77 {
					t.Errorf("the frame did not come through: %v, %d bytes", r.URL, len(b))
				}
			case "/v1/vision/detection":
				jpg++
				p, _, err := r.FormFile("image")
				if err != nil {
					t.Fatal(err)
				}
				if c, err := jpeg.DecodeConfig(p); err != nil || c.Width != 16 || c.Height != 8 {
					t.Errorf("JPEG: %+v %v", c, err)
				}
			}
			if r.FormValue("min_confidence") != "0.35" {
				t.Errorf("min_confidence: %q", r.FormValue("min_confidence"))
			}
			if !ok {
				http.Error(w, `{"success":false,"error":"broken"}`, 500)
				return
			}
			io.WriteString(w, answer)
		}
	}
	check := func(url string, wantRaw, wantJPG int, works bool) {
		t.Helper()
		raw, jpg = 0, 0
		got, err := detect(url, f, map[string]string{"person": "person"}, 0.35)
		if works != (err == nil) || works && (len(got) != 1 || got[0].X2 != 3) || raw != wantRaw || jpg != wantJPG {
			t.Errorf("%+v %v, asked with the frame %d and a JPEG %d times", got, err, raw, jpg)
		}
	}
	own, other := httptest.NewServer(handler(true)), httptest.NewServer(handler(false))
	defer own.Close()
	defer other.Close()
	check(own.URL, 1, 0, true)
	check(other.URL, 1, 1, true)
	check(other.URL, 0, 1, true)
	ok = false // our own AI in trouble: still ours when it works again
	check(own.URL, 1, 1, false)
	ok = true
	check(own.URL, 1, 0, true)
}
