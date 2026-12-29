package main

// Day/night mode per camera: auto (the camera decides), color (always day mode) or blackwhite (always night mode with
// infrared). It is meant for automations in Home Assistant, e.g. black-and-white from sunset to sunrise, so passing car
// lights do not switch the camera to day mode in the middle of the night.
//
// ArgusSen never changes the mode by itself – it only reads it (shown in the integration) and sets it when asked to
// (PUT /api/admin/cameras/{id}/daynight). The camera keeps the setting itself, also after a restart.
//
// How: Reolink cameras through their own HTTP API (GetIsp/SetIsp, https first and then http). Their ONVIF imaging
// service cannot be used: it only offers AUTO/OFF (no forced colour) and some models (D340W doorbell) report the wrong
// state there. Other cameras added via ONVIF use the ONVIF imaging service (IrCutFilter AUTO/ON/OFF) – only the modes
// the camera lists are offered. Cameras with addresses given by hand (kind "rtsp") have no day/night control.
//
// The login is never put into a URL (errors from Go's HTTP client contain the whole URL, and they could end up in the
// log): Reolink is logged in with cmd=Login (the password in the POST body) and logged out again after each round, so
// ArgusSen does not use up the camera's few API sessions.

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// The modes ArgusSen knows (the integration translates them).
const (
	dnAuto       = "auto"
	dnColor      = "color"
	dnBlackWhite = "blackwhite"
)

// dnCam: one camera. The fields under io are only used while io is held – for the whole talk with the camera, which
// can take many seconds when it does not answer. What the rest of ArgusSen reads (the camera list, the loop) is copied
// to the fields under mu after each talk, so reading it never waits for a camera.
type dnCam struct {
	key string // host, login and kind – when they change, everything is found again

	io    sync.Mutex
	via   string   // "https", "http" (Reolink API) or "onvif"; "" = not found (yet)
	modes []string // the modes the camera offers (empty = no day/night control)
	mode  string   // the current mode
	// the IR lights (Reolink only): "auto" or "off" (some models also "on"); irModes empty = no IR control
	ir      string
	irModes []string
	// ONVIF only
	onvif   *onvifClient
	imaging string // imaging service address
	source  string // video source token

	mu         sync.Mutex
	pubMode    string
	pubModes   []string
	pubIR      string
	pubIRModes []string
	checked    time.Time // last time the camera was asked
	ok         bool      // the last attempt worked
}

// publish copies the result of a talk with the camera to what the rest of ArgusSen reads. d.io is held.
func (d *dnCam) publish(ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.checked, d.ok = time.Now(), ok
	if len(d.modes) == 0 {
		d.pubMode, d.pubModes = "", nil
	} else {
		d.pubMode, d.pubModes = d.mode, slices.Clone(d.modes)
	}
	if len(d.irModes) == 0 {
		d.pubIR, d.pubIRModes = "", nil
	} else {
		d.pubIR, d.pubIRModes = d.ir, slices.Clone(d.irModes)
	}
}

