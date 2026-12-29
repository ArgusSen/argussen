// Package media packs and unpacks the cameras' video and sound without decoding it: MPEG-TS (the recordings, HLS, and
// what ffmpeg hands over from RTSP cameras) and fragmented MP4 (the fast live view).
package media

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// Packet is one picture (H.264/H.265 with start codes) or one or more AAC frames (with ADTS headers). Nobody changes
// Data after the packet is made, so it can be shared.
type Packet struct {
	Audio, Key bool
	HEVC       bool
	PTS, DTS   int64 // 90 kHz; equal unless the camera sends pictures out of order (B-frames)
	Data       []byte
}

// At: the packet with the time t.
func (p Packet) At(t int64) Packet { p.PTS, p.DTS = t, t; return p }

// TSMuxer packs packets in MPEG-TS. One program: the video and, if Audio is set, the sound.
type TSMuxer struct {
	Audio bool
	cc    map[uint16]byte
}

const (
	pidPMT   = 0x1000
	pidVideo = 0x100
	pidAudio = 0x101
)

// Append adds the packet to dst, with shift added to its times.
func (m *TSMuxer) Append(dst []byte, p Packet, shift int64) []byte {
	pts, dts := p.PTS+shift, p.DTS+shift
	if p.Audio {
		if !m.Audio || len(p.Data) > 65000 { // the length field has 16 bits
			return dst
		}
		return m.pes(dst, pidAudio, pesHeader(0xc0, pts, pts, len(p.Data)), p.Data, nil)
	}
	if p.Key {
		dst = m.psi(dst, p.HEVC)
	}
	head := pesHeader(0xe0, pts, dts, 0)
	// players (Apple's above all) want an access unit delimiter in front of every picture; the cameras send none
	if first := nalType(p.Data, p.HEVC); !p.HEVC && first != 9 {
		head = append(head, 0, 0, 0, 1, 9, 0xf0)
	} else if p.HEVC && first != 35 {
		head = append(head, 0, 0, 0, 1, 0x46, 1, 0x50)
	}
	// the first TS packet has the clock (slightly before the picture) and "random access" at key frames
	pcr := dts - 4500
	flags := byte(0x10)
	if p.Key {
		flags |= 0x40
	}
	return m.pes(dst, pidVideo, head, p.Data, []byte{flags, byte(pcr >> 25), byte(pcr >> 17), byte(pcr >> 9), byte(pcr >> 1), byte(pcr<<7) | 0x7e, 0})
}

// pesHeader: sid 0xe0 = video, 0xc0 = sound. The length (size) may only be left open for video.
func pesHeader(sid byte, pts, dts int64, size int) []byte {
	stamp := func(mark byte, t int64) []byte {
		return []byte{mark | byte(t>>29)&0x0e | 1, byte(t >> 22), byte(t>>14) | 1, byte(t >> 7), byte(t<<1) | 1}
	}
	flags, times := byte(0x80), stamp(0x20, pts)
	if dts != pts {
		flags, times = 0xc0, append(stamp(0x30, pts), stamp(0x10, dts)...)
	}
	if size > 0 {
		size += 3 + len(times)
	}
	return append([]byte{0, 0, 1, sid, byte(size >> 8), byte(size), 0x80, flags, byte(len(times))}, times...)
}

// pes cuts head+data into TS packets; af (the adaptation field, or nil) goes in the first one.
func (m *TSMuxer) pes(dst []byte, pid uint16, head, data, af []byte) []byte {
	if m.cc == nil {
		m.cc = map[uint16]byte{}
	}
	cc := m.cc[pid]
	for start := byte(0x40); start != 0 || len(head)+len(data) > 0; start = 0 {
		space := 184
		if af != nil {
			space -= 1 + len(af)
		}
		stuff := max(0, space-len(head)-len(data)) // the last packet is filled up in the adaptation field
		ctrl := byte(0x10)
		if af != nil || stuff > 0 {
			ctrl = 0x30
		}
		dst = append(dst, 0x47, start|byte(pid>>8)&0x1f, byte(pid), ctrl|cc)
		cc = (cc + 1) & 15
		end := len(dst) + 184
		if af != nil {
			dst = append(append(dst, byte(len(af)+stuff)), af...)
		} else if stuff > 0 {
			dst = append(dst, byte(stuff-1))
			if stuff--; stuff > 0 {
				dst = append(dst, 0)
				stuff--
			}
		}
		for ; stuff > 0; stuff-- {
			dst = append(dst, 0xff)
		}
		n := min(end-len(dst), len(head))
		dst, head = append(dst, head[:n]...), head[n:]
		n = min(end-len(dst), len(data))
		dst, data = append(dst, data[:n]...), data[n:]
		af = nil
	}
	m.cc[pid] = cc
	return dst
}

func section(sec []byte) []byte {
	crc := crc32mpeg(sec)
	sec = append(sec, byte(crc>>24), byte(crc>>16), byte(crc>>8), byte(crc))
	return append(append([]byte{0}, sec...), bytes.Repeat([]byte{0xff}, 183-len(sec))...) // 0: the pointer field
}

