package main

// One camera stream from the connection to everything that uses it:
//
//	Reolink's own protocol (package bc)  ─┐                   ┌─ recorder (minute files)
//	ffmpeg (RTSP and FLV, only copying)  ─┴─ streamSink.add ──┼─ liveStream (live view, the AI's full-size picture)
//	                                                          └─ analyse (sub stream: motion detection and AI)

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"os/exec"
	"strconv"
	"time"

	"argus/bc"
	"argus/media"
)

const noVideo = 20 * time.Second // without a picture for so long, the stream is started again

var (
	errNoVideo = errors.New("no picture for 20 s")
	errRestart = errors.New("stopped") // by us, and logged where it was decided
)

// runStream records and shows a stream until it ends – one connection to the camera.
func (r *CamRunner) runStream(ctx context.Context, stream string) error {
	r.gate(ctx)
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	r.stopMu.Lock()
	if r.stops == nil {
		r.stops, r.since = map[string]context.CancelCauseFunc{}, map[string]time.Time{}
	}
	r.stops[stream], r.since[stream] = stop, time.Now()
	r.stopMu.Unlock()

	s := &streamSink{r: r, stream: stream, stop: stop, live: liveFor(r.cam.ID, stream), sound: r.wantSound(stream)}
	s.meter = &meter{}
	r.mu.Lock()
	if r.meters == nil {
		r.meters = map[string]*meter{}
	}
	r.meters[stream] = s.meter
	r.mu.Unlock()
	s.live.reset()
	s.watch = time.AfterFunc(noVideo+10*time.Second, func() { stop(errNoVideo) }) // some more for the login
	analysed := make(chan struct{})
	if stream == "sub" {
		s.pictures = make(chan []media.Packet, 8)
		go func() {
			defer close(analysed)
			if err := guarded(r.cam.ID+"/"+stream, func() error { r.analyse(ctx, s.pictures); return nil }); err != nil {
				stop(err)
			}
		}()
	} else {
		close(analysed)
	}
	err := guarded(r.cam.ID+"/"+stream, func() error {
		if r.proto(stream) == "bc" {
			return r.bcIn(ctx, stream, s)
		}
		return r.ffmpegIn(ctx, stream, s)
	})
	s.watch.Stop()
	cause := context.Cause(ctx) // before our own stop
	stop(nil)
	<-analysed
	if s.rec != nil {
		s.rec.close()
	}
	s.live.reset()
	if cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}

// streamSink takes a stream's packets and hands them on. All calls come from the stream's own goroutine.
type streamSink struct {
	r      *CamRunner
	stream string
	stop   context.CancelCauseFunc
	live   *liveStream
	rec    *recorder
	watch  *time.Timer
	meter  *meter
	sound  bool             // sound is wanted
	track  bool             // … and the stream has it
	note   func(track bool) // told when that is known
	held   []media.Packet   // the start, until it is known whether there is sound

	pictures chan []media.Packet // to analyse (sub stream only)
	batch    []media.Packet      // since the last picture that was analysed
	picked   int64               // its DTS
	behind   bool                // analyse could not keep up: wait for a key frame
}

func (s *streamSink) add(p media.Packet) {
	s.meter.add(p)
	if !p.Audio {
		s.watch.Reset(noVideo)
	}
	if s.rec == nil {
		// Everything starts with a key frame, and is held back until the camera's sound has shown up (it comes just after
		// the first key frame), so the stream only gets a sound track when there is sound: players stop at an empty one.
		// At most 30 packets (2 s) – a camera with its microphone off starts without sound.
		if !p.Key && len(s.held) == 0 {
			return
		}
		s.held = append(s.held, p)
		s.track = s.track || p.Audio
		if s.sound && !s.track && len(s.held) < 30 {
			return
		}
		if s.note != nil {
			s.note(s.track)
		}
		s.rec = newRecorder(s.r.segDir(s.stream), s.track, func(err error) { s.r.recorded(s.stream, err) })
		for _, p := range s.held {
			s.pass(p)
		}
		s.held = nil
		return
	}
	s.pass(p)
}

func (s *streamSink) pass(p media.Packet) {
	if p.Audio && !s.track {
		return
	}
	s.rec.add(p)
	s.live.add(p)
	if s.pictures == nil || p.Audio {
		return
	}
	if p.Key && s.rec.lastSize > 15<<20 { // a finished minute above 15 MB: the camera sends the main stream on sub
		log.Printf("%s/sub: the camera sends the main stream on the sub stream (%d MB/min) – reconnecting", s.r.cam.ID, s.rec.lastSize>>20)
		s.stop(errRestart)
	}
	if s.behind && !p.Key {
		return
	}
	s.behind = false
	s.batch = append(s.batch, p)
	// Every picture must be unpacked (each builds on the one before), but only some are looked at (motion.fps). They are
	// handed over together, so there is one round to the decoder per picture looked at. A clock that jumps back counts too.
	if d := p.DTS - s.picked; d >= int64(85500/s.r.cfg.Motion.FPS) || d < 0 || s.picked == 0 {
		select {
		case s.pictures <- s.batch:
		default:
			s.behind = true
		}
		s.batch, s.picked = nil, p.DTS
	}
}

