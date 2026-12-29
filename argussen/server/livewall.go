package main

// The Live page: all cameras as real video in ONE response. A browser opens at most 6 connections to a server (HTTP/1.1, also through
// Home Assistant) – with one per camera, six cameras would block everything else.
//
//	GET /api/livewall?cams=door/main,garden   (/main = full resolution)   → messages: camera's number in the list (1 byte), kind (1 byte), length (4 bytes, big endian), data
//	kind 0: the start of a camera's video – the codec, a line break, then as from /api/live/{cam}/{stream}/stream.mp4. It comes again when
//	        the camera has been away. kind 1: more of it.

import (
	"context"
	"encoding/binary"
	"net/http"
	"strings"
	"sync"
	"time"
)

const maxWall = 64

func (s *Server) liveWall(w http.ResponseWriter, r *http.Request) {
	ids := strings.Split(r.URL.Query().Get("cams"), ",")
	fl, ok := w.(http.Flusher)
	if !ok || len(ids) > maxWall {
		jsonErr(w, 400, "invalid request")
		return
	}
	u := userOf(r)
	streams := make([]string, len(ids))
	for i := range ids {
		id, hd := strings.CutSuffix(ids[i], "/main")
		ids[i], streams[i] = id, map[bool]string{true: "main", false: "sub"}[hd]
		if cams.Get(id) == nil || !u.CanSee(id) {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // proxies must not collect the response
	w.WriteHeader(200)
	fl.Flush()

	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	rc := http.NewResponseController(w)
	var mu sync.Mutex // one message at a time
	send := func(cam, kind int, parts ...[]byte) {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		n := 0
		for _, p := range parts {
			n += len(p)
		}
		// a viewer whose connection hangs must not keep its places for ever (as in liveMSE)
		rc.SetWriteDeadline(time.Now().Add(20 * time.Second))
		_, err := w.Write(binary.BigEndian.AppendUint32([]byte{byte(cam), byte(kind)}, uint32(n)))
		for _, p := range parts {
			if err == nil {
				_, err = w.Write(p)
			}
		}
		if err != nil {
			stop()
			return
		}
		fl.Flush()
	}
	var wg sync.WaitGroup
	defer wg.Wait() // nobody may write after the handler has returned
	defer stop()
	for i, id := range ids {
		wg.Go(func() {
			for ctx.Err() == nil {
				if v, first, codec, err := liveFor(id, streams[i]).join(); err == nil {
					send(i, 0, []byte(codec+"\n"), first)
					wallCamera(ctx, v, func(f []byte) { send(i, 1, f) })
					liveFor(id, streams[i]).leave(v)
				}
				select { // not there yet, or it started again
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
			}
		})
	}
	check := time.NewTicker(accessCheck)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-check.C:
			u, _ := s.userFor(r)
			for _, id := range ids {
				if u == nil || cams.Get(id) == nil || !u.CanSee(id) {
					return // the app asks again, for the cameras that are left
				}
			}
		}
	}
}

func wallCamera(ctx context.Context, v *liveViewer, send func([]byte)) {
	for {
		select {
		case <-ctx.Done():
			return
		case f, ok := <-v.ch:
			if !ok {
				return
			}
			send(f)
		}
	}
}
