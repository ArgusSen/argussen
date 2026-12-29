package media

import (
	"bytes"
	"math/bits"
)

// InOrder tells players that the pictures of an H.264 stream are shown in the order they come. Reolink's cameras send
// them so, but do not say it, and then a decoder in the graphics card must keep up to 16 pictures back to sort them
// (Chrome on Windows: 0.7 s) – in the fast live view, which is less than that behind, most of them are then too late.
// d: a key frame with start codes. Only for a stream without pictures out of order. Whatever is not understood stays as it is.
func InOrder(d []byte) []byte {
	i := bytes.Index(d, startCode)
	for i >= 0 && i+4 < len(d) && d[i+3]&31 != 7 {
		n := bytes.Index(d[i+3:], startCode)
		if n < 0 {
			return d
		}
		i += 3 + n
	}
	if i < 0 || i+4 >= len(d) {
		return d
	}
	i += 3
	end := bytes.Index(d[i:], startCode)
	if end < 0 {
		return d
	}
	sps := spsInOrder(bytes.TrimRight(d[i:i+end], "\x00"))
	if sps == nil {
		return d
	}
	out := make([]byte, 0, len(d)+16)
	return append(append(append(out, d[:i]...), sps...), d[i+end:]...)
}

// bitReader: numbers as an SPS has them. It gives zeros after the end.
type bitReader struct {
	b []byte
	n int
}

func (r *bitReader) u(n int) (v uint32) {
	for ; n > 0; n-- {
		v <<= 1
		if r.n>>3 < len(r.b) {
			v |= uint32(r.b[r.n>>3]>>(7-r.n&7)) & 1
		}
		r.n++
	}
	return v
}

func (r *bitReader) ue() uint32 {
	z := 0
	for r.u(1) == 0 && z < 32 {
		z++
	}
	return 1<<z - 1 + r.u(z)
}

// spsInOrder: the SPS with "no picture is out of order" (bitstream_restriction in the VUI) added; nil if it has a VUI
// already (none of the cameras seen so far) or is not understood.
func spsInOrder(nal []byte) []byte {
	b := unescape(nal)
	r := &bitReader{b: b, n: 8}
	profile := r.u(8)
	r.u(16) // constraints, level
	r.ue()  // id
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128:
		if r.ue() == 3 { // the colours
			r.u(1)
		}
		r.ue() // bits
		r.ue()
		if r.u(1); r.u(1) == 1 { // scaling lists
			return nil
		}
	}
	r.ue()          // frame number length
	switch r.ue() { // how the order is written
	case 0:
		r.ue()
	case 1:
		r.u(1)
		r.ue()
		r.ue()
		for n := r.ue(); n > 0 && n < 256; n-- {
			r.ue()
		}
	}
	refs := r.ue()
	r.u(1)
	r.ue() // width, height
	r.ue()
	if r.u(1) == 0 { // not only whole pictures
		r.u(1)
	}
	r.u(1)
	if r.u(1) == 1 { // cropped
		for range 4 {
			r.ue()
		}
	}
	at := r.n
	// what must be left: no VUI, the closing 1 and zeros
	if refs > 16 || at+1 >= len(b)*8 || r.u(1) != 0 || r.u(1) != 1 || r.u(len(b)*8-r.n) != 0 {
		return nil
	}
	w := append([]byte(nil), b[:at>>3+1]...)
	w[at>>3] &= ^byte(0xff >> (at & 7)) // cleared from the VUI flag on
	n := at
	put := func(v uint32, count int) {
		for count--; count >= 0; count-- {
			if n>>3 == len(w) {
				w = append(w, 0)
			}
			w[n>>3] |= byte(v>>count&1) << (7 - n&7)
			n++
		}
	}
	ue := func(v uint32) { put(v+1, 2*bits.Len32(v+1)-1) }
	put(1, 1)                                           // there is a VUI,
	put(0, 8)                                           // with nothing in it
	put(0b11, 2)                                        // but the restriction; motion may point outside the picture
	for _, v := range []uint32{0, 0, 16, 16, 0, refs} { // no limits; pictures out of order: 0; pictures kept: as many as are referred to
		ue(v)
	}
	put(1, 1)
	// never something that looks like a start code
	out, zeros := make([]byte, 0, len(w)+4), 0
	for _, x := range w {
		if zeros == 2 && x <= 3 {
			out, zeros = append(out, 3), 0
		}
		if out = append(out, x); x == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}