// irState: the IR lights' setting and the settings on offer as last read (both empty without IR control).
func irState(id string) (mode string, modes []string) {
	dayNight.Lock()
	d := dayNight.m[id]
	dayNight.Unlock()
	if d == nil {
		return "", nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pubIR, slices.Clone(d.pubIRModes)
}

var dayNight = struct {
	sync.Mutex
	m map[string]*dnCam
}{m: map[string]*dnCam{}}

func dnKey(c *Camera) string {
	return fmt.Sprintf("%s|%s|%d|%s|%s", c.Host, c.Kind, c.OnvifPort, c.user, c.pass)
}

func dnFor(c *Camera) *dnCam {
	dayNight.Lock()
	defer dayNight.Unlock()
	d := dayNight.m[c.ID]
	if k := dnKey(c); d == nil || d.key != k {
		d = &dnCam{key: k}
		dayNight.m[c.ID] = d
	}
	return d
}

// dnState: the mode and the modes on offer as last read (both empty if the camera has no day/night control).
func dnState(id string) (mode string, modes []string) {
	dayNight.Lock()
	d := dayNight.m[id]
	dayNight.Unlock()
	if d == nil {
		return "", nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pubMode, slices.Clone(d.pubModes)
}

func dnForget(id string) {
	dayNight.Lock()
	delete(dayNight.m, id)
	dayNight.Unlock()
}

// dnSupported: whether ArgusSen can try day/night control on the camera at all.
func dnSupported(c *Camera) bool {
	return c.user != "" && (c.reolink() || c.Kind == "onvif") && cameraAPIAllowed(c.Host)
}

// cameraAPIAllowed: whether ArgusSen may send the camera's login to its HTTP API (and ONVIF) on this address – only
// on the local network. A camera reached over the internet through port forwarding (RTSP only) would get the login
// sent to whatever answers there (the router's own page), maybe even without encryption.
func cameraAPIAllowed(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	}
	// a host name: looked up at most every 10 minutes (this is asked every second for MQTT and the camera list)
	apiAllowedCache.Lock()
	c, ok := apiAllowedCache.m[host]
	apiAllowedCache.Unlock()
	if ok && time.Since(c.at) < 10*time.Minute {
		return c.ok
	}
	allowed := hostIsLocal(host)
	apiAllowedCache.Lock()
	apiAllowedCache.m[host] = struct {
		ok bool
		at time.Time
	}{allowed, time.Now()}
	apiAllowedCache.Unlock()
	return allowed
}

var apiAllowedCache = struct {
	sync.Mutex
	m map[string]struct {
		ok bool
		at time.Time
	}
}{m: map[string]struct {
	ok bool
	at time.Time
}{}}

// hostIsLocal: whether every address the name resolves to is on the local network.
func hostIsLocal(host string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if !a.IP.IsPrivate() && !a.IP.IsLoopback() && !a.IP.IsLinkLocalUnicast() {
			return false
		}
	}
	return true
}

