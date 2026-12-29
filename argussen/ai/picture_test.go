package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"
)

func testJPEG(w, h int, at func(x, y int) color.Color) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, at(x, y))
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, m, &jpeg.Options{Quality: 95})
	return b.Bytes()
}

func BenchmarkLoad(b *testing.B) {
	jpg := testJPEG(640, 480, func(x, y int) color.Color { return color.RGBA{uint8(x), uint8(y * 3), uint8(x * y / 50), 255} })
	dst := make([]float32, 3*384*384)
	var s scaler
	b.Run("decode", func(b *testing.B) {
		for b.Loop() {
			jpeg.Decode(bytes.NewReader(jpg))
		}
	})
	b.Run("scale", func(b *testing.B) {
		p, _ := decodeJPEG(jpg)
		for b.Loop() {
			s.load(p, dst, 384, 384)
		}
	})
	b.Run("load", func(b *testing.B) {
		for b.Loop() {
			p, _ := decodeJPEG(jpg)
			s.load(p, dst, 384, 384)
		}
	})
}

// The colours and the places in the picture must survive the way to the model, also when it is stretched.
func TestLoadKeepsColoursAndPlaces(t *testing.T) {
	// left half red, right half blue, the lowest quarter white
	jpg := testJPEG(641, 483, func(x, y int) color.Color {
		switch {
		case y >= 362:
			return color.White
		case x < 320:
			return color.RGBA{255, 0, 0, 255}
		}
		return color.RGBA{0, 0, 255, 255}
	})
	const w, h = 384, 384
	dst := make([]float32, 3*w*h)
	var s scaler
	p, err := decodeJPEG(jpg)
	if err != nil || p.Rect.Dx() != 641 || p.Rect.Dy() != 483 {
		t.Fatal(p, err)
	}
	s.load(p, dst, w, h)
	for _, c := range []struct {
		x, y int
		want [3]float64
	}{{0, 0, [3]float64{1, 0, 0}}, {170, 270, [3]float64{1, 0, 0}}, {215, 270, [3]float64{0, 0, 1}}, {383, 0, [3]float64{0, 0, 1}}, {10, 310, [3]float64{1, 1, 1}}, {383, 383, [3]float64{1, 1, 1}}} {
		for k, want := range c.want {
			if got := float64(dst[k*w*h+c.y*w+c.x]); math.Abs(got-want) > 0.03 {
				t.Errorf("(%d,%d) colour %d: %.2f, want %.2f", c.x, c.y, k, got, want)
			}
		}
	}
}

// Every kind of picture: a filter of any size stays inside the picture, and an even grey stays the same grey.
func TestLoadSizes(t *testing.T) {
	const w, h = 24, 16
	dst := make([]float32, 3*w*h)
	var s scaler
	grey := image.NewGray(image.Rect(0, 0, 9, 7))
	for i := range grey.Pix {
		grey.Pix[i] = 51
	}
	var b bytes.Buffer
	jpeg.Encode(&b, grey, nil)
	one, err := decodeJPEG(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	pictures := []*image.YCbCr{one}
	for _, size := range [][2]int{{1, 1}, {3, 2}, {64, 48}, {641, 30}} {
		for r := image.YCbCrSubsampleRatio444; r <= image.YCbCrSubsampleRatio410; r++ {
			p := image.NewYCbCr(image.Rect(0, 0, size[0], size[1]), r)
			for i := range p.Y {
				p.Y[i] = 51
			}
			for i := range p.Cb {
				p.Cb[i], p.Cr[i] = 128, 128
			}
			pictures = append(pictures, p)
		}
	}
	for _, p := range pictures {
		s.load(p, dst, w, h)
		for i, v := range dst {
			if math.Abs(float64(v)-0.2) > 0.005 {
				t.Fatalf("%v %v: number %d is %v, want 0.2", p.Rect, p.SubsampleRatio, i, v)
			}
		}
	}
}
