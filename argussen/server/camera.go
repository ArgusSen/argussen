package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Frame is a decoded frame from the sub stream (YUV 4:2:0).
type Frame struct {
	W, H int
	YUV  []byte
	At   time.Time
}

// CamState is what the status API shows.
type CamState struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	MainOK     bool      `json:"main_ok"`
	SubOK      bool      `json:"sub_ok"`
	MainErr    string    `json:"main_error,omitempty"`
	SubErr     string    `json:"sub_error,omitempty"`
	Width      int       `json:"width"`
	Height     int       `json:"height"`
	Motion     bool      `json:"motion"`
	LastFrame  time.Time `json:"last_frame"`
	LastMotion time.Time `json:"last_motion"`
	MainVia    string    `json:"main_via"` // the method the stream is fetched with right now (bc/flv/rtsp)
	SubVia     string    `json:"sub_via"`
	Ringing    bool      `json:"ringing,omitempty"` // a doorbell's button is pressed right now (doorbell.go)
	Sound      string    `json:"sound,omitempty"`   // sound switched on: "on" = the camera sends it, "none" = it sends none
}

type CamRunner struct {
	cam *Camera
	cfg *Config
	ev  *EventManager

	mu       sync.Mutex
	state    CamState
	last     *Frame
	audioLog map[string]string // the sound last logged per stream (noteAudio)
	mute     map[string]bool   // this stream runs without sound next time (ffmpegIn)
	empty    map[string]int    // runs with sound in a row that gave no picture
	meters   map[string]*meter // what each stream sends now (streaminfo.go)
	recErr   map[string]string // what is wrong with the recording, per stream (recorded)

	gateMu   sync.Mutex
	lastConn time.Time

	protoMu sync.Mutex
	pstate  map[string]*protoState // fallback methods per stream (failover.go)

	stopMu sync.Mutex
	stops  map[string]context.CancelCauseFunc // ends the running stream (it starts again by itself)
	since  map[string]time.Time               // when it was started

	snapMu  sync.Mutex
	snapAt  time.Time // the frame the cached still image was made from
	snapJPG []byte

	// frameMu guards last: the frames lie in two buffers that are filled in turn (pictures.go), so the newest frame may only be read while frameMu
	// is held (withLastFrame) – then the other buffer is never in use when it is filled again.
	frameMu sync.RWMutex

	alarmOnStream atomic.Bool // the sub stream's bc connection brings the doorbell's presses (doorbell.go)
	ringAt        time.Time   // under mu: when the button was last pressed
}

// snapshotMaxAge: a still image made from a frame at most this much older than the newest is used again. Every viewer of
// the overview, Home Assistant and MQTT ask for still images; encoding one costs about 8 ms, so without this the CPU
// grew with every open screen.
const snapshotMaxAge = time.Second

// Snapshot: the newest frame as JPEG (shared by everybody who asks within a second), or nil if there is no recent frame.
func (r *CamRunner) Snapshot() ([]byte, error) {
	r.snapMu.Lock()
	defer r.snapMu.Unlock()
	var jpg []byte
	var err error
	r.withLastFrame(func(f *Frame) {
		if time.Since(f.At) > 30*time.Second {
			return
		}
		if r.snapJPG != nil && !f.At.Before(r.snapAt) && f.At.Sub(r.snapAt) <= snapshotMaxAge {
			jpg = r.snapJPG
			return
		}
		if jpg, err = frameJPEG(f, 75); err == nil {
			r.snapAt, r.snapJPG = f.At, jpg
		}
	})
	if err != nil {
		return nil, err
	}
	return jpg, nil
}

// restart ends a stream, which then starts again.
func (r *CamRunner) restart(stream string, why error) {
	r.stopMu.Lock()
	defer r.stopMu.Unlock()
	if stop := r.stops[stream]; stop != nil {
		stop(why)
	}
}

// qualityLoop: Reolink now and then delivers a "bad" connection with broken frames (seen after reconnects). Two minutes into
// every connection, and then once an hour, 3 s of the latest complete HD file are decoded; if there are errors, the stream
// reconnects. (The sub stream is decoded all the time: analyse.)
func (r *CamRunner) qualityLoop(ctx context.Context) {
	var checked time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
		r.stopMu.Lock()
		since := r.since["main"]
		r.stopMu.Unlock()
		if since.IsZero() || time.Since(since) < 150*time.Second || checked.After(since) && time.Since(checked) < time.Hour {
			continue
		}
		f := lastCompleteFile(r.segDir("main"))
		if f == "" {
			continue
		}
		checked = time.Now()
		if n := decodeErrors(ctx, f, 3); n > 3 {
			log.Printf("%s/%s: %d decoding errors in 3 s – reconnecting", r.cam.ID, "main", n)
			r.restart("main", errRestart)
		}
	}
}