// dayNightLoop reads the mode of the switched-on cameras now and then (every 10 minutes; a camera that did not answer
// or has no day/night control is tried again after an hour), so a change made in the camera's own app is also seen.
func (s *Server) dayNightLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		for _, c := range cams.All() {
			if !c.Enabled || !dnSupported(c) {
				dnForget(c.ID)
				continue
			}
			d := dnFor(c)
			d.mu.Lock()
			wait := 10 * time.Minute
			if !d.ok || len(d.pubModes) == 0 {
				wait = time.Hour
			}
			due := d.checked.IsZero() || time.Since(d.checked) >= wait
			d.mu.Unlock()
			if due {
				s.dnRefresh(ctx, c)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// dnRefresh reads the camera's mode and tells the integration (and MQTT) if it changed.
func (s *Server) dnRefresh(ctx context.Context, c *Camera) {
	d := dnFor(c)
	d.io.Lock()
	before, beforeModes := dnState(c.ID)
	irBefore, irBeforeModes := irState(c.ID)
	err := d.read(ctx, c)
	after, afterModes := dnState(c.ID)
	irAfter, irAfterModes := irState(c.ID)
	d.io.Unlock()
	if err != nil && len(beforeModes) > 0 {
		log.Printf("%s: could not read the day/night mode: %v", c.ID, err)
	}
	if before != after || !slices.Equal(beforeModes, afterModes) || irBefore != irAfter || !slices.Equal(irBeforeModes, irAfterModes) {
		s.dnPublish(c.ID, (len(beforeModes) > 0) != (len(afterModes) > 0) || (len(irBeforeModes) > 0) != (len(irAfterModes) > 0))
	}
}

// dnPublish sends the mode to the integration (/api/stream) and to MQTT; control gained or lost = new MQTT discovery.
func (s *Server) dnPublish(id string, gainedOrLost bool) {
	mode, modes := dnState(id)
	if modes == nil {
		modes = []string{}
	}
	ir, irModes := irState(id)
	if irModes == nil {
		irModes = []string{}
	}
	hub.publish("daynight", id, map[string]any{"id": id, "mode": mode, "modes": modes, "ir": ir, "ir_modes": irModes})
	if s.ha != nil {
		s.ha.dayNight(id, gainedOrLost)
	}
}

var dnHTTP = &http.Client{
	Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, CipherSuites: cameraCiphers()}, // self-signed certificates
		Proxy:           nil,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// cameraCiphers: Go's own cipher suites plus the RSA key exchange ones, which Go no longer offers by default – older
// Reolink firmware (RLC-520, RLC-410) only speaks TLS_RSA_WITH_AES_128_GCM_SHA256. Used only towards the cameras.
func cameraCiphers() []uint16 {
	var ids []uint16
	for _, c := range tls.CipherSuites() {
		ids = append(ids, c.ID)
	}
	return append(ids, tls.TLS_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_RSA_WITH_AES_128_CBC_SHA, tls.TLS_RSA_WITH_AES_256_CBC_SHA)
}

// read finds the camera's day/night control (the first time) and reads the mode. d.io is held.
func (d *dnCam) read(ctx context.Context, c *Camera) error {
	var err error
	if c.reolink() {
		err = d.reolinkRead(ctx, c)
	} else {
		err = d.onvifRead(ctx, c)
	}
	d.publish(err == nil)
	return err
}

// set changes the mode and reads it back. d.io is held.
func (d *dnCam) set(ctx context.Context, c *Camera, mode string) error {
	if d.via == "" || len(d.modes) == 0 {
		if err := d.read(ctx, c); err != nil {
			return err
		}
	}
	if !slices.Contains(d.modes, mode) {
		return errors.New("the camera does not offer this day/night mode")
	}
	var err error
	if d.via == "onvif" {
		err = d.onvifSet(ctx, mode)
	} else {
		err = d.reolinkSet(ctx, c, mode)
	}
	if err != nil {
		d.publish(false)
		return err
	}
	if d.via == "onvif" {
		return d.read(ctx, c)
	}
	d.publish(true)
	return nil
}

// ---- Reolink HTTP API ----

var reolinkModes = map[string]string{"Auto": dnAuto, "Color": dnColor, "Black&White": dnBlackWhite}

func reolinkValue(mode string) string {
	for k, v := range reolinkModes {
		if v == mode {
			return k
		}
	}
	return ""
}

type reolinkResp struct {
	Cmd   string          `json:"cmd"`
	Code  int             `json:"code"`
	Value json.RawMessage `json:"value"`
	Range json.RawMessage `json:"range"`
	Error *struct {
		Detail  string `json:"detail"`
		RspCode int    `json:"rspCode"`
	} `json:"error"`
}

var (
	errNoAnswer = errors.New("the camera is not responding")
	// Older Reolink firmware (RLC-520/RLC-410 v3.0.0.660) now and then answers with an unreadable (encrypted-looking)
	// body or "please login first" right after a login – measured on 3 cameras: about 1 in 8 sessions. Tried again.
	errGarbled = errors.New("the camera gave an unreadable answer")
	errSession = errors.New("the camera dropped the login")
)

// reolinkPost sends one command. The token (if any) goes in the query – never the password.
func reolinkPost(ctx context.Context, base, cmd, token string, param any) (*reolinkResp, error) {
	q := url.Values{"cmd": {cmd}}
	if token != "" {
		q.Set("token", token)
	}
	action := 0
	if strings.HasPrefix(cmd, "Get") {
		action = 1 // also return the range (the values the camera accepts)
	}
	body, _ := json.Marshal([]map[string]any{{"cmd": cmd, "action": action, "param": param}})
	limit := 8 * time.Second
	if strings.HasPrefix(cmd, "Set") {
		limit = 15 * time.Second // some cameras answer after 8 s (reolinkChange)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/api.cgi?"+q.Encode(), bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid camera address")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := dnHTTP.Do(req)
	if err != nil {
		return nil, errNoAnswer
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("the camera answered HTTP %d", resp.StatusCode)
	}
	var out []reolinkResp
	if json.Unmarshal(data, &out) != nil || len(out) == 0 {
		return nil, errGarbled
	}
	r := &out[0]
	if r.Code != 0 {
		if r.Error != nil && strings.Contains(strings.ToLower(r.Error.Detail), "login first") {
			return r, errSession
		}
		if r.Error != nil {
			return r, fmt.Errorf("Reolink API: %s", r.Error.Detail)
		}
		return r, fmt.Errorf("Reolink API: code %d", r.Code)
	}
	return r, nil
}

// reolinkDo runs f in a session and tries again (up to 3 times in all, 1 s apart) when the camera garbled an answer
// or dropped the login. A refused login is never tried again (the camera would lock the account).
func (d *dnCam) reolinkDo(ctx context.Context, c *Camera, f func(base, token string) error) error {
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return err
			case <-time.After(time.Second):
			}
		}
		if err = d.reolinkSession(ctx, c, f); !errors.Is(err, errGarbled) && !errors.Is(err, errSession) {
			return err
		}
	}
	return err
}

