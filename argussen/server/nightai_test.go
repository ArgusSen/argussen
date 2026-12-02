package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsNight(t *testing.T) {
	w, h := 64, 48
	gray := &Frame{W: w, H: h, YUV: make([]byte, w*h*3/2)}
	for i := range gray.YUV {
		gray.YUV[i] = 128 // infrared: no colour
	}
	for i := 0; i < w*h; i++ {
		gray.YUV[i] = byte(i % 251) // any brightness
	}
	if !isNight(gray) {
		t.Error("a picture without colour must count as night")
	}
	colour := &Frame{W: w, H: h, YUV: append([]byte(nil), gray.YUV...)}
	for i := w * h; i < len(colour.YUV); i++ {
		colour.YUV[i] = byte(100 + i%60) // chroma away from 128
	}
	if isNight(colour) {
		t.Error("a picture with colour must count as day")
	}
	if isNight(&Frame{W: w, H: h, YUV: make([]byte, 10)}) {
		t.Error("a broken frame must not count as night")
	}
}

// Two models at night: one object found by both is kept once (higher certainty), each model's own finds are added,
// and a model that fails does not stop the other's answer.
func TestDetectBoth(t *testing.T) {
	ai := func(preds []map[string]any, code int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if code != 200 {
				w.WriteHeader(code)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"success": true, "predictions": preds})
		}))
	}
	p := func(label string, conf float64, x1, y1, x2, y2 int) map[string]any {
		return map[string]any{"label": label, "confidence": conf, "x_min": x1, "y_min": y1, "x_max": x2, "y_max": y2}
	}
	day := ai([]map[string]any{p("person", 0.62, 100, 100, 160, 260), p("car", 0.9, 300, 200, 500, 320)}, 200)
	defer day.Close()
	night := ai([]map[string]any{p("person", 0.88, 104, 98, 162, 258), p("person", 0.71, 10, 20, 30, 70)}, 200)
	defer night.Close()
	broken := ai(nil, 500)
	defer broken.Close()
	labels := map[string]string{"person": "person", "car": "car"}

	got, err := detectBoth(day.URL, night.URL, []byte("jpg"), labels, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 objects (the shared person once, the car, the far person), got %+v", got)
	}
	src := map[string]Box{}
	for _, b := range got {
		src[b.Src+"/"+b.Label] = b
	}
	if b, ok := src["both/person"]; !ok || b.Conf != 0.88 {
		t.Errorf("the person both found must be kept once with the higher certainty: %+v", got)
	}
	if _, ok := src["day/car"]; !ok {
		t.Errorf("the day model's car is missing: %+v", got)
	}
	if _, ok := src["night/person"]; !ok {
		t.Errorf("the person only the night model found is missing: %+v", got)
	}
	if got, err := detectBoth(day.URL, broken.URL, []byte("jpg"), labels, 0.5); err != nil || len(got) != 2 {
		t.Errorf("a failing night model must leave the day model's answer: %v %+v", err, got)
	}
	if _, err := detectBoth(broken.URL, broken.URL, []byte("jpg"), labels, 0.5); err == nil {
		t.Error("both failing must be an error")
	}
}

// The night model can be switched off in the app: then the day model is used also for infrared pictures.
func TestNightAISwitch(t *testing.T) {
	s := newTestServer(t)
	st := s.ev.settings
	if st.NightAI() {
		t.Error("without a night model, NightAI must be off")
	}
	s.cfg.AINight = "http://127.0.0.1:1"
	if !st.NightAI() {
		t.Error("a configured night model is on by default")
	}
	st.SetKV("ai_night", "off")
	if st.NightAI() {
		t.Error("switched off in the app, the night model must not be used")
	}
	st.SetKV("ai_night", "on")
	if !st.NightAI() {
		t.Error("switched on again, the night model must be used")
	}
}