// psi: the tables that say what the stream has (in front of every key frame, so a file can start at any of them).
func (m *TSMuxer) psi(dst []byte, hevc bool) []byte {
	dst = m.pes(dst, 0, section([]byte{0x00, 0xb0, 0x0d, 0x00, 0x01, 0xc1, 0x00, 0x00, 0x00, 0x01, 0xe0 | byte(pidPMT>>8), byte(pidPMT & 0xff)}), nil, nil)
	st := byte(0x1b) // H.264
	if hevc {
		st = 0x24
	}
	pmt := []byte{0x02, 0xb0, 0x12, 0x00, 0x01, 0xc1, 0x00, 0x00,
		0xe0 | byte(pidVideo>>8), byte(pidVideo & 0xff), 0xf0, 0x00,
		st, 0xe0 | byte(pidVideo>>8), byte(pidVideo & 0xff), 0xf0, 0x00}
	if m.Audio { // AAC with ADTS headers
		pmt[2] += 5
		pmt = append(pmt, 0x0f, 0xe0|byte(pidAudio>>8), byte(pidAudio&0xff), 0xf0, 0x00)
	}
	return m.pes(dst, pidPMT, section(pmt), nil, nil)
}

var crcTab = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return
}()

func crc32mpeg(b []byte) uint32 {
	c := uint32(0xffffffff)
	for _, x := range b {
		c = c<<8 ^ crcTab[byte(c>>24)^x]
	}
	return c
}

// ReadTS reads the MPEG-TS that ffmpeg writes (one program, one picture per PES packet) until it ends, and calls fn for
// every packet. A picture is complete when the next one begins, so it comes one picture late.
func ReadTS(r io.Reader, fn func(Packet)) error {
	type track struct {
		Packet
		on   bool
		last int64 // the last DTS, for the clock that starts again every 26.5 hours
	}
	tracks := map[uint16]*track{}
	flush := func(t *track) {
		h := t.Data
		if !t.on || len(h) < 9 || h[0] != 0 || h[1] != 0 || h[2] != 1 || len(h) < 9+int(h[8]) || h[7]&0x80 != 0 && h[8] < 5 || h[7]&0x40 != 0 && h[8] < 10 {
			return
		}
		at := func(b []byte) int64 {
			v := int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
			return v + (t.last-v+1<<32)>>33<<33 // the turn of the clock nearest to the last time
		}
		p := t.Packet
		if h[7]&0x80 == 0 {
			return // no time: ffmpeg always writes one
		}
		p.PTS = at(h[9:])
		p.DTS = p.PTS
		if h[7]&0x40 != 0 {
			p.DTS = at(h[14:])
		}
		t.last = p.DTS
		if p.Data = h[9+int(h[8]):]; len(p.Data) > 0 {
			fn(p)
		}
	}
	defer func() {
		for _, t := range tracks {
			flush(t)
		}
	}()
	br := bufio.NewReaderSize(r, 64<<10)
	var b [188]byte
	pmt := -1
	for {
		if _, err := io.ReadFull(br, b[:]); err != nil {
			if err == io.EOF {
				err = nil
			}
			return err
		}
		if b[0] != 0x47 {
			return errors.New("ffmpeg's stream is out of step")
		}
		pid, start, key := uint16(b[1]&0x1f)<<8|uint16(b[2]), b[1]&0x40 != 0, false
		p := b[4:]
		if b[3]&0x20 != 0 {
			n := int(p[0])
			if n >= len(p) {
				continue
			}
			key = n > 0 && p[1]&0x40 != 0
			p = p[1+n:]
		}
		if b[3]&0x10 == 0 {
			continue
		}
		if t := tracks[pid]; t != nil {
			if start {
				flush(t)
				t.Data, t.on, t.Key = make([]byte, 0, len(t.Data)+len(t.Data)/8), true, key && !t.Audio
			}
			if t.on {
				t.Data = append(t.Data, p...)
			}
			if len(t.Data) > 16<<20 {
				return errors.New("a picture in the stream never ends")
			}
			continue
		}
		if !start || len(p) < 1+int(p[0])+12 || pid != 0 && int(pid) != pmt {
			continue
		}
		sec := p[1+int(p[0]):]
		end := min((int(sec[1]&15)<<8|int(sec[2]))-1, len(sec)) // without the check sum
		if pid == 0 {
			pmt = int(sec[10]&0x1f)<<8 | int(sec[11])
			continue
		}
		for i := 12 + (int(sec[10]&15)<<8 | int(sec[11])); i+5 <= end; i += 5 + (int(sec[i+3]&15)<<8 | int(sec[i+4])) {
			pid := uint16(sec[i+1]&0x1f)<<8 | uint16(sec[i+2])
			if typ := sec[i]; tracks[pid] == nil && (typ == 0x1b || typ == 0x24 || typ == 0x0f) { // the tables come again and again
				tracks[pid] = &track{Packet: Packet{Audio: typ == 0x0f, HEVC: typ == 0x24}}
			}
		}
	}
}