// bcIn fetches the stream with Reolink's own protocol.
func (r *CamRunner) bcIn(ctx context.Context, stream string, s *streamSink) error {
	var clock media.Clock
	var sw soundSwitch
	stats := &bc.Stats{}
	if stream == "sub" && isDoorbell(r.ev.settings, r.cam) {
		// a doorbell: the presses come on the same connection (doorbell.go) – no extra login on the camera
		stats.OnAlarm = r.onAlarm
		r.alarmOnStream.Store(true)
		defer func() { // the presses no longer come this way – a listener of its own takes over
			r.alarmOnStream.Store(false)
			r.setRinging(false)
		}()
	}
	if s.sound {
		s.note = func(track bool) {
			if track {
				r.noteAudio(stream, "aac")
			} else {
				r.noteAudio(stream, "")
			}
		}
		stats.OnAudio = func(a []byte) {
			if !media.ValidADTS(a) || s.rec == nil && len(s.held) == 0 {
				return
			}
			if s.rec != nil && sw.sound(s.track) {
				s.stop(errRestart)
				return
			}
			s.add(media.Packet{Audio: true, Data: append([]byte(nil), a...)}.At(clock.Audio(a)))
		}
	}
	err := bc.Stream(ctx, net.JoinHostPort(r.cam.Host, strconv.Itoa(r.cam.bcPort())), r.cam.user, r.cam.pass, stream+"Stream", func(f bc.Frame) {
		if s.sound && sw.frame(f.Micros, s.track) {
			s.stop(errRestart)
			return
		}
		s.add(media.Packet{Key: f.Key, HEVC: f.Codec == "H265", Data: f.Data}.At(clock.Video(f.Micros)))
	}, stats)
	if err == nil && ctx.Err() == nil {
		err = errors.New("the camera closed the connection")
	}
	return err
}

// ffmpegIn fetches the stream over RTSP or FLV. ffmpeg only copies it to us; it has no rights and writes no files.
func (r *CamRunner) ffmpegIn(ctx context.Context, stream string, s *streamSink) error {
	u, audio := r.cam.urlFor(stream, r.proto(stream)), ""
	if s.sound { // which sound the stream has decides whether it can be copied (avMap)
		_, _, _, a, err := probeStream(ctx, u, true)
		if err != nil {
			return err
		}
		audio = r.noteAudio(stream, a)
		s.sound = a != ""
		r.gate(ctx)
		s.watch.Reset(noVideo + 10*time.Second)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append(inputArgs(u), avMap(audio)...)
	args = append(args, "-f", "mpegts", "-pes_payload_size", "0", "-muxdelay", "0", "-muxpreload", "0", "-flush_packets", "1", "pipe:1")
	ll := &lastLine{cam: r.cam}
	var out io.ReadCloser
	cmd, err := startWithoutRights(func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, "ffmpeg", args...)
		cmd.Stderr = ll
		out, _ = cmd.StdoutPipe() // fails only when used twice
		return cmd
	})
	if err != nil {
		return err
	}
	err = media.ReadTS(out, s.add)
	cancel()
	cmd.Wait()
	if context.Cause(ctx) == context.Canceled && err == nil {
		err = errors.New("the camera closed the connection")
	}
	r.soundGuard(stream, audio, s.rec != nil)
	return ll.err(err)
}

// soundGuard: sound must never cost the picture. Some cameras announce sound that ffmpeg cannot use – then nothing comes
// at all. If that happens twice in a row (once can be the camera restarting), the next run is without sound; the one
// after that tries with sound again.
func (r *CamRunner) soundGuard(stream, audio string, picture bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mute == nil {
		r.mute, r.empty = map[string]bool{}, map[string]int{}
	}
	if audio == "" || picture {
		r.empty[stream] = 0
	} else {
		r.empty[stream]++
	}
	r.mute[stream] = r.empty[stream] >= 2
	if r.mute[stream] {
		if r.audioLog == nil {
			r.audioLog = map[string]string{}
		}
		if r.audioLog[stream] != "" {
			log.Printf("%s/%s: nothing was recorded with sound – trying without sound", r.cam.ID, stream)
		}
		r.audioLog[stream] = "" // Status: no sound
	}
}