// reolinkSession logs in, runs f and logs out again. With via unknown, https is tried first and then http (only
// when https does not answer at all).
func (d *dnCam) reolinkSession(ctx context.Context, c *Camera, f func(base, token string) error) error {
	schemes := []string{"https", "http"}
	if d.via == "https" || d.via == "http" {
		schemes = []string{d.via}
	}
	var lastErr error
	for _, sch := range schemes {
		base := sch + "://" + c.Host
		login := map[string]any{"User": map[string]string{"Version": "0", "userName": c.user, "password": c.pass}}
		r, err := reolinkPost(ctx, base, "Login", "", login)
		if err != nil {
			lastErr = err
			if errors.Is(err, errNoAnswer) {
				continue
			}
			return err // the camera answered on this scheme (refused, garbled …)
		}
		var v struct {
			Token struct {
				Name string `json:"name"`
			} `json:"Token"`
		}
		if json.Unmarshal(r.Value, &v) != nil || v.Token.Name == "" {
			return errGarbled
		}
		d.via = sch
		err = f(base, v.Token.Name)
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		reolinkPost(lctx, base, "Logout", v.Token.Name, map[string]any{})
		cancel()
		return err
	}
	if d.via == "https" || d.via == "http" {
		d.via = "" // try both again next time (the camera's settings may have changed)
	}
	return lastErr
}

// reolinkGetIsp reads the mode and the modes on offer.
func (d *dnCam) reolinkGetIsp(ctx context.Context, base, token string) error {
	r, err := reolinkPost(ctx, base, "GetIsp", token, map[string]any{"channel": 0})
	if err != nil {
		if r != nil && !errors.Is(err, errSession) { // the camera has no ISP settings
			d.modes, d.mode = nil, ""
			return nil
		}
		return err
	}
	var v struct {
		Isp struct {
			DayNight string `json:"dayNight"`
		} `json:"Isp"`
	}
	var rg struct {
		Isp struct {
			DayNight []string `json:"dayNight"`
		} `json:"Isp"`
	}
	json.Unmarshal(r.Value, &v)
	json.Unmarshal(r.Range, &rg)
	modes := []string{}
	for _, m := range rg.Isp.DayNight {
		if x := reolinkModes[m]; x != "" && !slices.Contains(modes, x) {
			modes = append(modes, x)
		}
	}
	d.modes, d.mode = modes, reolinkModes[v.Isp.DayNight]
	if d.mode == "" || len(d.modes) < 2 {
		d.modes, d.mode = nil, "" // unknown value, or nothing to choose between
	}
	return nil
}

