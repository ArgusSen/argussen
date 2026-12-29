package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Fragmented MP4 for the browser's MediaSource: an init segment, then one fragment (moof + mdat) per picture or sound.

var be = binary.BigEndian

func box(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	b := append(be.AppendUint32(make([]byte, 0, n), uint32(n)), typ...)
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

// words: 32-bit numbers, big endian.
func words(v ...uint32) (b []byte) {
	for _, x := range v {
		b = be.AppendUint32(b, x)
	}
	return b
}

var startCode = []byte{0, 0, 1}

// nals calls fn for every NAL unit in a picture with start codes.
func nals(d []byte, fn func(nal []byte)) {
	i := bytes.Index(d, startCode)
	for i >= 0 {
		d = d[i+3:]
		i = bytes.Index(d, startCode)
		n := d
		if i >= 0 {
			n = d[:i]
		}
		if n = bytes.TrimRight(n, "\x00"); len(n) > 0 { // the first 0 of a 4-byte start code, or padding
			fn(n)
		}
	}
}

func nalType(d []byte, hevc bool) int {
	i := bytes.Index(d[:min(len(d), 64)], startCode)
	if i < 0 || i+3 >= len(d) {
		return -1
	}
	return typeOf(d[i+3:], hevc)
}

func typeOf(nal []byte, hevc bool) int {
	if hevc {
		return int(nal[0]>>1) & 63
	}
	return int(nal[0]) & 31
}

// MP4Init makes the init segment and the codec string for MediaSource. key: a key frame (it holds the parameter sets).
// sound: some of the stream's sound, or nil.
func MP4Init(key Packet, w, h int, sound []byte) ([]byte, string, error) {
	sets := map[int][]byte{}
	nals(key.Data, func(n []byte) {
		if t := typeOf(n, key.HEVC); sets[t] == nil {
			sets[t] = n
		}
	})
	var entry []byte
	var codec string
	if key.HEVC {
		vps, sps, pps := sets[32], unescape(sets[33]), sets[34]
		if vps == nil || pps == nil || len(sps) < 15 {
			return nil, "", errors.New("no parameter sets in the key frame")
		}
		depth := byte(0) // shortcut: 4:2:0 and 8 bits (10 for the profile Main 10); read them from the SPS if a camera with 4:2:2 will not play
		if sps[3]&31 == 2 {
			depth = 2
		}
		c := append([]byte{1}, sps[3:15]...)
		c = append(c, 0xf0, 0, 0xfc, 0xfd, 0xf8|depth, 0xf8|depth, 0, 0, (sps[2]>>1&7+1)<<3|sps[2]&1<<2|3, 3)
		for i, n := range [][]byte{vps, sets[33], pps} {
			c = append(be.AppendUint16(append(c, 0x80|byte(32+i), 0, 1), uint16(len(n))), n...)
		}
		entry, codec = sampleEntry("hev1", w, h, box("hvcC", c)), hevcCodec(sps[3:15])
	} else {
		sps, pps := sets[7], sets[8]
		if len(sps) < 4 || pps == nil {
			return nil, "", errors.New("no parameter sets in the key frame")
		}
		c := append(be.AppendUint16([]byte{1, sps[1], sps[2], sps[3], 0xff, 0xe1}, uint16(len(sps))), sps...)
		c = append(be.AppendUint16(append(c, 1), uint16(len(pps))), pps...)
		entry, codec = sampleEntry("avc1", w, h, box("avcC", c)), fmt.Sprintf("avc1.%02x%02x%02x", sps[1], sps[2], sps[3])
	}
	matrix := words(1<<16, 0, 0, 0, 1<<16, 0, 0, 0, 1<<30)
	track := func(id uint32, handler string, w, h int, media, entry []byte) []byte {
		volume := uint32(0)
		if id == 2 {
			volume = 1 << 24
		}
		return box("trak",
			box("tkhd", words(3, 0, 0, id, 0, 0, 0, 0, 0, volume), matrix, words(uint32(w)<<16, uint32(h)<<16)),
			box("mdia",
				box("mdhd", words(0, 0, 0, 90000, 0, 0x55c4<<16)),
				box("hdlr", words(0, 0), []byte(handler), make([]byte, 13)),
				box("minf", media,
					box("dinf", box("dref", words(0, 1), box("url ", words(1)))),
					box("stbl", box("stsd", words(0, 1), entry), box("stts", words(0, 0)), box("stsc", words(0, 0)),
						box("stsz", words(0, 0, 0)), box("stco", words(0, 0))))))
	}
	tracks := track(1, "vide", w, h, box("vmhd", words(1, 0, 0)), entry)
	ends := box("trex", words(0, 1, 1, 0, 0, 0))
	if ValidADTS(sound) {
		freq, channels := sound[2]>>2&15, sound[2]&1<<2|sound[3]>>6
		profile := sound[2]>>6 + 1
		setup := []byte{profile<<3 | freq>>1, freq<<7 | channels<<3}
		tag := func(t byte, parts ...[]byte) []byte {
			b := bytes.Join(parts, nil)
			return append([]byte{t, 0x80, 0x80, 0x80, byte(len(b))}, b...)
		}
		esds := box("esds", words(0), tag(3, []byte{0, 2, 0},
			tag(4, []byte{0x40, 0x15, 0, 0, 0}, words(0, 0), tag(5, setup)), tag(6, []byte{2})))
		snd := box("mp4a", words(0, 1, 0, 0, uint32(channels)<<16|16, 0, uint32(adtsRates[freq])<<16), esds)
		tracks = append(tracks, track(2, "soun", 0, 0, box("smhd", words(0, 0)), snd)...)
		ends = append(ends, box("trex", words(0, 2, 1, 0, 0, 0))...)
		codec += fmt.Sprintf(",mp4a.40.%d", profile)
	}
	return append(box("ftyp", []byte("iso5"), words(512), []byte("iso5iso6mp41")),
		box("moov", box("mvhd", words(0, 0, 0, 90000, 0, 1<<16, 1<<24, 0, 0), matrix, make([]byte, 24), words(3)), tracks, box("mvex", ends))...), codec, nil
}

func sampleEntry(typ string, w, h int, config []byte) []byte {
	return box(typ, words(0, 1, 0, 0, 0, 0, uint32(w)<<16|uint32(h), 72<<16, 72<<16, 0, 1<<16), make([]byte, 30), words(24<<16|0xffff), config)
}

// unescape takes out the 3 in 0 0 3 (put in so the content never looks like a start code).
func unescape(n []byte) []byte { return bytes.ReplaceAll(n, []byte{0, 0, 3}, []byte{0, 0}) }

// hevcCodec: "hev1.1.6.L150.B0" from the profile, tier and level in the SPS.
func hevcCodec(p []byte) string {
	tier := "L"
	if p[0]&0x20 != 0 {
		tier = "H"
	}
	compat, rev := be.Uint32(p[1:5]), uint32(0) // the compatibility flags in reverse bit order
	for b := range 32 {
		rev |= compat >> b & 1 << (31 - b)
	}
	s := fmt.Sprintf("hev1.%s%d.%X.%s%d", []string{"", "A", "B", "C"}[p[0]>>6], p[0]&31, rev, tier, p[11])
	for _, x := range bytes.TrimRight(p[5:11], "\x00") {
		s += "." + strings.ToUpper(fmt.Sprintf("%x", x))
	}
	return s
}

// MP4Fragment packs a picture (dur = how long it is shown) or sound as one fragment.
func MP4Fragment(p Packet, seq uint32, dur int64) []byte {
	const videoFlags, keyFlags = 0x01010000, 0x02000000
	id, flags := uint32(1), uint32(videoFlags)
	var samples []byte // length, size, flags, PTS−DTS of each
	size := 0
	if p.Audio {
		id = 2
		adtsFrames(p.Data, func(raw []byte, dur int64) {
			samples = append(samples, words(uint32(dur), uint32(len(raw)), keyFlags, 0)...)
			size += len(raw)
		})
	} else {
		if p.Key {
			flags = keyFlags
		}
		nals(p.Data, func(n []byte) { size += 4 + len(n) })
		samples = words(uint32(dur), uint32(size), flags, uint32(p.PTS-p.DTS))
	}
	const head = 8 + 16 + 8 + 16 + 20 + 20 // up to the samples: moof, mfhd, traf, tfhd, tfdt, trun
	b := make([]byte, 0, head+len(samples)+8+size)
	b = append(append(b, words(uint32(head+len(samples)))...), "moof"...)
	b = append(b, box("mfhd", words(0, seq))...)
	b = append(append(b, words(uint32(head+len(samples)-24))...), "traf"...)
	b = append(b, box("tfhd", words(0x020000, id))...)
	b = append(b, box("tfdt", words(1<<24, uint32(p.DTS>>32), uint32(p.DTS)))...)
	b = append(append(b, words(uint32(20+len(samples)))...), "trun"...)
	b = append(b, words(1<<24|0xf01, uint32(len(samples)/16), uint32(head+len(samples)+8))...)
	b = append(b, samples...)
	b = append(append(b, words(uint32(8+size))...), "mdat"...)
	if p.Audio {
		adtsFrames(p.Data, func(raw []byte, _ int64) { b = append(b, raw...) })
	} else {
		nals(p.Data, func(n []byte) { b = append(be.AppendUint32(b, uint32(len(n))), n...) })
	}
	return b
}
