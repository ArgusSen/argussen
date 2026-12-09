package main

// Doorbells (Reolink): ArgusSen notices when someone presses the button, so Home Assistant does not need Reolink's own
// integration for it.
//
//   - Found once per camera (and again when its address or login changes): Reolink's HTTP API GetDevInfo says
//     type "BELL" (a D340W says BELL, the RLC cameras IPC). Remembered in the database, so it is known at the next
//     start before the streams begin.
//   - The press comes as Reolink alarm messages (bc/alarm.go): "visitor" while pressed, back to nothing ~15 s later.
//     They are asked for on the sub stream's own bc connection when the sub stream uses bc – no extra login on the
//     camera. Otherwise (sub via RTSP/FLV, or before the stream knew it was a doorbell) a small connection of its
//     own listens (no video).
//   - A press: CamState.Ringing (Home Assistant: binary_sensor …_doorbell, the app's live state), a log line and an
//     event with the label "doorbell" (or the label added to the event that is open), so it can be played back.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"argus/bc"
)

const (
	bellHold     = 15 * time.Second // a doorbell event lasts this long if nothing else is going on
	bellMaxRing  = time.Minute      // "ringing" is switched off by itself after this, whatever the camera says
	bellRetry    = time.Hour        // a camera that could not be asked is asked again after this
	bellListenUp = time.Minute      // a listener that keeps failing waits up to this long before trying again
)

type bellInfo struct {
	key   string // a hash of address and login: a change means a new check
	known bool   // the camera has been asked (bell holds the answer)
	bell  bool
	tried time.Time
}

var bells = struct {
	sync.Mutex
	m      map[string]*bellInfo
	listen map[string]context.CancelFunc // doorbells listened to on a connection of their own
}{m: map[string]*bellInfo{}, listen: map[string]context.CancelFunc{}}

func bellKey(c *Camera) string {
	h := sha256.Sum256([]byte(dnKey(c)))
	return hex.EncodeToString(h[:8])
}

// bellSupported: only Reolink cameras with a login can be asked.
func bellSupported(c *Camera) bool { return c.reolink() && c.user != "" && cameraAPIAllowed(c.Host) }

// bellFor: what is known about the camera (loaded from the database the first time).
func bellFor(set *Settings, c *Camera) *bellInfo {
	k := bellKey(c)
	bells.Lock()
	defer bells.Unlock()
	b := bells.m[c.ID]
	if b != nil && b.key == k {
		return b
	}
	b = &bellInfo{key: k}
	if v := set.GetKV("doorbell:" + c.ID); strings.HasPrefix(v, k+"|") {
		b.known, b.bell = true, strings.HasSuffix(v, "|1")
	}
	bells.m[c.ID] = b
	return b
}

// isDoorbell: whether the camera is known to be a doorbell (no talk with the camera).
func isDoorbell(set *Settings, c *Camera) bool {
	if !bellSupported(c) {
		return false
	}
	b := bellFor(set, c)
	bells.Lock()
	defer bells.Unlock()
	return b.known && b.bell
}

// checkBell asks the camera whether it is a doorbell. Uses the day/night code's session (and its lock, so the two
// never talk to the camera at the same time).
func (s *Server) checkBell(ctx context.Context, c *Camera) (bool, error) {
	d := dnFor(c)
	d.io.Lock()
	defer d.io.Unlock()
	bell := false
	err := d.reolinkDo(ctx, c, func(base, token string) error {
		r, err := reolinkPost(ctx, base, "GetDevInfo", token, map[string]any{})
		if err != nil {
			return err
		}
		var v struct {
			DevInfo struct {
				Type  string `json:"type"`
				Model string `json:"model"`
			} `json:"DevInfo"`
		}
		if json.Unmarshal(r.Value, &v) != nil {
			return errGarbled
		}
		bell = strings.EqualFold(v.DevInfo.Type, "BELL")
		return nil
	})
	return bell, err
}

// doorbellLoop finds the doorbells and keeps a listener on those whose sub stream does not bring the presses.
func (s *Server) doorbellLoop(ctx context.Context) {
	// first after the streams have started: a doorbell whose sub stream brings the presses needs no listener
	select {
	case <-ctx.Done():
		return
	case <-time.After(45 * time.Second):
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		wanted := map[string]bool{}
		for _, c := range cams.All() {
			if !c.Enabled || !bellSupported(c) {
				continue
			}
			b := bellFor(s.ev.settings, c)
			bells.Lock()
			due := !b.known && (b.tried.IsZero() || time.Since(b.tried) >= bellRetry)
			if due {
				b.tried = time.Now()
			}
			bells.Unlock()
			if due {
				cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
				bell, err := s.checkBell(cctx, c)
				cancel()
				if err == nil {
					bells.Lock()
					b.known, b.bell = true, bell
					bells.Unlock()
					v := "0"
					if bell {
						v = "1"
						log.Printf("%s: is a doorbell – ArgusSen listens for the button", c.ID)
					}
					s.ev.settings.SetKV("doorbell:"+c.ID, b.key+"|"+v)
					if bell {
						s.bellChanged(c.ID)
					}
				}
			}
			if isDoorbell(s.ev.settings, c) {
				if rn := s.runner(c.ID); rn != nil && !rn.alarmOnStream.Load() {
					wanted[c.ID] = true
				}
			}
		}
		s.keepListeners(ctx, wanted)
		select {
		case <-ctx.Done():
			s.keepListeners(ctx, nil)
			return
		case <-t.C:
		}
	}
}

