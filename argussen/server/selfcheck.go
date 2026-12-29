package main

// ArgusSen keeps an eye on itself. A fault in one camera's stream ends that stream only (guarded); if the whole server stops
// answering, it ends itself and is started again (run_server in models.sh, Docker's restart policy).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"runtime/pprof"
	"time"
)

// guarded runs fn and turns a programming error in it (a panic) into an ordinary error.
func guarded(what string, fn func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			os.Stderr.Write(debug.Stack())
			log.Printf("%s: ERROR: unexpected fault: %v", what, p)
			err = errors.New("unexpected fault")
		}
	}()
	return fn()
}

const (
	selfEvery = 30 * time.Second
	selfFails = 10 // in a row = 5 minutes. Counted, not timed: a machine that was paused for a backup has not failed
)

// answers: the web page, the database and the events all answer (a lock that is never given back shows here).
func (s *Server) answers() bool {
	s.ev.LiveBoxes("")
	for _, id := range s.camIDs() {
		if r := s.runner(id); r != nil {
			r.State()
		}
	}
	host, port, err := net.SplitHostPort(s.cfg.Listen)
	if err != nil {
		return true
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Get(fmt.Sprintf("http://%s/api/setup", net.JoinHostPort(host, port))) // asks the database
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

// watchSelf ends the server when it has not answered for 5 minutes – at most once an hour, so a fault that comes back at once
// does not cost more recording than it has to. Not when it is the disk that does not answer: a new start would not help.
func (s *Server) watchSelf(ctx context.Context, exit func()) {
	fails := 0
	t := time.NewTicker(selfEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if withTimeout("self", 20*time.Second, s.answers) {
			fails = 0
			continue
		}
		if fails++; fails < selfFails || time.Since(startTime) < time.Hour || !writeProbe(s.cfg.Data, 5*time.Second) {
			continue
		}
		// not log.Printf: the log is in the database, which may be what hangs
		fmt.Fprintln(os.Stderr, "ERROR: ArgusSen has not answered for 5 minutes – it ends itself to be started again. What it was doing:")
		pprof.Lookup("goroutine").WriteTo(os.Stderr, 1)
		exit()
		return
	}
}
