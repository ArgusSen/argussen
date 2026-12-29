package main

// Live view. Every picture and sound of a stream passes through a liveStream, which keeps the newest group of pictures
// (from the last key frame) in memory. From there come:
//   - the fast live view (/stream.mp4, a fraction of a second behind the camera): fragmented MP4 with one fragment per
//     picture over one long HTTP response, which the app feeds to the browser's MediaSource. A new viewer gets everything
//     since the newest key frame; one that cannot keep up skips ahead to the next key frame.
//   - HLS (/index.m3u8) for Home Assistant's camera entity and browsers without MediaSource, a few seconds behind.
//   - the full-resolution picture for the AI (detail.go).
// MP4 and HLS are only made while somebody watches.

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"argus/media"
)

const (
	maxGOP     = 12 << 20 // never keep more than this from one key frame (a camera with very rare key frames)
	maxViewers = 12       // per stream
	viewQueue  = 96       // fragments waiting for one viewer before it skips ahead
	hlsIdle    = 30 * time.Second
)

type liveViewer struct {
	ch      chan []byte
	waitKey bool // fell behind: wait for the next key frame
}

type liveStream struct {
	mu        sync.Mutex
	cam, name string
	gop, prev []media.Packet // since the newest key frame, and the whole group before it (HLS starts with that)
	gopSize   int
	keyAt     time.Time     // when the newest key frame came
	next      *media.Packet // the newest picture: it is sent when the one after it has come, for only then is it known how long it is shown
	seq       uint32
	init      []byte // the MP4 init segment, made for the first viewer
	codec     string // e.g. avc1.640028 or hev1.1.6.L150.B0
	inOrder   bool   // H.264 whose pictures are shown in the order they come (media.InOrder)
	viewers   map[*liveViewer]struct{}
	hls       *hlsMaker
}

var liveStreams = struct {
	sync.Mutex
	m map[string]*liveStream
}{m: map[string]*liveStream{}}

func liveFor(cam, stream string) *liveStream {
	liveStreams.Lock()
	defer liveStreams.Unlock()
	k := cam + "/" + stream
	l := liveStreams.m[k]
	if l == nil {
		l = &liveStream{cam: cam, name: stream, viewers: map[*liveViewer]struct{}{}}
		liveStreams.m[k] = l
	}
	return l
}

// reset: the stream has ended or starts again – the viewers are ended (their channel is closed) and connect again.
func (l *liveStream) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.gop, l.prev, l.gopSize, l.init, l.hls, l.next = nil, nil, 0, nil, nil, nil
	for v := range l.viewers {
		close(v.ch)
		delete(l.viewers, v)
	}
}

func (l *liveStream) add(p media.Packet) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p.Key {
		l.prev, l.gop, l.gopSize, l.keyAt = l.gop, make([]media.Packet, 0, len(l.gop)+8), 0, time.Now()
	}
	if l.gopSize+len(p.Data) <= maxGOP && (p.Key || len(l.gop) > 0) {
		l.gop = append(l.gop, p)
		l.gopSize += len(p.Data)
	}
	if l.hls != nil {
		if time.Since(l.hls.asked) > hlsIdle {
			l.hls = nil
		} else {
			l.hls.add(p)
		}
	}
	dur := int64(0)
	if !p.Audio {
		last, newest := l.next, p
		if l.next = &newest; last == nil {
			return
		}
		// Exactly until the next one. With a guess, a camera that sends its pictures unevenly (wifi) leaves holes, and after
		// one of more than twice a picture's time the browser throws everything away until the next key frame.
		p, dur = *last, p.DTS-last.DTS
	}
	if len(l.viewers) == 0 {
		return
	}
	f := l.fragment(p, dur)
	for v := range l.viewers {
		if v.waitKey && !p.Key {
			continue
		}
		select {
		case v.ch <- f:
			v.waitKey = false
		default:
			v.waitKey = true // too slow: drop until the next key frame
		}
	}
}

func (l *liveStream) fragment(p media.Packet, dur int64) []byte {
	l.seq++
	if !p.Audio && (dur <= 0 || dur > 5*90000) { // the camera's clock has jumped
		dur = 6000
	}
	if p.Key && l.inOrder {
		p.Data = media.InOrder(p.Data)
	}
	return media.MP4Fragment(p, l.seq, dur)
}

// join: a new viewer gets the init segment and the fragments since the newest key frame (but the newest picture: see next).
func (l *liveStream) join() (v *liveViewer, first []byte, codec string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.gop) > 0 && l.init == nil { // the player wants to know the size up front
		key := l.gop[0]
		l.mu.Unlock() // the camera must not wait for the decoder
		w, h, err := pictures.size(key)
		l.mu.Lock()
		if err != nil {
			return nil, nil, "", err
		}
		if err := l.makeInit(w, h); err != nil {
			return nil, nil, "", err
		}
	}
	if len(l.gop) == 0 {
		return nil, nil, "", errors.New("not ready")
	}
	if len(l.viewers) >= maxViewers {
		return nil, nil, "", errors.New("too many viewers")
	}
	first = slices.Clone(l.init)
	for i, p := range l.gop {
		dur := int64(0)
		if !p.Audio {
			n := slices.IndexFunc(l.gop[i+1:], func(p media.Packet) bool { return !p.Audio })
			if n < 0 {
				continue
			}
			dur = l.gop[i+1+n].DTS - p.DTS
		}
		first = append(first, l.fragment(p, dur)...)
	}
	v = &liveViewer{ch: make(chan []byte, viewQueue)}
	l.viewers[v] = struct{}{}
	return v, first, l.codec, nil
}

