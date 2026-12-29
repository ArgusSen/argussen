package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestReadClasses(t *testing.T) {
	got, err := readClasses(strings.NewReader("# a comment\nNAMES:\n    - empty   # 0\n    - person\n    - traffic light # 10\n    - \"dog\"\nOTHER: x\n    - no\n"))
	if want := []string{"empty", "person", "traffic light", "dog"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%q %v", got, err)
	}
	if _, err := readClasses(strings.NewReader("<html>not found</html>")); err == nil {
		t.Error("a file without names was accepted")
	}
}

func TestBoxes(t *testing.T) {
	classes := []string{"empty", "person", "car"}
	// two boxes, three classes: box 0 is a person (logit 2 = 88 %), box 1 is a car half outside the picture
	got := rfDetr([]float32{0.5, 0.5, 0.2, 0.4, 1, 0.5, 0.5, 0.5}, []float32{-9, 2, -9, -9, -9, 1}, classes, 0.5, 640, 480)
	want := []Prediction{{"person", 0.8807971, 256, 144, 384, 336}, {"car", 0.7310586, 480, 120, 640, 360}}
	if !slices.Equal(got, want) {
		t.Errorf("RF-DETR: %+v", got)
	}
	got = rtDetr([]float32{64, 64, 320, 640, 0, 0, 1, 1}, []float32{0.9, 0.5}, []int64{1, 2}, classes, 0.5, 640, 640, 1280, 720)
	if want := []Prediction{{"person", 0.9, 128, 72, 640, 720}}; !slices.Equal(got, want) { // exactly 50 % is not more than 50 %
		t.Errorf("RT-DETRv2: %+v", got)
	}
	if got := rtDetr([]float32{0, 0, 1, 1}, []float32{0.9}, []int64{7}, classes, 0.5, 1, 1, 10, 10); got[0].Label != "class_7" {
		t.Errorf("unknown class: %+v", got)
	}
}

func TestHandler(t *testing.T) {
	var gotConf float32
	var got *image.YCbCr
	broken := false
	h := handler(func(p *image.YCbCr, minConf float32) ([]Prediction, error) {
		if gotConf, got = minConf, p; broken {
			panic("in the model")
		}
		return []Prediction{{"person", 0.9, 1, 2, 3, 4}}, nil
	}, func() device { return device{} })
	send := func(url, kind string, body []byte) (code int, a answer) {
		r := httptest.NewRequest("POST", url, bytes.NewReader(body))
		r.Header.Set("Content-Type", kind)
		w := httptest.NewRecorder()
		defer func() { recover() }() // as net/http does
		h.ServeHTTP(w, r)
		json.Unmarshal(w.Body.Bytes(), &a)
		return w.Code, a
	}
	post := func(img, conf string) (int, answer) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		if img != "" {
			f, _ := mw.CreateFormFile("image", "x.jpg")
			f.Write([]byte(img))
		}
		if conf != "" {
			mw.WriteField("min_confidence", conf)
		}
		mw.Close()
		return send("/v1/vision/detection", mw.FormDataContentType(), b.Bytes())
	}
	ok := string(testJPEG(32, 16, func(x, y int) color.Color { return color.White }))
	if code, a := post(ok, ""); code != 200 || !a.Success || a.Count != 1 || a.Predictions[0].XMax != 3 || gotConf != 0.5 {
		t.Errorf("%d %+v %v", code, a, gotConf)
	}
	if post(ok, "0.25"); gotConf != 0.25 {
		t.Errorf("min_confidence: %v", gotConf)
	}
	for _, c := range []struct {
		img, conf string
		code      int
	}{{"", "", 400}, {ok, "abc", 400}, {ok, "NaN", 400}, {ok, "7", 400}, {"bad", "", 500}} {
		if code, a := post(c.img, c.conf); code != c.code || a.Success || a.Error == "" {
			t.Errorf("%s: %d %+v", c.conf, code, a)
		}
	}

	raw := bytes.Repeat([]byte{1}, 4*2)
	raw = append(raw, 2, 2, 3, 3)
	yuv := func(query string, body []byte) (int, answer) {
		return send("/v1/vision/detection/yuv420p?"+query, "application/octet-stream", body)
	}
	if code, a := yuv("width=4&height=2&min_confidence=0.3", raw); code != 200 || a.Count != 1 || gotConf != 0.3 ||
		got.Rect.Dx() != 4 || got.Rect.Dy() != 2 || got.Y[7] != 1 || got.Cb[1] != 2 || got.Cr[1] != 3 {
		t.Errorf("raw picture: %d %+v %v", code, a, got)
	}
	for _, q := range []string{"", "width=2&height=2", "width=8&height=1", "width=-4&height=-2", "width=4&height=2&min_confidence=7"} {
		if code, a := yuv(q, raw); code != 400 || a.Success || a.Error == "" {
			t.Errorf("raw picture %q: %d %+v", q, code, a)
		}
	}

	broken = true
	post(ok, "") // must not keep the turn: the next picture would wait for ever
	broken = false
	if code, _ := post(ok, ""); code != http.StatusOK {
		t.Errorf("after a panic: %d", code)
	}
}

// With a real model: ARGUSSEN_AI_MODEL=…/rf-detr-n.onnx (and LD_LIBRARY_PATH for ONNX Runtime), ARGUSSEN_AI_PICTURE=a
// JPEG with a person in it.
func TestRealModel(t *testing.T) {
	model, picture := os.Getenv("ARGUSSEN_AI_MODEL"), os.Getenv("ARGUSSEN_AI_PICTURE")
	if model == "" {
		t.Skip("ARGUSSEN_AI_MODEL is not set")
	}
	d, err := openDetector("libonnxruntime.so", model, 2)
	if err != nil {
		t.Fatal(err)
	}
	jpg, err := os.ReadFile(picture)
	if err != nil {
		t.Fatal(err)
	}
	p, err := decodeJPEG(jpg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.Detect(p, 0.5)
	if err != nil || !slices.ContainsFunc(got, func(p Prediction) bool { return p.Label == "person" }) {
		t.Errorf("no person: %+v %v", got, err)
	}
	if _, err := decodeJPEG(jpg[:len(jpg)/2]); err == nil {
		t.Error("half a JPEG was accepted")
	}
}

func TestDeviceAnswer(t *testing.T) {
	w := httptest.NewRecorder()
	handler(nil, func() device { return device{Note: "no driver", Busy: -1} }).ServeHTTP(w, httptest.NewRequest("GET", "/v1/device", nil))
	if got := strings.TrimSpace(w.Body.String()); got != `{"gpu":false,"name":"","note":"no driver","busy_pct":-1,"mem_mb":0}` {
		t.Error(got)
	}
	if _, err := openGPU(t.TempDir()); err == nil { // nothing downloaded: an error, so the processor is used
		t.Error("a graphics chip without its files")
	}
}

func TestGPUUse(t *testing.T) {
	ns, mb := gpuUse("pos:\t0\ndrm-driver:\ti915\ndrm-total-system0:\t86964 KiB\ndrm-shared-system0:\t0\ndrm-resident-system0:\t86920 KiB\ndrm-engine-render:\t1500 ns\ndrm-engine-copy:\t500 ns\ndrm-engine-capacity-video:\t2\n")
	if ns != 2000 || mb != 85 {
		t.Errorf("%d ns, %d MB", ns, mb)
	}
	if b, _ := (&gpuMeter{}).read(); b != -1 {
		t.Error("a number without a chip")
	}
}
