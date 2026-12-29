package main

import (
	"io"
	"os"
	"sync"
)

// A playlist must have the same tracks all the way: players (hls.js, the device's own) stop where minutes with sound
// meet minutes without (sound switched on or off, or a camera that sent none for a while). sameTracks cuts the list
// at the first such change; the app plays on from there with a new playlist.
func sameTracks(segs []seg) []seg {
	first := -1
	for i, sg := range segs {
		a := tsAudio(store.Find("rec/" + sg.path))
		if a < 0 {
			continue // unreadable: assume the same
		}
		if first < 0 {
			first = a
		} else if a != first {
			return segs[:i]
		}
	}
	return segs
}

// soundUsed: the camera has recorded with sound at some time – only then are the minute files checked (no extra reads
// on the storage for the many who never switch sound on).
func (s *Server) soundUsed(id string) bool { return s.ev.settings.GetKV("sound_used:"+id) != "" }

var tsAudioCache = struct {
	sync.Mutex
	m map[string]int
}{m: map[string]int{}}

// tsAudio: 1 = the MPEG-TS file has a sound track, 0 = not, -1 = unknown. Read from the PMT at the start of the file
// (ffmpeg writes PAT and PMT first in every minute file, and they never change) and remembered.
func tsAudio(path string) int {
	tsAudioCache.Lock()
	a, ok := tsAudioCache.m[path]
	tsAudioCache.Unlock()
	if ok {
		return a
	}
	f, err := os.Open(path)
	if err != nil {
		return -1
	}
	buf := make([]byte, 188*16)
	n, _ := io.ReadFull(f, buf)
	f.Close()
	a = pmtAudio(buf[:n])
	if a >= 0 {
		tsAudioCache.Lock()
		if len(tsAudioCache.m) > 50000 { // about 5 MB; a camera with sound makes 2 880 files a day
			clear(tsAudioCache.m)
		}
		tsAudioCache.m[path] = a
		tsAudioCache.Unlock()
	}
	return a
}

// pmtAudio finds the PAT, then its program's PMT, in the TS packets and says whether a stream in it is sound.
func pmtAudio(b []byte) int {
	pmt := -1
	for ; len(b) >= 188; b = b[188:] {
		p := b[:188]
		if p[0] != 0x47 || p[1]&0x40 == 0 { // only packets that start a section
			continue
		}
		pid := int(p[1]&0x1f)<<8 | int(p[2])
		off := 4
		if p[3]&0x20 != 0 {
			off += 1 + int(p[4])
		}
		if off >= 188 || off+1+int(p[off]) >= 188 {
			continue
		}
		sec := p[off+1+int(p[off]):] // after the pointer field
		if len(sec) < 12 {
			continue
		}
		end := min(3+(int(sec[1]&0x0f)<<8|int(sec[2]))-4, len(sec)) // without the CRC
		switch {
		case pid == 0 && sec[0] == 0x00:
			for i := 8; i+4 <= end; i += 4 {
				if sec[i] != 0 || sec[i+1] != 0 { // program 0 is the network PID
					pmt = int(sec[i+2]&0x1f)<<8 | int(sec[i+3])
					break
				}
			}
		case pid == pmt && sec[0] == 0x02:
			for i := 12 + (int(sec[10]&0x0f)<<8 | int(sec[11])); i+5 <= end; i += 5 + (int(sec[i+3]&0x0f)<<8 | int(sec[i+4])) {
				switch sec[i] {
				case 0x03, 0x04, 0x0f, 0x11, 0x81: // MPEG audio, AAC (ADTS/LATM), AC-3
					return 1
				}
			}
			return 0
		}
	}
	return -1
}
