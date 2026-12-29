package main

import (
	"math/rand"
	"testing"
	"time"
)

// refBlockMeans is the block sum from before 1.2.2 (one pixel at a time) – the new one must give exactly the same.
func refBlockMeans(y []byte, w, bw, bh int) []float32 {
	cur := make([]float32, bw*bh)
	for by := 0; by < bh; by++ {
		for bx := 0; bx < bw; bx++ {
			sum := 0
			for yy := 0; yy < blk; yy++ {
				row := (by*blk+yy)*w + bx*blk
				for xx := 0; xx < blk; xx++ {
					sum += int(y[row+xx])
				}
			}
			cur[by*bw+bx] = float32(sum) / (blk * blk)
		}
	}
	return cur
}

func TestBlockMeansSameAsBefore(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	// the sub stream sizes seen in practice, a portrait one, a panorama and sizes that are not a multiple of 8
	for _, sz := range [][2]int{{640, 480}, {640, 360}, {480, 640}, {896, 512}, {1280, 720}, {1536, 432}, {642, 482}, {13, 9}} {
		w, h := sz[0], sz[1]
		m := newMotionDetector(w, h, MotionConfig{}, nil)
		for _, fill := range []string{"random", "white", "black", "stripes"} {
			y := make([]byte, w*h)
			for i := range y {
				switch fill {
				case "random":
					y[i] = byte(rng.Intn(256))
				case "white":
					y[i] = 255 // the largest sums: the 16-bit lanes must not overflow
				case "stripes":
					y[i] = byte((i % 7) * 40)
				}
			}
			got, want := blockMeans(y, m.w, m.h, m.cur), refBlockMeans(y, w, m.bw, m.bh)
			if len(got) != len(want) {
				t.Fatalf("%dx%d: %d blocks, want %d", w, h, len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("%dx%d %s: block %d = %v, want %v", w, h, fill, i, got[i], want[i])
				}
			}
		}
	}
}

func benchFrame() []byte {
	rng := rand.New(rand.NewSource(2))
	y := make([]byte, 640*480)
	for i := range y {
		y[i] = byte(rng.Intn(256))
	}
	return y
}

func BenchmarkBlockMeansBefore(b *testing.B) {
	y := benchFrame()
	for i := 0; i < b.N; i++ {
		refBlockMeans(y, 640, 80, 60)
	}
}

func BenchmarkBlockMeans(b *testing.B) {
	y := benchFrame()
	m := newMotionDetector(640, 480, MotionConfig{}, nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		blockMeans(y, m.w, m.h, m.cur)
	}
}

func BenchmarkMotionFeed(b *testing.B) {
	a, c := benchFrame(), benchFrame()
	for i := range c {
		c[i] ^= byte(i % 3) // a little different, as two frames in a row
	}
	m := newMotionDetector(640, 480, MotionConfig{Threshold: 12, MinArea: 0.01, MaxArea: 0.5, HoldSec: 8}, nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			m.Feed(a, time.Now())
		} else {
			m.Feed(c, time.Now())
		}
	}
}