func decodeErrors(ctx context.Context, file string, secs int) int {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	f, err := os.Open(file) // ffmpeg may not open it itself (startWithoutRights)
	if err != nil {
		return 0
	}
	defer f.Close()
	var out bytes.Buffer
	outputWithoutRights(func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, "nice", "-n", "10", "ffmpeg", "-loglevel", "repeat+error",
			"-threads", "1", "-t", strconv.Itoa(secs), "-f", "mpegts", "-i", "pipe:0", "-an", "-f", "null", "-") // video only: sound has nothing to do with the connection
		cmd.Stdin, cmd.Stderr = f, &out
		return cmd
	})
	n := 0
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.Contains(l, "@") && !strings.Contains(l, "dts") {
			n++
		}
	}
	return n
}

func lastCompleteFile(dir string) string {
	d := filepath.Join(dir, time.Now().UTC().Format("20060102"))
	ents, err := os.ReadDir(d)
	if err != nil || len(ents) < 2 {
		return ""
	}
	e := ents[len(ents)-2]
	if fi, err := e.Info(); err != nil || time.Since(fi.ModTime()) > 3*time.Minute {
		return ""
	}
	return filepath.Join(d, e.Name())
}

// gate: Reolink mixes up the main and sub streams if two connections are opened almost at the same time.
// Therefore connections to the same camera are opened at least 4 s apart.
func (r *CamRunner) gate(ctx context.Context) {
	r.gateMu.Lock()
	defer r.gateMu.Unlock()
	if d := time.Until(r.lastConn.Add(4 * time.Second)); d > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
	r.lastConn = time.Now()
}

func newCamRunner(cam *Camera, cfg *Config, ev *EventManager) *CamRunner {
	return &CamRunner{cam: cam, cfg: cfg, ev: ev, state: CamState{ID: cam.ID, Name: cam.Name}}
}

func (r *CamRunner) State() CamState {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.state
	if r.cam.Audio {
		for _, codec := range r.audioLog { // known once a stream has started (noteAudio)
			if codec != "" {
				st.Sound = "on"
				break
			}
			st.Sound = "none"
		}
	}
	return st
}

// withLastFrame runs fn with the newest frame, if there is one. The frame's buffer is reused (pictures.go), so fn must not
// keep it (use f.clone()). Returns false without a frame.
func (r *CamRunner) withLastFrame(fn func(f *Frame)) bool {
	r.frameMu.RLock()
	defer r.frameMu.RUnlock()
	if r.last == nil {
		return false
	}
	fn(r.last)
	return true
}

// clone: a copy of the frame that may be kept (the frame buffers are reused).
func (f *Frame) clone() *Frame {
	c := *f
	c.YUV = append([]byte(nil), f.YUV...)
	return &c
}

func (r *CamRunner) set(f func(s *CamState)) {
	r.mu.Lock()
	f(&r.state)
	r.mu.Unlock()
}

func (r *CamRunner) segDir(stream string) string {
	return filepath.Join(store.Active(), "rec", r.cam.ID, stream)
}

func (r *CamRunner) Run(ctx context.Context) {
	r.initProtos()
	go r.preferLoop(ctx, "main")
	go r.preferLoop(ctx, "sub")
	go r.qualityLoop(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { r.loop(ctx, "main") })
	r.loop(ctx, "sub")
	wg.Wait()
}