func (d *dnCam) reolinkRead(ctx context.Context, c *Camera) error {
	return d.reolinkDo(ctx, c, func(base, token string) error {
		if err := d.reolinkGetIsp(ctx, base, token); err != nil {
			return err
		}
		return d.reolinkGetIr(ctx, base, token)
	})
}

var reolinkIR = map[string]string{"Auto": "auto", "Off": "off", "On": "on"}

// reolinkGetIr reads the IR lights' setting and the settings on offer (GetIrLights). A camera without it: no IR control.
func (d *dnCam) reolinkGetIr(ctx context.Context, base, token string) error {
	r, err := reolinkPost(ctx, base, "GetIrLights", token, map[string]any{"channel": 0})
	if err != nil {
		if r != nil && !errors.Is(err, errSession) {
			d.irModes, d.ir = nil, ""
			return nil
		}
		return err
	}
	var v, rg struct {
		IrLights struct {
			State json.RawMessage `json:"state"`
		} `json:"IrLights"`
	}
	json.Unmarshal(r.Value, &v)
	json.Unmarshal(r.Range, &rg)
	var cur string
	var offered []string
	json.Unmarshal(v.IrLights.State, &cur)
	json.Unmarshal(rg.IrLights.State, &offered)
	modes := []string{}
	for _, m := range offered {
		if x := reolinkIR[m]; x != "" && !slices.Contains(modes, x) {
			modes = append(modes, x)
		}
	}
	d.irModes, d.ir = modes, reolinkIR[cur]
	if d.ir == "" || len(d.irModes) < 2 {
		d.irModes, d.ir = nil, ""
	}
	return nil
}

// setIR changes the IR lights and reads them back in the same session. d.io is held.
func (d *dnCam) setIR(ctx context.Context, c *Camera, mode string) error {
	if !c.reolink() {
		return errors.New("the camera has no IR light control")
	}
	if d.via == "" || len(d.irModes) == 0 {
		if err := d.read(ctx, c); err != nil {
			return err
		}
	}
	if !slices.Contains(d.irModes, mode) {
		return errors.New("the camera does not offer this IR light setting")
	}
	value := ""
	for k, v := range reolinkIR {
		if v == mode {
			value = k
		}
	}
	err := d.reolinkChange(ctx, c, "SetIrLights", map[string]any{"IrLights": map[string]any{"channel": 0, "state": value}},
		mode, &d.ir, &d.irModes, d.reolinkGetIr)
	d.publish(err == nil)
	return err
}

func (d *dnCam) reolinkSet(ctx context.Context, c *Camera, mode string) error {
	return d.reolinkChange(ctx, c, "SetIsp", map[string]any{"Isp": map[string]any{"channel": 0, "dayNight": reolinkValue(mode)}},
		mode, &d.mode, &d.modes, d.reolinkGetIsp)
}

// reolinkChange changes a setting to want and reads it back (into now and modes) in the same session. What the camera is
// set to afterwards counts: some (RLC-820A, E1 Pro) change it at once, think for 8 s and then answer "set config failed".
// If only the reading back fails, the setting the camera accepted is used.
func (d *dnCam) reolinkChange(ctx context.Context, c *Camera, cmd string, param any, want string, now *string, modes *[]string,
	read func(ctx context.Context, base, token string) error) error {
	done := false
	return d.reolinkDo(ctx, c, func(base, token string) error {
		var refused error
		if !done {
			_, refused = reolinkPost(ctx, base, cmd, token, param)
			if errors.Is(refused, errGarbled) || errors.Is(refused, errSession) {
				return refused // tried again
			}
			done = refused == nil
		}
		before := *modes
		if err := read(ctx, base, token); err != nil || *now == "" {
			if *modes = before; refused == nil {
				*now = want
			}
			return refused
		}
		if *now == want {
			return nil
		}
		return refused
	})
}