// recorded: what became of the last write to the recording. Everything else goes on when the drive fails; the storage
// check (storagechoice.go) moves the recording to the local storage if there is one.
func (r *CamRunner) recorded(stream string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if msg != r.recErr[stream] {
		if r.recErr == nil {
			r.recErr = map[string]string{}
		}
		if r.recErr[stream] = msg; msg != "" {
			log.Printf("%s/%s: %s – retrying", r.cam.ID, stream, msg)
		}
	}
	if stream == "main" {
		r.state.MainOK, r.state.MainErr = err == nil, msg
	}
}

// analyse unpacks the sub stream and looks for motion. It ends with ctx.
func (r *CamRunner) analyse(ctx context.Context, in <-chan []media.Packet) {
	ps, err := pictures.open()
	if err != nil {
		log.Printf("%s: %v", r.cam.ID, err)
		return
	}
	defer func() {
		r.frameMu.Lock() // the picture's memory is given back: keep a copy of the last one
		if r.last != nil {
			r.last = r.last.clone()
		}
		r.frameMu.Unlock()
		pictures.close(ps)
		r.set(func(s *CamState) { s.Motion = false })
		r.ev.Stopped(r.cam.ID)
	}()
	var motionDet *MotionDetector
	var zoneMasks func() *camMasks
	pause, failed, lastErr := 5*time.Second, time.Time{}, ""
	started, window, errs := time.Now(), time.Now(), 0
	waitKey := false
	for {
		var batch []media.Packet
		select {
		case <-ctx.Done():
			return
		case batch = <-in:
		}
		for waitKey && len(batch) > 0 && !batch[0].Key {
			batch = batch[1:]
		}
		if len(batch) == 0 {
			continue
		}
		f, n, err := pictures.next(ps, batch)
		waitKey = false
		switch {
		case err == errNeedKey:
			waitKey = true
			continue
		case err == errNoPicture:
			continue
		case errors.Is(err, errTooBig):
			r.restart("sub", err)
			continue
		case err != nil: // the decoder stopped, perhaps because of this very stream: the others come first
			if err.Error() != lastErr {
				lastErr = err.Error()
				log.Printf("%s/sub: %v – retrying", r.cam.ID, err)
			}
			if time.Since(failed) > 10*time.Minute {
				pause = 5 * time.Second
			}
			r.set(func(s *CamState) { s.SubOK, s.SubErr = false, err.Error() })
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
			pause, failed, waitKey = min(2*pause, time.Minute), time.Now(), true
			for len(in) > 0 {
				<-in
			}
			continue
		}
		// Reolink now and then delivers a "bad" connection with broken pictures (seen after reconnects)
		if errs += n; time.Since(window) > 10*time.Second {
			if errs > 10 && time.Since(started) > 5*time.Minute {
				log.Printf("%s/%s: %d decoding errors in 10 s – reconnecting", r.cam.ID, "sub", errs)
				r.restart("sub", errRestart)
			}
			window, errs = time.Now(), 0
		}
		if motionDet == nil || motionDet.w != f.W || motionDet.h != f.H {
			log.Printf("%s: running (%dx%d)", r.cam.ID, f.W, f.H)
			motionDet = newMotionDetector(f.W, f.H, r.cfg.Motion, func() (float64, float64) { return r.ev.settings.Get(r.cam.ID).motion(r.cfg.Motion) })
			det := motionDet
			zoneMasks = func() *camMasks { return r.ev.settings.masks(r.cam.ID, det.bw, det.bh) }
			motionDet.ignore = func() []bool {
				if m := zoneMasks(); m != nil {
					return m.ignore
				}
				return nil
			}
		}
		r.look(f, motionDet, zoneMasks)
	}
}

// look: motion detection in one picture.
func (r *CamRunner) look(f *Frame, det *MotionDetector, zoneMasks func() *camMasks) {
	moving := det.Feed(f.YUV[:f.W*f.H], f.At)
	r.frameMu.Lock() // waits for a still image being made from the previous frame
	r.last = f
	r.frameMu.Unlock()
	r.set(func(s *CamState) {
		s.SubOK, s.SubErr, s.LastFrame, s.Width, s.Height = true, "", f.At, f.W, f.H
		s.Motion = moving
		if moving {
			s.LastMotion = f.At
		}
	})
	var zones []string // the zones with motion (only worked out while there is motion)
	if moving {
		if m := zoneMasks(); m != nil {
			zones = m.motionZones(det.Moved())
		}
	}
	r.ev.Feed(r.cam, f, moving, zones)
}
