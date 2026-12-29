package main

/*
#cgo CFLAGS: -O3 -ffast-math -Wno-psabi
#cgo LDFLAGS: -ldl -lm
#include <stdlib.h>
#include "gpu.h"
*/
import "C"

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"unsafe"
)

// Prediction is one found object, in the picture's own pixels (the names are those of the CodeProject.AI API).
type Prediction struct {
	Label      string  `json:"label"`
	Confidence float32 `json:"confidence"`
	XMin       int     `json:"x_min"`
	YMin       int     `json:"y_min"`
	XMax       int     `json:"x_max"`
	YMax       int     `json:"y_max"`
}

// Detector is one opened model. It handles one picture at a time.
type Detector struct {
	m       *C.model
	gpu     *C.gpu // instead of m (gpu.go)
	name    string // the graphics chip
	w, h    int    // the size the model wants
	classes []string
	in      []float32 // 3×h×w, used again for every picture
	scaler  scaler
}

func cError(e *C.char) error {
	if e == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(e))
	return errors.New(C.GoString(e))
}

func openDetector(lib, model string, threads int) (*Detector, error) {
	f, err := os.Open(strings.TrimSuffix(model, ".onnx") + ".yaml")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d := &Detector{}
	if d.classes, err = readClasses(f); err != nil {
		return nil, err
	}
	cl, cm := C.CString(lib), C.CString(model)
	defer C.free(unsafe.Pointer(cl))
	defer C.free(unsafe.Pointer(cm))
	var h, w C.int64_t
	if err := cError(C.model_open(cl, cm, C.int(threads), &h, &w, &d.m)); err != nil {
		return nil, err
	}
	d.w, d.h = int(w), int(h)
	d.in = make([]float32, 3*d.w*d.h)
	return d, nil
}

// readClasses reads the object names from the model's yaml file: the list under "NAMES:".
func readClasses(r io.Reader) ([]string, error) {
	var out []string
	in := false
	s := bufio.NewScanner(r)
	for s.Scan() {
		line, _, _ := strings.Cut(s.Text(), "#")
		line = strings.TrimSpace(line)
		switch name, item := strings.CutPrefix(line, "- "); {
		case line == "":
		case line == "NAMES:":
			in = true
		case in && item:
			out = append(out, strings.Trim(strings.TrimSpace(name), `"'`))
		case in:
			return out, s.Err()
		}
	}
	if len(out) == 0 && s.Err() == nil {
		return nil, errors.New("no object names in the model's yaml file")
	}
	return out, s.Err()
}

// Detect finds the objects in a picture that the model is more than minConf sure of, the surest first.
func (d *Detector) Detect(p *image.YCbCr, minConf float32) ([]Prediction, error) {
	pw, ph := p.Rect.Dx(), p.Rect.Dy()
	d.scaler.load(p, d.in, d.w, d.h)
	var r C.result
	defer C.result_free(d.m, &r)
	var err error
	if d.gpu != nil {
		err = d.runGPU(&r)
	} else {
		err = cError(C.model_run(d.m, (*C.float)(&d.in[0]), &r))
	}
	if err != nil {
		return nil, err
	}
	n := int(r.n)
	boxes := unsafe.Slice((*float32)(r.boxes), n*4)
	scores := unsafe.Slice((*float32)(r.scores), n*int(r.classes))
	var out []Prediction
	if r.labels != nil {
		out = rtDetr(boxes, scores, unsafe.Slice((*int64)(r.labels), n), d.classes, minConf, d.w, d.h, pw, ph)
	} else {
		out = rfDetr(boxes, scores, d.classes, minConf, pw, ph)
	}
	slices.SortStableFunc(out, func(a, b Prediction) int { return cmp.Compare(b.Confidence, a.Confidence) })
	return out, nil
}

// rfDetr: boxes are centre, width and height as a part of the picture (0–1); scores has a logit per box and class.
func rfDetr(boxes, scores []float32, classes []string, minConf float32, pw, ph int) []Prediction {
	out := []Prediction{}
	nc := len(scores) * 4 / max(len(boxes), 1)
	least := float32(math.Log(float64(minConf) / (1 - float64(minConf)))) // minConf as a logit: Exp for all 27,300 is 0.25 ms
	for i, logit := range scores {
		if !(logit > least) {
			continue
		}
		p := float32(1 / (1 + math.Exp(-float64(logit))))
		b := boxes[i/nc*4:]
		out = append(out, box(className(classes, i%nc), p, pw, ph, b[0]-b[2]/2, b[1]-b[3]/2, b[0]+b[2]/2, b[1]+b[3]/2))
	}
	return out
}

// rtDetr: boxes are corners in the model's own picture size (w×h), with one score and one class each.
func rtDetr(boxes, scores []float32, labels []int64, classes []string, minConf float32, w, h, pw, ph int) []Prediction {
	out := []Prediction{}
	for i, p := range scores {
		if !(p > minConf) {
			continue
		}
		b := boxes[i*4:]
		fw, fh := float32(w), float32(h)
		out = append(out, box(className(classes, int(labels[i])), p, pw, ph, b[0]/fw, b[1]/fh, b[2]/fw, b[3]/fh))
	}
	return out
}

func className(classes []string, i int) string {
	if i < 0 || i >= len(classes) {
		return fmt.Sprintf("class_%d", i)
	}
	return classes[i]
}

// box turns corners given as a part of the picture into pixels inside it.
func box(label string, conf float32, pw, ph int, x1, y1, x2, y2 float32) Prediction {
	px := func(v float32, size int) int {
		return int(math.Round(float64(min(max(v, 0), 1)) * float64(size)))
	}
	return Prediction{label, conf, px(x1, pw), px(y1, ph), px(x2, pw), px(y2, ph)}
}