// bellChanged: a camera became a doorbell – the integration reads the camera list again, MQTT gets the new sensor.
func (s *Server) bellChanged(id string) {
	hub.publish("cameras", "", map[string]bool{"changed": true})
	if s.ha != nil {
		s.ha.discovery()
	}
}

// keepListeners starts the wanted listeners and stops the others.
func (s *Server) keepListeners(ctx context.Context, wanted map[string]bool) {
	bells.Lock()
	defer bells.Unlock()
	for id, cancel := range bells.listen {
		if !wanted[id] {
			cancel()
			delete(bells.listen, id)
		}
	}
	for id := range wanted {
		if bells.listen[id] != nil {
			continue
		}
		rn := s.runner(id)
		if rn == nil {
			continue
		}
		lctx, cancel := context.WithCancel(ctx)
		bells.listen[id] = cancel
		go s.listenBell(lctx, rn)
	}
}

// listenBell keeps a connection of its own to a doorbell until ctx ends (or the sub stream takes over).
func (s *Server) listenBell(ctx context.Context, rn *CamRunner) {
	wait := 5 * time.Second
	for ctx.Err() == nil {
		c := rn.cam
		started := time.Now()
		err := bc.Events(ctx, fmt.Sprintf("%s:%d", c.Host, c.bcPort()), c.user, c.pass, nil, rn.onAlarm)
		rn.setRinging(false) // the connection is gone – nothing is known
		if ctx.Err() != nil || rn.alarmOnStream.Load() {
			return
		}
		if time.Since(started) > 2*time.Minute {
			wait = 5 * time.Second
		}
		if err != nil {
			log.Printf("%s: doorbell listener: %v – trying again", c.ID, hidePass(err.Error(), c.pass))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if wait *= 2; wait > bellListenUp {
			wait = bellListenUp
		}
	}
}

// onAlarm gets the states of the camera's alarm messages (from the sub stream or a listener).
func (r *CamRunner) onAlarm(states []string) {
	visitor := false
	for _, st := range states {
		if st == "visitor" {
			visitor = true
		}
	}
	if !visitor {
		r.setRinging(false)
		return
	}
	now := time.Now()
	r.mu.Lock()
	was := r.state.Ringing
	r.state.Ringing, r.ringAt = true, now
	r.mu.Unlock()
	if was {
		return
	}
	log.Printf("%s: someone rang the doorbell", r.cam.ID)
	var jpg []byte
	r.withLastFrame(func(f *Frame) {
		if f != nil {
			jpg, _ = frameJPEG(f, 85)
		}
	})
	r.ev.Doorbell(r.cam, now, jpg)
	time.AfterFunc(bellMaxRing, func() { // in case the camera never says it stopped
		r.mu.Lock()
		stale := r.state.Ringing && time.Since(r.ringAt) >= bellMaxRing
		r.mu.Unlock()
		if stale {
			r.setRinging(false)
		}
	})
}

func (r *CamRunner) setRinging(on bool) {
	r.mu.Lock()
	r.state.Ringing = on
	r.mu.Unlock()
}

// Doorbell records a press: the label "doorbell" on the open event, or an event of its own (closed, bellHold long –
// motion within 30 s afterwards is added to it, as for other events).
func (m *EventManager) Doorbell(cam *Camera, at time.Time, jpg []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st[cam.ID]
	if s == nil {
		s = &camEvState{}
		m.st[cam.ID] = s
	}
	if e := s.open; e != nil {
		if !contains(e.Labels, "doorbell") {
			e.Labels = append(e.Labels, "doorbell")
			sort.Strings(e.Labels)
			m.save(e, nil, false)
			if m.OnEvent != nil {
				m.OnEvent(*e)
			}
		}
		return
	}
	e := &Event{Cam: cam.ID, Start: at, End: at.Add(bellHold), Labels: []string{"doorbell"}}
	m.save(e, jpg, jpg != nil)
	s.lastClosed = e
	log.Printf("%s: event %d started by the doorbell", cam.ID, e.ID)
	if m.OnEvent != nil {
		m.OnEvent(*e)
	}
}
