package main

// Recording: a stream's packets are written to minute files (<storage>/rec/<camera>/<main|sub>/<YYYYMMDD>/<HHMMSS>.ts,
// UTC), each beginning with a key frame. The packing costs next to nothing; the writing is done by a goroutine of its own,
// so a slow or hanging drive never holds up the live view and the motion detection.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"argus/media"
)

const (
	recBlock = 128 << 10     // written at once …
	recDelay = time.Second   // … or what has come in this time (what a power cut can cost)
	recQueue = 48            // blocks waiting for the drive; then the rest of the minute is given up
	recFirst = int64(126000) // every file starts at 1.4 s, as ffmpeg's do (files from before 1.3.0)
)

// recPart: packets for one file. They are only packed while they are written, so the many streams need no buffers of
// their own; the packets themselves are in memory for the live view anyway.
type recPart struct {
	file    string // begins this file ("" = goes on with the one before)
	packets []media.Packet
}

type recorder struct {
	dir      string
	mux      media.TSMuxer // used by write only
	minute   int64         // the clock minute the file belongs to
	part     recPart       // what is collected
	partSize int
	flushed  time.Time
	size     int  // bytes in the current minute
	lost     bool // the queue was full: nothing until the next file
	lastSize int  // the size of the last complete minute
	queue    chan recPart
	done     chan struct{}
	result   func(err error) // called after every write
}

// errStuck: a write to the drive does not return. The storage check has the recording begin again when the drive answers.
var errStuck = errors.New("cannot record: the drive does not answer")

var recBufs sync.Pool // *[]byte, shared by all streams

func newRecorder(dir string, sound bool, result func(err error)) *recorder {
	r := &recorder{dir: dir, queue: make(chan recPart, recQueue), done: make(chan struct{}), result: result}
	r.mux.Audio = sound
	go r.write()
	return r
}

func (r *recorder) add(p media.Packet) {
	now := time.Now().UTC()
	if m := now.Unix() / 60; p.Key && (m != r.minute || r.lost) {
		r.flush()
		if m == r.minute+1 {
			r.lastSize = r.size
		}
		r.minute, r.size, r.lost = m, 0, false
		r.part.file = filepath.Join(r.dir, now.Format("20060102"), now.Format("150405")+".ts")
	}
	if r.minute == 0 || r.lost {
		return
	}
	r.part.packets = append(r.part.packets, p)
	r.partSize += len(p.Data)
	r.size += len(p.Data)
	if r.partSize >= recBlock || now.Sub(r.flushed) >= recDelay {
		r.flush()
		r.flushed = now
	}
}

func (r *recorder) flush() {
	if len(r.part.packets) == 0 {
		return
	}
	select {
	case r.queue <- r.part:
		r.part.file = ""
	default:
		r.lost = true
		r.result(errStuck)
	}
	r.part.packets, r.partSize = nil, 0
}

// close writes the rest. A drive that hangs is left alone after 3 s (its goroutine ends when the drive answers).
func (r *recorder) close() {
	r.flush()
	close(r.queue)
	select {
	case <-r.done:
	case <-time.After(3 * time.Second):
	}
}

func (r *recorder) write() {
	defer close(r.done)
	var f *os.File
	wrote := 0
	finish := func() (err error) {
		if f != nil {
			err = f.Close() // a network drive may only say here that it is full
			if wrote == 0 {
				os.Remove(f.Name()) // an empty file would only disturb the playback
			}
			f, wrote = nil, 0
		}
		return err
	}
	defer finish()
	failed, shift := time.Time{}, int64(0)
	for p := range r.queue {
		var err error
		key := slices.IndexFunc(p.packets, func(p media.Packet) bool { return p.Key })
		if p.file != "" || f == nil && key >= 0 && time.Since(failed) > 5*time.Second {
			if err = finish(); err != nil {
				r.result(fmt.Errorf("cannot record: %w", err))
			}
			name := p.file
			if name == "" { // the file could not be written; begin a new one with the next key frame
				name = filepath.Join(r.dir, time.Now().UTC().Format("20060102/150405")+".ts")
				p.packets = p.packets[key:]
			}
			shift = recFirst - p.packets[0].DTS // the first packet of a file is a key frame
			f, err = os.Create(name)
			if errors.Is(err, os.ErrNotExist) {
				os.MkdirAll(filepath.Dir(name), 0o755)
				f, err = os.Create(name)
			}
		} else if f == nil {
			continue
		}
		if err == nil {
			buf, _ := recBufs.Get().(*[]byte)
			if buf == nil {
				buf = new([]byte)
			}
			b := (*buf)[:0]
			for _, pk := range p.packets {
				b = r.mux.Append(b, pk, shift)
			}
			var n int
			n, err = f.Write(b)
			wrote += n
			*buf = b
			recBufs.Put(buf)
		}
		if err != nil {
			finish()
			failed = time.Now()
			err = fmt.Errorf("cannot record: %w", err)
		}
		r.result(err)
	}
}