// makeInit: the MP4 init segment (l.mu is held; the stream may have ended or changed in the meantime).
func (l *liveStream) makeInit(w, h int) (err error) {
	if len(l.gop) == 0 || l.init != nil {
		return nil
	}
	key := l.gop[0]
	var sound []byte
	l.inOrder = !key.HEVC
	for _, p := range slices.Concat(l.gop, l.prev) {
		if p.Audio && sound == nil {
			sound = p.Data
		}
		l.inOrder = l.inOrder && p.PTS == p.DTS
	}
	if l.inOrder {
		key.Data = media.InOrder(key.Data)
	}
	l.init, l.codec, err = media.MP4Init(key, w, h, sound)
	return err
}

func (l *liveStream) leave(v *liveViewer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.viewers[v]; ok {
		delete(l.viewers, v)
		close(v.ch)
	}
}

// ---- HLS ----

// hlsMaker cuts the stream into segments of about a second, each from a key frame, as long as somebody asks for them.
type hlsMaker struct {
	asked time.Time
	mux   media.TSMuxer
	cur   []byte
	start int64 // the DTS cur begins at
	next  int64 // the number of the segment being made
	segs  []hlsSeg
}

type hlsSeg struct {
	n    int64
	dur  float64
	data []byte
}

const (
	hlsListed = 6
	hlsKept   = 12 // a slow player may still ask for segments that have left the list
)

func (h *hlsMaker) add(p media.Packet) {
	if p.Key && p.DTS-h.start >= 81000 { // 0.9 s
		if h.cur != nil {
			h.segs = append(h.segs, hlsSeg{h.next, float64(p.DTS-h.start) / 90000, h.cur})
			h.next++
			if len(h.segs) > hlsKept {
				h.segs = slices.Delete(h.segs, 0, 1)
			}
		}
		h.cur, h.start = make([]byte, 0, cap(h.cur)), p.DTS
	}
	if h.cur != nil {
		h.cur = h.mux.Append(h.cur, p, 0)
	}
}

// hlsFile: the playlist or a segment ("" + nil = there is none). query is put after each segment's address.
func (l *liveStream) hlsFile(name, query string) []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	list := name == "index.m3u8"
	if l.hls == nil {
		if !list || len(l.prev) == 0 {
			return nil
		}
		// numbered from the clock, so a segment never has a number an earlier stream has used
		l.hls = &hlsMaker{next: time.Now().Unix(), start: math.MinInt64 / 2}
		l.hls.mux.Audio = slices.ContainsFunc(slices.Concat(l.prev, l.gop), func(p media.Packet) bool { return p.Audio })
		for _, p := range slices.Concat(l.prev, l.gop) {
			l.hls.add(p)
		}
	}
	h := l.hls
	h.asked = time.Now()
	if !list {
		for _, s := range h.segs {
			if fmt.Sprintf("%d.ts", s.n) == name {
				return s.data
			}
		}
		return nil
	}
	if len(h.segs) == 0 {
		return nil
	}
	segs := h.segs[max(0, len(h.segs)-hlsListed):]
	longest := 1.0
	for _, s := range segs {
		longest = max(longest, s.dur)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:6\n#EXT-X-TARGETDURATION:%.0f\n#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-INDEPENDENT-SEGMENTS\n", math.Ceil(longest), segs[0].n)
	for _, s := range segs {
		fmt.Fprintf(&b, "#EXTINF:%.6f,\n%d.ts%s\n", s.dur, s.n, query)
	}
	return []byte(b.String())
}

// liveMSE: GET /api/live/{cam}/{stream}/stream.mp4 – the fast live view (one long response). The codec is in the
// X-Codec header.
func (s *Server) liveMSE(w http.ResponseWriter, r *http.Request) {
	c := s.cam(w, r)
	st := r.PathValue("stream")
	if c == nil || !validStream(st) {
		if c != nil {
			http.NotFound(w, r)
		}
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		jsonErr(w, 500, "streaming is not possible here")
		return
	}
	h := liveFor(c.cam.ID, st)
	v, first, codec, err := h.join()
	if err != nil {
		jsonErr(w, 503, err.Error())
		return
	}
	defer h.leave(v)
	// A viewer whose connection hangs (open, but nothing gets through) must not keep its place for ever:
	// each write must get through within 20 s.
	rc := http.NewResponseController(w)
	deadline := func() { rc.SetWriteDeadline(time.Now().Add(20 * time.Second)) }
	deadline()
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // proxies must not collect the response
	w.Header().Set("X-Codec", codec)
	w.Header().Set("Access-Control-Expose-Headers", "X-Codec")
	w.WriteHeader(200)
	if _, err := w.Write(first); err != nil {
		return
	}
	fl.Flush()
	check := time.NewTicker(accessCheck)
	defer check.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-check.C:
			if u, _ := s.userFor(r); u == nil || !u.CanSee(c.cam.ID) {
				return
			}
		case f, ok := <-v.ch:
			if !ok {
				return // the stream started again – the app connects again
			}
			deadline()
			if _, err := w.Write(f); err != nil {
				return
			}
			// send what has come in the meantime in one go
			for more := true; more; {
				select {
				case f2, ok2 := <-v.ch:
					if !ok2 {
						fl.Flush()
						return
					}
					if _, err := w.Write(f2); err != nil {
						return
					}
				default:
					more = false
				}
			}
			fl.Flush()
		}
	}
}
