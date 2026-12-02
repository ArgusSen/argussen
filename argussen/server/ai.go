package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"sync"
	"time"
)

type Box struct {
	Label string   `json:"label"` // shown name
	Conf  float64  `json:"conf"`
	X1    int      `json:"x1"`
	Y1    int      `json:"y1"`
	X2    int      `json:"x2"`
	Y2    int      `json:"y2"`
	Zones []string `json:"zones,omitempty"` // the zones its foot point is in (zones.go)
	Src   string   `json:"src,omitempty"`   // at night with two models: which found it – "day", "night" or "both"
}

// isNight: is the frame an infrared picture (the camera's night mode)? Those have no colour: the chroma planes stay at 128.
// Measured on 728 pictures from 6 cameras: night 0, day at least 17 in colour saturation – so the limit is not delicate.
func isNight(f *Frame) bool {
	n := f.W * f.H
	if f.W < 2 || f.H < 2 || len(f.YUV) < n*3/2 {
		return false
	}
	chroma := f.YUV[n : n*3/2] // U and V
	var sum, cnt int
	for i := 0; i < len(chroma); i += 7 {
		d := int(chroma[i]) - 128
		if d < 0 {
			d = -d
		}
		sum += d
		cnt++
	}
	return cnt > 0 && float64(sum)/float64(cnt) < 2
}

// detectBoth asks two AI servers at once and joins what they find: the same object found by both (same label, boxes
// overlapping more than half) is kept once with the higher certainty. If one of them fails, the other's answer is used.
func detectBoth(dayURL, nightURL string, jpg []byte, labels map[string]string, minConf float64) ([]Box, error) {
	var day, night []Box
	var errDay, errNight error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); day, errDay = detect(dayURL, jpg, labels, minConf) }()
	go func() { defer wg.Done(); night, errNight = detect(nightURL, jpg, labels, minConf) }()
	wg.Wait()
	if errDay != nil && errNight != nil {
		return nil, errDay
	}
	for i := range day {
		day[i].Src = "day"
	}
	for _, b := range night {
		b.Src = "night"
		matched := false
		for i := range day {
			if day[i].Label == b.Label && iou(day[i], b) > 0.5 {
				day[i].Src, matched = "both", true
				if b.Conf > day[i].Conf {
					day[i].Conf, day[i].X1, day[i].Y1, day[i].X2, day[i].Y2 = b.Conf, b.X1, b.Y1, b.X2, b.Y2
				}
				break
			}
		}
		if !matched {
			day = append(day, b)
		}
	}
	return day, nil
}

// packageMaxArea: a package hit bigger than this share of the picture is ignored. Tested 2026-11-30 on 304 doorbell
// events: the package model called whole infrared pictures seen from above "package" (70–98 %), real packages were
// at most a fifth of the picture.
const packageMaxArea = 0.4

// packageBoxes asks the package model (one class, "package") and keeps hits of at least minConf that are not
// most of the picture.
func packageBoxes(base string, jpg []byte, w, h int, minConf float64) ([]Box, error) {
	boxes, err := detect(base, jpg, map[string]string{"package": "package"}, minConf)
	if err != nil {
		return nil, err
	}
	out := boxes[:0]
	for _, b := range boxes {
		if w > 0 && h > 0 && float64((b.X2-b.X1)*(b.Y2-b.Y1)) > packageMaxArea*float64(w*h) {
			continue
		}
		out = append(out, b)
	}
	return out, nil
}

var aiClient = &http.Client{Timeout: 10 * time.Second}

// aiSlots limits how many images the AI server gets at once.
var aiSlots = make(chan struct{}, 2)

func frameJPEG(f *Frame, q int) ([]byte, error) {
	img := &image.YCbCr{
		Y: f.YUV[:f.W*f.H], Cb: f.YUV[f.W*f.H : f.W*f.H*5/4], Cr: f.YUV[f.W*f.H*5/4:],
		YStride: f.W, CStride: f.W / 2, SubsampleRatio: image.YCbCrSubsampleRatio420,
		Rect: image.Rect(0, 0, f.W, f.H),
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	return b.Bytes(), err
}

func detect(base string, jpg []byte, labels map[string]string, minConf float64) ([]Box, error) {
	aiSlots <- struct{}{}
	defer func() { <-aiSlots }()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("image", "frame.jpg")
	fw.Write(jpg)
	mw.Close()
	resp, err := aiClient.Post(base+"/v1/vision/detection", mw.FormDataContentType(), &body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r struct {
		Success     bool   `json:"success"`
		Error       string `json:"error"`
		Predictions []struct {
			Label      string  `json:"label"`
			Confidence float64 `json:"confidence"`
			XMin       int     `json:"x_min"`
			YMin       int     `json:"y_min"`
			XMax       int     `json:"x_max"`
			YMax       int     `json:"y_max"`
		} `json:"predictions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	if !r.Success {
		return nil, fmt.Errorf("Blue Onyx: %s", r.Error)
	}
	var out []Box
	for _, p := range r.Predictions {
		name, ok := labels[p.Label]
		if !ok || p.Confidence < minConf {
			continue
		}
		out = append(out, Box{Label: name, Conf: p.Confidence, X1: p.XMin, Y1: p.YMin, X2: p.XMax, Y2: p.YMax})
	}
	return out, nil
}

func iou(a, b Box) float64 {
	x1, y1 := max(a.X1, b.X1), max(a.Y1, b.Y1)
	x2, y2 := min(a.X2, b.X2), min(a.Y2, b.Y2)
	if x2 <= x1 || y2 <= y1 {
		return 0
	}
	inter := float64((x2 - x1) * (y2 - y1))
	ua := float64((a.X2-a.X1)*(a.Y2-a.Y1)+(b.X2-b.X1)*(b.Y2-b.Y1)) - inter
	return inter / ua
}
