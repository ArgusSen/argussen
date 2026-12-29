package main

/*
#include "scale.h"
*/
import "C"

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"math"
)

const maxPixels = 50_000_000 // larger pictures are refused before they are decoded

// scaler turns a picture into the numbers the model wants. The working memory is used again for the next picture.
type scaler struct {
	filters map[[2]int]*filter
	line    []float32
}

// load turns p into w×h (the proportions are not kept: the models were trained that way). dst gets red, green and blue
// as 0–1, one plane after the other.
//
// Brightness and colour are stretched separately, straight from the picture's own planes (the colour planes are often
// half size), and only turned into RGB at the end – that is less work than doing it at full size first.
func (s *scaler) load(p *image.YCbCr, dst []float32, w, h int) {
	n := w * h
	cw, ch := chromaSize(p)
	s.stretch(p.Y, p.YStride, p.Rect.Dx(), p.Rect.Dy(), dst[:n], w, h)
	s.stretch(p.Cb, p.CStride, cw, ch, dst[n:2*n], w, h)
	s.stretch(p.Cr, p.CStride, cw, ch, dst[2*n:3*n], w, h)
	C.to_rgb((*C.float)(&dst[0]), (*C.float)(&dst[n]), (*C.float)(&dst[2*n]), C.size_t(n))
}

func decodeJPEG(jpg []byte) (*image.YCbCr, error) {
	c, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if err != nil {
		return nil, err
	}
	if c.Width < 1 || c.Height < 1 || c.Width*c.Height > maxPixels {
		return nil, fmt.Errorf("a picture of %d×%d cannot be used", c.Width, c.Height)
	}
	img, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		return nil, err
	}
	switch p := img.(type) {
	case *image.YCbCr:
		return p, nil
	case *image.Gray: // no colour = the middle of the colour planes
		grey := bytes.Repeat([]byte{128}, (c.Width+3)/4*((c.Height+1)/2))
		return &image.YCbCr{Y: p.Pix, Cb: grey, Cr: grey, YStride: p.Stride, CStride: (c.Width + 3) / 4,
			SubsampleRatio: image.YCbCrSubsampleRatio410, Rect: p.Rect}, nil
	}
	return nil, fmt.Errorf("this kind of JPEG (%T) is not supported", img)
}

// rawPicture: a video picture as ffmpeg's yuv420p: brightness, then the two colour planes at half size.
func rawPicture(b []byte, w, h int) (*image.YCbCr, error) {
	if w < 2 || h < 2 || w%2 != 0 || h%2 != 0 || w > maxPixels || h > maxPixels || w*h > maxPixels || len(b) != w*h*3/2 {
		return nil, fmt.Errorf("%d bytes are not a yuv420p picture of %d×%d", len(b), w, h)
	}
	n := w * h
	return &image.YCbCr{Y: b[:n], Cb: b[n : n*5/4], Cr: b[n*5/4:], YStride: w, CStride: w / 2,
		SubsampleRatio: image.YCbCrSubsampleRatio420, Rect: image.Rect(0, 0, w, h)}, nil
}

func chromaSize(p *image.YCbCr) (int, int) {
	w, h := p.Rect.Dx(), p.Rect.Dy()
	switch p.SubsampleRatio {
	case image.YCbCrSubsampleRatio422:
		return (w + 1) / 2, h
	case image.YCbCrSubsampleRatio420:
		return (w + 1) / 2, (h + 1) / 2
	case image.YCbCrSubsampleRatio440:
		return w, (h + 1) / 2
	case image.YCbCrSubsampleRatio411:
		return (w + 3) / 4, h
	case image.YCbCrSubsampleRatio410:
		return (w + 3) / 4, (h + 1) / 2
	}
	return w, h
}

// filter: which source pixels, and how much of each, make up each target pixel along one direction.
type filter struct {
	first  []C.int32_t
	taps   int
	weight []float32 // taps per target pixel
}

// newFilter: Lanczos with 3 lobes, widened when shrinking so no pixel is skipped.
func newFilter(from, to int) *filter {
	scale := float64(from) / float64(to)
	wide := max(scale, 1)
	f := &filter{first: make([]C.int32_t, to), taps: min((int(math.Ceil(3*wide))*2+8)/8*8, from)} // whole SIMD registers
	f.weight = make([]float32, to*f.taps)
	for i := range to {
		centre := (float64(i) + 0.5) * scale
		first := min(max(int(math.Floor(centre-3*wide)), 0), from-f.taps)
		f.first[i] = C.int32_t(first)
		w, sum := make([]float64, f.taps), 0.0
		for k := range w {
			w[k] = lanczos3((float64(first+k) + 0.5 - centre) / wide)
			sum += w[k]
		}
		for k := range w {
			f.weight[i*f.taps+k] = float32(w[k] / sum)
		}
	}
	return f
}

func lanczos3(x float64) float64 {
	if x == 0 {
		return 1
	}
	if math.Abs(x) >= 3 {
		return 0
	}
	x *= math.Pi
	return 3 * math.Sin(x) * math.Sin(x/3) / (x * x)
}

func (s *scaler) filter(from, to int) *filter {
	k := [2]int{from, to}
	f := s.filters[k]
	if f == nil {
		if s.filters == nil || len(s.filters) > 32 { // a few cameras' sizes; never grows without end
			s.filters = map[[2]int]*filter{}
		}
		f = newFilter(from, to)
		s.filters[k] = f
	}
	return f
}

// stretch scales one plane (scale.c).
func (s *scaler) stretch(src []byte, stride, sw, sh int, dst []float32, w, h int) {
	fx, fy := s.filter(sw, w), s.filter(sh, h)
	if len(s.line) < sw {
		s.line = make([]float32, sw)
	}
	_ = src[(sh-1)*stride+sw-1] // the C code does not check
	C.stretch((*C.uint8_t)(&src[0]), C.size_t(stride), C.int(sw), &fx.first[0], (*C.float)(&fx.weight[0]), C.int(fx.taps),
		&fy.first[0], (*C.float)(&fy.weight[0]), C.int(fy.taps), (*C.float)(&s.line[0]), (*C.float)(&dst[0]), C.int(w), C.int(h))
}