// loop restarts a stream when it drops, with increasing waiting time.
func (r *CamRunner) loop(ctx context.Context, stream string) {
	wait := 5 * time.Second
	lastErr := ""
	var failingSince time.Time
	fastFails := 0
	for ctx.Err() == nil {
		// planned switch back to the preferred method?
		r.protoMu.Lock()
		if ps := r.pstate[stream]; ps.pending >= 0 {
			ps.idx, ps.pending = ps.pending, -1
		}
		r.protoMu.Unlock()
		r.setVia(stream)
		start := time.Now()
		rememberTimer := time.AfterFunc(stableRun, func() { r.markWorking(stream) }) // runs stably → remember the method
		err := r.runStream(ctx, stream)
		rememberTimer.Stop()
		if ctx.Err() != nil {
			return
		}
		ran := time.Since(start)
		r.protoMu.Lock()
		planned := r.pstate[stream].pending >= 0 // we stopped the stream ourselves to switch method
		r.protoMu.Unlock()
		if planned {
			lastErr = ""
			continue
		}
		if ran >= stableRun {
			failingSince, fastFails = time.Time{}, 0
		} else {
			if failingSince.IsZero() {
				failingSince = start
			}
			if ran < fastFail {
				fastFails++
			} else {
				fastFails = 0
			}
			r.protoMu.Lock()
			n := len(r.pstate[stream].list)
			r.protoMu.Unlock()
			if n > 1 && (time.Since(failingSince) >= switchAfter || fastFails >= fastFailLimit) {
				reason := "could not run for 5 min"
				if fastFails >= fastFailLimit {
					reason = "fails immediately"
				}
				msg := "stopped"
				if err != nil {
					msg = err.Error()
				}
				if msg != lastErr {
					log.Printf("%s/%s: %s", r.cam.ID, stream, msg)
				}
				r.switchProto(stream, -1, reason)
				failingSince, fastFails = time.Now(), 0
				lastErr = ""
				r.set(func(s *CamState) {
					if stream == "main" {
						s.MainOK, s.MainErr = false, "switching method"
					} else {
						s.SubOK, s.SubErr = false, "switching method"
					}
				})
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
				continue
			}
		}
		msg := "stopped"
		if err != nil {
			msg = err.Error()
		}
		r.set(func(s *CamState) {
			if stream == "main" {
				s.MainOK, s.MainErr = false, msg
			} else {
				s.SubOK, s.SubErr = false, msg
			}
		})
		if msg != lastErr && err != errRestart { // log only when the error changes (a switched-off camera can be gone for days)
			log.Printf("%s/%s: %s – retrying", r.cam.ID, stream, msg)
			lastErr = msg
		}
		if err == errRestart { // our own choice, not a fault of the camera (gate keeps the connections apart)
			continue
		}
		if time.Since(start) > 2*time.Minute {
			wait = 5 * time.Second
		} else if wait < time.Minute {
			wait *= 2
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func inputArgs(u string) []string {
	base := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
	if strings.HasPrefix(u, "rtsp:") || strings.HasPrefix(u, "rtsps:") {
		return append(base, "-rtsp_transport", "tcp", "-timeout", "10000000", "-i", u)
	}
	// the format is given: ffmpeg would otherwise go by what comes, and a playlist would send it to other addresses
	return append(base, "-rw_timeout", "10000000", "-f", "flv", "-i", u)
}

// avMap: what an output takes from the camera – the video and, when the camera's sound is switched on (Camera.Audio,
// off by default), its first audio track ("" = no sound). AAC (all Reolink cameras) is copied and costs no CPU; anything
// else (e.g. G.711) cannot go into MPEG-TS or MP4 – copied, it would stop the whole recording – so it is turned into AAC,
// measured about 0.3 % of a core per output. "?": a stream without sound gives video only.
func avMap(audio string) []string {
	m := []string{"-map", "0:v:0", "-c", "copy"}
	if audio != "" {
		// -max_interleave_delta: if the sound stops mid-stream, ffmpeg holds the video back 10 s waiting for it (measured) – 0.5 s
		// -copyinkf:a: over RTSP the sound packets are not marked as key frames, and ffmpeg 7 (the one in the image) then
		// drops every one of them when copying – the recording gets an empty sound track (2026-12-21; ffmpeg 6 did not)
		m = append(m, "-map", "0:a:0?", "-max_interleave_delta", "500000", "-copyinkf:a")
		if audio != "aac" {
			m = append(m, "-c:a", "aac", "-b:a", "32k")
		}
	}
	return m
}

// lastLine keeps ffmpeg's last error line without leaking the password.
type lastLine struct {
	mu   sync.Mutex
	line string
	cam  *Camera
}

func (l *lastLine) Write(p []byte) (int, error) {
	s := strings.TrimSpace(string(p))
	if s != "" {
		s = hidePass(s, l.cam.pass)
		if i := strings.LastIndex(s, "\n"); i >= 0 {
			s = s[i+1:]
		}
		l.mu.Lock()
		l.line = s
		l.mu.Unlock()
	}
	return len(p), nil
}

// hidePass removes a password (also URL-encoded) from a text, e.g. an ffmpeg error with the camera's address.
func hidePass(s, pass string) string {
	if pass == "" {
		return s
	}
	for _, p := range []string{pass, url.QueryEscape(pass), url.PathEscape(pass), url.UserPassword("x", pass).String()[2:]} {
		if p != "" {
			s = strings.ReplaceAll(s, p, "***")
		}
	}
	return s
}

func (l *lastLine) err(e error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.line != "" {
		return fmt.Errorf("%s", l.line)
	}
	return e
}

// subTooBig: the sub stream is too big for motion detection and phones – or it is the main stream (a Reolink fault:
// with two connections at almost the same moment, the sub stream can send the main stream). At most about 1.3
// megapixels and 2560 pixels on the longest side: 640x480, 1280x720, 1280x960 and wide panoramas such as 1536x432 pass.
func subTooBig(w, h int) bool { return w*h > 1_300_000 || max(w, h) > 2560 }

// wantSound: sound is switched on for the camera, and the stream is not running without it for now (ffmpegIn).
func (r *CamRunner) wantSound(stream string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cam.Audio && !r.mute[stream]
}

// soundSwitch notices that the camera's microphone was switched on or off while a bc stream runs. The stream must then
// start again: a sound track without sound stops the players, and sound without a track is lost. Measured on the camera's
// own clock, so a slow network does not look like silence.
type soundSwitch struct {
	last         uint32
	have         bool
	ran, silence int64 // µs of video since the start and since the last sound
}

func (s *soundSwitch) frame(micros uint32, track bool) (restart bool) {
	if d := int64(micros - s.last); s.have && d < 5_000_000 { // a longer step is a jump in the clock
		s.ran += d
		s.silence += d
	}
	s.last, s.have = micros, true
	return track && s.silence > 10_000_000
}

// sound: sound that first shows up minutes into a stream without a track. Earlier is just a slow start – starting again
// for that could go on forever.
func (s *soundSwitch) sound(track bool) (restart bool) {
	s.silence = 0
	return !track && s.ran > 5*60_000_000
}

// noteAudio logs (once per change) when a camera with sound switched on sends none, or sound that has to be converted.
func (r *CamRunner) noteAudio(stream, codec string) string {
	r.mu.Lock()
	old, seen := r.audioLog[stream]
	if r.audioLog == nil {
		r.audioLog = map[string]string{}
	}
	r.audioLog[stream] = codec
	r.mu.Unlock()
	if seen && old == codec {
		return codec
	}
	switch codec {
	case "aac":
	case "":
		log.Printf("%s/%s: sound is switched on, but the camera sends none – check that its microphone is on", r.cam.ID, stream)
	default:
		log.Printf("%s/%s: the camera's sound is %s – converted to AAC (uses a little CPU; choose AAC in the camera to avoid it)", r.cam.ID, stream, codec)
	}
	return codec
}

// lastCompleteSize: the size of the second newest segment (the newest is still being written).
func lastCompleteSize(dir string) int64 {
	d := filepath.Join(dir, time.Now().UTC().Format("20060102"))
	ents, err := os.ReadDir(d)
	if err != nil || len(ents) < 2 {
		return 0
	}
	fi, err := ents[len(ents)-2].Info()
	if err != nil || time.Since(fi.ModTime()) > 3*time.Minute {
		return 0
	}
	return fi.Size()
}

func probeSize(ctx context.Context, u string) (int, int, error) {
	w, h, _, _, err := probeStream(ctx, u, false)
	return w, h, err
}

// probeStream: the size and codec (h264, hevc …) of a stream's video, and the codec of its sound ("" = none). With sound,
// it listens for 3 s: some cameras announce sound but never send any, and an empty sound track stops the players.
func probeStream(ctx context.Context, u string, sound bool) (w, h int, codec, audio string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"-v", "error", "-rw_timeout", "10000000"}
	if strings.HasPrefix(u, "rtsp:") || strings.HasPrefix(u, "rtsps:") {
		args = []string{"-v", "error", "-rtsp_transport", "tcp", "-timeout", "10000000"}
	}
	if strings.HasPrefix(u, "https:") { // a Reolink's FLV (see inputArgs)
		args = append(args, "-f", "flv")
	}
	if sound {
		args = append(args, "-count_packets", "-read_intervals", "%+3")
	}
	args = append(args, "-show_entries", "stream=codec_type,width,height,codec_name,nb_read_packets", "-of", "json", u)
	out, err := outputWithoutRights(func() *exec.Cmd { return exec.CommandContext(ctx, "ffprobe", args...) })
	if err != nil {
		return 0, 0, "", "", fmt.Errorf("the camera is not responding")
	}
	var p struct {
		Streams []struct {
			Type          string `json:"codec_type"`
			Width, Height int
			Codec         string `json:"codec_name"`
			Packets       string `json:"nb_read_packets"` // left out when none came
		}
	}
	json.Unmarshal(out, &p)
	for _, st := range p.Streams {
		if st.Type == "video" && w == 0 {
			w, h, codec = st.Width, st.Height, st.Codec
		} else if st.Type == "audio" && audio == "" && sound && st.Packets != "" && st.Packets != "0" {
			audio = st.Codec
		}
	}
	if w == 0 {
		return 0, 0, "", "", fmt.Errorf("no video in the sub stream")
	}
	return w, h, codec, audio, nil
}
