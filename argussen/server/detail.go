package main

// More detail (CamSettings.Detail, off by default): the AI gets the camera's full-resolution picture in two overlapping
// halves instead of the sub stream's small one, so it finds people further away. Measured on 697 pictures from real
// events: 68 instead of 53 of 98 small people, for a little over twice the AI's CPU.
//
// The picture is the newest key frame, which the fast live view (live.go) already keeps in memory: no extra
// connection to the camera, and nothing at all is unpacked while nothing moves.

import (
	"log"
	"sort"
	"sync"
	"time"

	"argus/media"
)

// detailMaxAge: an older key frame may not show what moves now (cameras set to a key frame every 4 s) – the AI then
// gets the small picture as usual.
const detailMaxAge = 1500 * time.Millisecond

const detailWidth = 1920 // the picture is made at most this wide (what was measured)

// detailTold: the cameras whose full-resolution picture cannot be unpacked, and that has been logged.
var detailTold sync.Map

// keyFrame: the newest key frame, and when it came (ok = false: none).
func (l *liveStream) keyFrame() (p media.Packet, at time.Time, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.gop) == 0 {
		return p, at, false
	}
	return l.gop[0], l.keyAt, true
}

// planes calls fn for the picture's three planes: where each starts, its size, and how much smaller it is (1 or 2).
func (f *Frame) planes(fn func(start, w, h, div int)) {
	fn(0, f.W, f.H, 1)
	fn(f.W*f.H, f.W/2, f.H/2, 2)
	fn(f.W*f.H*5/4, f.W/2, f.H/2, 2)
}

// crop: the part of the picture at x, y (all numbers even).
func (f *Frame) crop(x, y, w, h int) *Frame {
	c := &Frame{W: w, H: h, At: f.At, YUV: make([]byte, 0, w*h*3/2)}
	f.planes(func(start, pw, _, div int) {
		for r := y / div; r < (y+h)/div; r++ {
			i := start + r*pw + x/div
			c.YUV = append(c.YUV, f.YUV[i:i+w/div]...)
		}
	})
	return c
}

// shrink: the picture at w × h (even, not larger than it is), each pixel the average of those it covers.
func (f *Frame) shrink(w, h int) *Frame {
	c := &Frame{W: w, H: h, At: f.At, YUV: make([]byte, 0, w*h*3/2)}
	f.planes(func(start, pw, ph, div int) {
		w, h := w/div, h/div
		for y := range h {
			y0, y1 := y*ph/h, (y+1)*ph/h
			for x := range w {
				x0, x1 := x*pw/w, (x+1)*pw/w
				sum := 0
				for r := y0; r < y1; r++ {
					for _, v := range f.YUV[start+r*pw+x0 : start+r*pw+x1] {
						sum += int(v)
					}
				}
				c.YUV = append(c.YUV, byte(sum/((y1-y0)*(x1-x0))))
			}
		}
	})
	return c
}

// detectDetail asks the AI about the camera's newest full-resolution picture in two halves. It returns the hits in f's
// size and that picture shrunk to it (for the thumbnail – the boxes fit this picture, not f). ok = false: there is no
// fresh picture, use f.
func detectDetail(base, cam string, f *Frame, labels map[string]string, minConf float64) (boxes []Box, pic *Frame, ok bool, err error) {
	key, at, ok := liveFor(cam, "main").keyFrame()
	if !ok || time.Since(at) > detailMaxAge {
		return nil, nil, false, nil
	}
	var parts [2]*Frame
	var where [2][4]int
	var bw, bh int
	err = pictures.still(key, detailWidth, func(big *Frame, _ picAnswer) {
		if bw, bh = big.W, big.H; bw < f.W || bh < f.H {
			return // nothing to gain
		}
		where = halves(bw, bh)
		for i, p := range where {
			parts[i] = big.crop(p[0], p[1], p[2], p[3])
		}
		pic = big.shrink(f.W, f.H)
		pic.At = f.At
	})
	if err != nil {
		if _, told := detailTold.LoadOrStore(cam, true); !told { // not once a second
			log.Printf("%s: the AI gets the small picture, the full-resolution one could not be unpacked: %v", cam, err)
		}
		return nil, nil, false, nil
	}
	detailTold.Delete(cam)
	if pic == nil {
		return nil, nil, false, nil
	}
	for i, p := range where {
		found, err := detect(base, parts[i], labels, minConf)
		if err != nil {
			return nil, nil, true, err
		}
		for _, b := range found {
			b.X1, b.X2 = (b.X1+p[0])*f.W/bw, (b.X2+p[0])*f.W/bw
			b.Y1, b.Y2 = (b.Y1+p[1])*f.H/bh, (b.Y2+p[1])*f.H/bh
			boxes = append(boxes, b)
		}
	}
	return mergeBoxes(boxes), pic, true, nil
}

// halves: two parts (x, y, w, h) of 60 % each along the longest side, so whatever stands in the middle is whole in one.
func halves(w, h int) [2][4]int {
	if w >= h {
		n := w * 3 / 10 * 2
		return [2][4]int{{0, 0, n, h}, {w - n, 0, n, h}}
	}
	n := h * 3 / 10 * 2
	return [2][4]int{{0, 0, w, n}, {0, h - n, w, n}}
}

// mergeBoxes: something seen in both halves counts once – the surest hit stays.
func mergeBoxes(l []Box) []Box {
	sort.SliceStable(l, func(i, j int) bool { return l[i].Conf > l[j].Conf })
	out := l[:0]
next:
	for _, b := range l {
		for _, o := range out {
			if o.Label == b.Label && (iou(o, b) > 0.5 || inside(o, b) > 0.75) {
				continue next
			}
		}
		out = append(out, b)
	}
	return out
}

// inside: how much of the smaller box the two have in common (0–1).
func inside(a, b Box) float64 {
	w, h := min(a.X2, b.X2)-max(a.X1, b.X1), min(a.Y2, b.Y2)-max(a.Y1, b.Y1)
	small := min((a.X2-a.X1)*(a.Y2-a.Y1), (b.X2-b.X1)*(b.Y2-b.Y1))
	if w <= 0 || h <= 0 || small <= 0 {
		return 0
	}
	return float64(w*h) / float64(small)
}