// ---- ONVIF imaging (other brands) ----

var onvifModes = map[string]string{"AUTO": dnAuto, "ON": dnColor, "OFF": dnBlackWhite} // ON = the IR cut filter is in

func onvifValue(mode string) string {
	for k, v := range onvifModes {
		if v == mode {
			return k
		}
	}
	return ""
}

const imagingNS = `xmlns:timg="http://www.onvif.org/ver20/imaging/wsdl"`

func (d *dnCam) onvifRead(ctx context.Context, c *Camera) error {
	if d.onvif == nil {
		if err := d.onvifFind(ctx, c); err != nil {
			return err
		}
		if d.imaging == "" {
			return nil // no imaging service: no day/night control
		}
	}
	var st struct {
		IrCut string `xml:"Body>GetImagingSettingsResponse>ImagingSettings>IrCutFilter"`
	}
	body := `<timg:GetImagingSettings ` + imagingNS + `><timg:VideoSourceToken>` + xmlEscape(d.source) + `</timg:VideoSourceToken></timg:GetImagingSettings>`
	if err := d.onvif.call(ctx, d.imaging, body, true, &st); err != nil {
		d.onvif = nil // find the service again next time
		return err
	}
	d.mode = onvifModes[strings.TrimSpace(st.IrCut)]
	if d.mode == "" {
		d.modes = nil
	}
	return nil
}

// onvifFind finds the imaging service, the video source and the IR cut filter modes the camera offers.
func (d *dnCam) onvifFind(ctx context.Context, c *Camera) error {
	d.modes, d.mode, d.imaging, d.source = nil, "", "", ""
	var lastErr error = errors.New("the camera does not answer ONVIF")
	for _, port := range ptzPorts(c) {
		o := newOnvif(c.Host, port, c.user, c.pass)
		if o.syncClock(ctx) != nil {
			continue
		}
		var caps struct {
			Imaging string `xml:"Body>GetCapabilitiesResponse>Capabilities>Imaging>XAddr"`
			Media   string `xml:"Body>GetCapabilitiesResponse>Capabilities>Media>XAddr"`
		}
		if err := o.call(ctx, o.xaddr, `<tds:GetCapabilities><tds:Category>All</tds:Category></tds:GetCapabilities>`, true, &caps); err != nil {
			lastErr = err
			continue
		}
		d.via, d.onvif = "onvif", o
		imaging, media := fixHost(strings.TrimSpace(caps.Imaging), c.Host), fixHost(strings.TrimSpace(caps.Media), c.Host)
		if imaging == "" || media == "" {
			return nil
		}
		var vs struct {
			Sources []struct {
				Token string `xml:"token,attr"`
			} `xml:"Body>GetVideoSourcesResponse>VideoSources"`
		}
		if err := o.call(ctx, media, `<trt:GetVideoSources/>`, true, &vs); err != nil || len(vs.Sources) == 0 {
			return err
		}
		var opt struct {
			Modes []string `xml:"Body>GetOptionsResponse>ImagingOptions>IrCutFilterModes"`
		}
		body := `<timg:GetOptions ` + imagingNS + `><timg:VideoSourceToken>` + xmlEscape(vs.Sources[0].Token) + `</timg:VideoSourceToken></timg:GetOptions>`
		if err := o.call(ctx, imaging, body, true, &opt); err != nil {
			return nil // no imaging options: no day/night control
		}
		for _, m := range opt.Modes {
			if x := onvifModes[strings.TrimSpace(m)]; x != "" && !slices.Contains(d.modes, x) {
				d.modes = append(d.modes, x)
			}
		}
		if len(d.modes) < 2 {
			d.modes = nil
			return nil
		}
		d.imaging, d.source = imaging, vs.Sources[0].Token
		return nil
	}
	return lastErr
}

