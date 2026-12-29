package main

import (
	"encoding/binary"
	"time"
)

// MotionDetector compares small blocks (8×8 pixels) with a slowly updated background.
// Blocks that change almost all the time (a timestamp in the image, leaves in the wind) are masked automatically.
type MotionDetector struct {
	cfg      MotionConfig
	w, h     int
	bw, bh   int
	bg       []float32
	freq     []float32                           // how often the block has changed (moving average)
	params   func() (threshold, minArea float64) // read for every frame so settings take effect immediately
	ignore   func() []bool                       // blocks in areas to ignore (zones.go) – nil or a nil slice = none
	moved    []bool                              // the blocks that changed in the latest frame (for the zones)
	cur      []float32                           // the block means of the latest frame (reused for every frame)
	inited   int
	hits     int
	lastMove time.Time
}

const blk = 8

func newMotionDetector(w, h int, cfg MotionConfig, params func() (float64, float64)) *MotionDetector {
	bw, bh := w/blk, h/blk
	return &MotionDetector{cfg: cfg, params: params, w: w, h: h, bw: bw, bh: bh,
		bg: make([]float32, bw*bh), freq: make([]float32, bw*bh), moved: make([]bool, bw*bh),
		cur: make([]float32, bw*bh)}
}

// Moved: the blocks that changed in the latest frame (valid until the next Feed).
func (m *MotionDetector) Moved() []bool { return m.moved }

// blockMeans: the mean brightness of every 8×8 block of a w×h picture, written to cur. Eight pixels are added at a time (as four pairs in one 64-bit
// number) – exactly the same sums as adding them one by one, about six times faster. A row of eight pixels gives at
// most 2×255 per 16-bit lane, eight rows at most 4080, so the lanes never overflow.
func blockMeans(y []byte, w, h int, cur []float32) []float32 {
	const lo = 0x00ff00ff00ff00ff
	le := binary.LittleEndian
	bw, bh := w/blk, h/blk
	y = y[:bh*blk*w] // one bounds check here instead of one per row
	for by := 0; by < bh; by++ {
		out := cur[by*bw : (by+1)*bw]
		top := by * blk * w
		for bx := range out {
			p := top + bx*blk
			r0, r1, r2, r3 := le.Uint64(y[p:]), le.Uint64(y[p+w:]), le.Uint64(y[p+2*w:]), le.Uint64(y[p+3*w:])
			r4, r5, r6, r7 := le.Uint64(y[p+4*w:]), le.Uint64(y[p+5*w:]), le.Uint64(y[p+6*w:]), le.Uint64(y[p+7*w:])
			a := r0&lo + (r0>>8)&lo + r1&lo + (r1>>8)&lo + r2&lo + (r2>>8)&lo + r3&lo + (r3>>8)&lo +
				r4&lo + (r4>>8)&lo + r5&lo + (r5>>8)&lo + r6&lo + (r6>>8)&lo + r7&lo + (r7>>8)&lo
			out[bx] = float32((a*0x0001000100010001)>>48) / (blk * blk) // the four lanes added together
		}
	}
	return cur
}

// Feed takes the Y plane of a frame taken at now and answers whether there is motion (with a hold time of HoldSec).
func (m *MotionDetector) Feed(y []byte, now time.Time) bool {
	cur := blockMeans(y, m.w, m.h, m.cur)
	thr, minArea := m.cfg.Threshold, m.cfg.MinArea
	if m.params != nil {
		thr, minArea = m.params()
	}
	if m.inited < 3 {
		copy(m.bg, cur)
		m.inited++
		return false
	}
	var ign []bool
	if m.ignore != nil {
		ign = m.ignore()
	}
	changed, masked := 0, 0
	for i, v := range cur {
		m.moved[i] = false
		if ign != nil && ign[i] { // an area to ignore: not part of the motion detection at all
			masked++
			continue
		}
		d := v - m.bg[i]
		if d < 0 {
			d = -d
		}
		c := d > float32(thr)
		if c {
			m.freq[i] = m.freq[i]*0.98 + 0.02
		} else {
			m.freq[i] *= 0.98
		}
		if m.freq[i] > 0.4 {
			masked++
		} else if c {
			changed++
			m.moved[i] = true
		}
		// the background follows slowly (faster where there is no change)
		a := float32(0.05)
		if c {
			a = 0.01
		}
		m.bg[i] += (v - m.bg[i]) * a
	}
	total := len(cur) - masked
	if total <= 0 {
		total = 1
	}
	frac := float64(changed) / float64(total)
	if frac >= minArea && frac <= m.cfg.MaxArea {
		m.hits++
	} else {
		m.hits = 0
	}
	if frac > m.cfg.MaxArea { // light change (IR on/off, sun behind a cloud): reset the background
		copy(m.bg, cur)
	}
	if m.hits >= 2 {
		m.lastMove = now
	}
	return !m.lastMove.IsZero() && now.Sub(m.lastMove) < time.Duration(m.cfg.HoldSec)*time.Second
}