func (d *dnCam) onvifSet(ctx context.Context, mode string) error {
	if d.onvif == nil || d.imaging == "" {
		return errors.New("the camera does not answer ONVIF")
	}
	body := `<timg:SetImagingSettings ` + imagingNS + ` xmlns:tt="http://www.onvif.org/ver10/schema"><timg:VideoSourceToken>` +
		xmlEscape(d.source) + `</timg:VideoSourceToken><timg:ImagingSettings><tt:IrCutFilter>` + onvifValue(mode) +
		`</tt:IrCutFilter></timg:ImagingSettings><timg:ForcePersistence>true</timg:ForcePersistence></timg:SetImagingSettings>`
	var out struct{}
	return d.onvif.call(ctx, d.imaging, body, true, &out)
}

// ---- API ----

// applyDayNight sets a camera's day/night mode (from the API or MQTT) and tells the integration and MQTT.
func (s *Server) applyDayNight(ctx context.Context, id, mode, by string) (string, []string, int, error) {
	c := cams.Get(id)
	if c == nil {
		return "", nil, 404, errors.New("the camera does not exist")
	}
	if mode != dnAuto && mode != dnColor && mode != dnBlackWhite {
		return "", nil, 400, errors.New("invalid day/night mode")
	}
	if !dnSupported(c) {
		return "", nil, 400, errors.New("the camera has no day/night control")
	}
	d := dnFor(c)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, before := dnState(id)
	d.io.Lock()
	err := d.set(ctx, c, mode)
	d.io.Unlock()
	now, modes := dnState(id)
	if err != nil {
		return now, modes, 502, err
	}
	log.Printf("Camera %s set to day/night mode %s by %s", id, mode, by)
	s.dnPublish(id, (len(before) > 0) != (len(modes) > 0))
	return now, modes, 200, nil
}

// PUT /api/admin/cameras/{id}/daynight {"mode": "auto"|"color"|"blackwhite"}: sets the camera's day/night mode –
// used by the Home Assistant integration's select, so automations can e.g. force night mode after sunset.
// applyIR sets a camera's IR lights (auto/off) – from the app's API and from Home Assistant.
func (s *Server) applyIR(ctx context.Context, id, mode, by string) (string, []string, int, error) {
	c := cams.Get(id)
	if c == nil {
		return "", nil, 404, errors.New("the camera does not exist")
	}
	if mode != "auto" && mode != "off" && mode != "on" {
		return "", nil, 400, errors.New("invalid IR light setting")
	}
	if !dnSupported(c) || !c.reolink() {
		return "", nil, 400, errors.New("the camera has no IR light control")
	}
	d := dnFor(c)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, before := irState(id)
	d.io.Lock()
	err := d.setIR(ctx, c, mode)
	d.io.Unlock()
	now, modes := irState(id)
	if err != nil {
		return now, modes, 502, err
	}
	log.Printf("Camera %s IR lights set to %s by %s", id, mode, by)
	s.dnPublish(id, (len(before) > 0) != (len(modes) > 0))
	return now, modes, 200, nil
}

// setCamIR: PUT /api/admin/cameras/{id}/ir {"mode": "auto"|"off"}.
func (s *Server) setCamIR(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode string `json:"mode"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	mode, modes, code, err := s.applyIR(r.Context(), id, in.Mode, userOf(r).Name)
	if err != nil {
		jsonErr(w, code, err.Error())
		return
	}
	writeJSON(w, map[string]any{"id": id, "ir": mode, "ir_modes": modes})
}

func (s *Server) setCamDayNight(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode string `json:"mode"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	mode, modes, code, err := s.applyDayNight(r.Context(), id, in.Mode, userOf(r).Name)
	if err != nil {
		jsonErr(w, code, err.Error())
		return
	}
	writeJSON(w, map[string]any{"id": id, "mode": mode, "modes": modes})
}
