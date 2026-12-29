package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeReolink is a small stand-in for a Reolink camera's HTTP API (Login/Logout/GetIsp/SetIsp).
type fakeReolink struct {
	mu        sync.Mutex
	user      string
	pass      string
	dayNight  string
	rangeDN   []string
	urls      []string // every request's URL (to check that the password never is in one)
	bodies    []string
	logins    int
	logouts   int
	noIsp     bool
	garble    int    // the next N answers to GetIsp/SetIsp are unreadable (as older Reolink firmware does now and then)
	dropped   int    // the next N GetIsp/SetIsp say "please login first"
	garbleGet int    // the next N GetIsp only are unreadable
	afterSet  string // what comes instead of "ok" when a setting was changed: "failed" or "cut" (the connection)
	stuck     bool   // a setting is not changed: "set config failed"
	ir        string // the IR lights: "Auto" or "Off" ("" = the camera has no IR lights)
}

func (f *fakeReolink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.urls = append(f.urls, r.URL.String())
	f.bodies = append(f.bodies, string(body))
	var req []struct {
		Cmd    string          `json:"cmd"`
		Action int             `json:"action"`
		Param  json.RawMessage `json:"param"`
	}
	json.Unmarshal(body, &req)
	if len(req) != 1 || req[0].Cmd != r.URL.Query().Get("cmd") {
		w.Write([]byte(`[{"cmd":"?","code":1,"error":{"detail":"bad request","rspCode":-1}}]`))
		return
	}
	fail := func(detail string) {
		json.NewEncoder(w).Encode([]map[string]any{{"cmd": req[0].Cmd, "code": 1, "error": map[string]any{"detail": detail, "rspCode": -6}}})
	}
	ok := func(v, rg any) {
		m := map[string]any{"cmd": req[0].Cmd, "code": 0, "value": v}
		if rg != nil {
			m["range"] = rg
		}
		json.NewEncoder(w).Encode([]map[string]any{m})
	}
	if req[0].Cmd == "GetIsp" && f.garbleGet > 0 {
		f.garbleGet--
		w.Write([]byte("rWqh6nEPMbEz1fYSjvgZ6+PBeEpZ5pa1WetFGPfy"))
		return
	}
	if (req[0].Cmd == "GetIsp" || req[0].Cmd == "SetIsp") && f.garble > 0 {
		f.garble--
		w.Write([]byte("79bGqcWUuO99p+mrWBMRCRM3RsXZUIFog71aJxzGU1Wkq8lCMEaMzsfaSEPFQVLN"))
		return
	}
	if (req[0].Cmd == "GetIsp" || req[0].Cmd == "SetIsp") && f.dropped > 0 {
		f.dropped--
		fail("please login first")
		return
	}
	if req[0].Cmd != "Login" && r.URL.Query().Get("token") != "tok123" {
		fail("please login first")
		return
	}
	if strings.HasPrefix(req[0].Cmd, "Set") {
		if f.stuck {
			fail("set config failed")
			return
		}
		if how := f.afterSet; how != "" {
			ok = func(any, any) {
				if how == "cut" {
					panic(http.ErrAbortHandler)
				}
				fail("set config failed")
			}
		}
	}
	switch req[0].Cmd {
	case "Login":
		var p struct {
			User struct {
				UserName string `json:"userName"`
				Password string `json:"password"`
			} `json:"User"`
		}
		json.Unmarshal(req[0].Param, &p)
		if p.User.UserName != f.user || p.User.Password != f.pass {
			fail("login failed")
			return
		}
		f.logins++
		ok(map[string]any{"Token": map[string]any{"leaseTime": 3600, "name": "tok123"}}, nil)
	case "Logout":
		f.logouts++
		ok(map[string]any{"rspCode": 200}, nil)
	case "GetIsp":
		if f.noIsp {
			fail("not support")
			return
		}
		if req[0].Action != 1 {
			ok(map[string]any{"Isp": map[string]any{"channel": 0, "dayNight": f.dayNight}}, nil)
			return
		}
		ok(map[string]any{"Isp": map[string]any{"channel": 0, "dayNight": f.dayNight, "antiFlicker": "Outdoor"}},
			map[string]any{"Isp": map[string]any{"dayNight": f.rangeDN}})
	case "SetIsp":
		var p struct {
			Isp map[string]any `json:"Isp"`
		}
		json.Unmarshal(req[0].Param, &p)
		v, _ := p.Isp["dayNight"].(string)
		if !slices.Contains(f.rangeDN, v) {
			fail("param error")
			return
		}
		f.dayNight = v
		ok(map[string]any{"rspCode": 200}, nil)
	case "GetIrLights":
		if f.ir == "" {
			fail("not support")
			return
		}
		ok(map[string]any{"IrLights": map[string]any{"state": f.ir}}, map[string]any{"IrLights": map[string]any{"state": []string{"Auto", "Off"}}})
	case "SetIrLights":
		var p struct {
			IrLights struct {
				Channel int    `json:"channel"`
				State   string `json:"state"`
			} `json:"IrLights"`
		}
		json.Unmarshal(req[0].Param, &p)
		if f.ir == "" || (p.IrLights.State != "Auto" && p.IrLights.State != "Off") {
			fail("param error")
			return
		}
		f.ir = p.IrLights.State
		ok(map[string]any{"rspCode": 200}, nil)
	default:
		fail("not support")
	}
}

func newFakeReolink() *fakeReolink {
	return &fakeReolink{user: "admin", pass: "s3cret&pw", dayNight: "Auto", rangeDN: []string{"Auto", "Color", "Black&White"}, ir: "Auto"}
}

func testCam(host string) *Camera {
	return &Camera{ID: "cam1", Host: host, Enabled: true, user: "admin", pass: "s3cret&pw"}
}

func (f *fakeReolink) checkNoSecrets(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.urls {
		if strings.Contains(u, "s3cret") || strings.Contains(strings.ToLower(u), "password") {
			t.Fatalf("the password is in a URL: %s", u)
		}
	}
	if f.logins != f.logouts {
		t.Fatalf("%d logins but %d logouts – the camera's API sessions would run out", f.logins, f.logouts)
	}
}

func TestDayNightReolinkHTTPS(t *testing.T) {
	f := newFakeReolink()
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c := testCam(strings.TrimPrefix(srv.URL, "https://"))
	d := &dnCam{}
	ctx := context.Background()
	if err := d.read(ctx, c); err != nil {
		t.Fatal(err)
	}
	if d.via != "https" || d.mode != dnAuto || !slices.Equal(d.modes, []string{dnAuto, dnColor, dnBlackWhite}) {
		t.Fatalf("via %q mode %q modes %v", d.via, d.mode, d.modes)
	}
	if err := d.set(ctx, c, dnBlackWhite); err != nil {
		t.Fatal(err)
	}
	if f.dayNight != "Black&White" || d.mode != dnBlackWhite {
		t.Fatalf("camera %q, read back %q", f.dayNight, d.mode)
	}
	// SetIsp sends only the channel and the day/night mode – the camera keeps its other ISP settings
	var setBody string
	for _, b := range f.bodies {
		if strings.Contains(b, `"SetIsp"`) {
			setBody = b
		}
	}
	if !strings.Contains(setBody, `"Isp":{"channel":0,"dayNight":"Black`+"\\u0026"+`White"}`) || !strings.Contains(setBody, `"action":0`) {
		t.Fatalf("SetIsp body: %s", setBody)
	}
	if err := d.set(ctx, c, dnColor); err != nil || f.dayNight != "Color" {
		t.Fatalf("color: %v %q", err, f.dayNight)
	}
	f.checkNoSecrets(t)
}

func TestDayNightReolinkHTTPOnly(t *testing.T) {
	// e.g. RLC-820A and E1 Pro: HTTPS is switched off, only http answers
	f := newFakeReolink()
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := testCam(strings.TrimPrefix(srv.URL, "http://"))
	d := &dnCam{}
	if err := d.read(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if d.via != "http" || d.mode != dnAuto || len(d.modes) != 3 {
		t.Fatalf("via %q mode %q modes %v", d.via, d.mode, d.modes)
	}
	f.checkNoSecrets(t)
}

func TestDayNightWrongLogin(t *testing.T) {
	f := newFakeReolink()
	f.pass = "other"
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c := testCam(strings.TrimPrefix(srv.URL, "https://"))
	d := &dnCam{}
	err := d.read(context.Background(), c)
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err = %v", err)
	}
	if d.ok || len(d.modes) != 0 {
		t.Fatal("a failed login must not give day/night control")
	}
	f.checkNoSecrets(t)
}

func TestDayNightNoCamera(t *testing.T) {
	// nothing listens: the error must not contain the address with a token or a password
	d := &dnCam{}
	c := testCam("127.0.0.1:1")
	err := d.read(context.Background(), c)
	if err == nil || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("err = %v", err)
	}
}

func TestDayNightUnsupported(t *testing.T) {
	// a camera without ISP settings, and one with only one mode, has no day/night control
	for _, tc := range []struct {
		noIsp bool
		rg    []string
	}{{true, nil}, {false, []string{"Auto"}}} {
		f := newFakeReolink()
		f.noIsp, f.rangeDN = tc.noIsp, tc.rg
		srv := httptest.NewTLSServer(f)
		c := testCam(strings.TrimPrefix(srv.URL, "https://"))
		d := &dnCam{}
		if err := d.read(context.Background(), c); err != nil {
			t.Fatal(err)
		}
		if len(d.modes) != 0 || d.mode != "" {
			t.Fatalf("modes %v mode %q", d.modes, d.mode)
		}
		if err := d.set(context.Background(), c, dnBlackWhite); err == nil {
			t.Fatal("set must fail without day/night control")
		}
		f.checkNoSecrets(t)
		srv.Close()
	}
}

func TestDayNightAPI(t *testing.T) {
	s := newTestServer(t)
	f := newFakeReolink()
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c := testCam(strings.TrimPrefix(srv.URL, "https://"))
	c.Name, c.Enabled = "Cam 1", false // not started (no ffmpeg in the test)
	if err := cams.Save(c); err != nil {
		t.Fatal(err)
	}
	defer dnForget(c.ID)
	addUser(t, s, "boss", hashPassword("good password"), true, "*")
	addUser(t, s, "anna", hashPassword("good password"), false, "*")
	h := s.routes()
	put := func(user, body string) *httptest.ResponseRecorder {
		tok, _, err := s.auth.Login("10.0.0.1", user, "good password", "test")
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("PUT", "/api/admin/cameras/cam1/daynight", strings.NewReader(body))
		r.RemoteAddr = "10.0.0.1:5000"
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := put("anna", `{"mode":"blackwhite"}`); w.Code == 200 || f.dayNight != "Auto" {
		t.Fatalf("a user who is not an administrator changed the mode (%d)", w.Code)
	}
	if w := put("boss", `{"mode":"night"}`); w.Code != 400 {
		t.Fatalf("invalid mode: %d", w.Code)
	}
	w := put("boss", `{"mode":"blackwhite"}`)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var out struct {
		Mode  string   `json:"mode"`
		Modes []string `json:"modes"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Mode != dnBlackWhite || len(out.Modes) != 3 || f.dayNight != "Black&White" {
		t.Fatalf("%+v camera %q", out, f.dayNight)
	}
	// the camera list shows the mode
	if o := s.camToOut(cams.Get("cam1")); o.DayNight != dnBlackWhite || len(o.DayNightModes) != 3 {
		t.Fatalf("camOut %q %v", o.DayNight, o.DayNightModes)
	}
	f.checkNoSecrets(t)
}

// TestDayNightLive reads (never sets, unless ARGUS_DN_SET is given) the day/night mode of a real camera.
// ARGUS_DN_HOST=<ip> ARGUS_DN_LOGIN=<file with user:password> [ARGUS_DN_SET=blackwhite] go test -run TestDayNightLive -v
func TestDayNightLive(t *testing.T) {
	host, file := os.Getenv("ARGUS_DN_HOST"), os.Getenv("ARGUS_DN_LOGIN")
	if host == "" || file == "" {
		t.Skip("no live camera given")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	user, pass, _ := strings.Cut(strings.TrimSpace(string(b)), ":")
	c := &Camera{ID: "live", Host: host, Enabled: true, user: user, pass: pass}
	if k := os.Getenv("ARGUS_DN_KIND"); k != "" {
		c.Kind = k
	}
	d := &dnCam{}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	start := time.Now()
	if err := d.read(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Logf("via %s, mode %q, modes %v (%v)", d.via, d.mode, d.modes, time.Since(start).Round(time.Millisecond))
	if m := os.Getenv("ARGUS_DN_SET"); m != "" {
		if err := d.set(ctx, c, m); err != nil {
			t.Fatal(err)
		}
		t.Logf("set to %s, read back %q", m, d.mode)
	}
}

func TestDayNightFlakyFirmware(t *testing.T) {
	// unreadable answers and dropped logins are tried again; the mode is still read and set
	f := newFakeReolink()
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c := testCam(strings.TrimPrefix(srv.URL, "https://"))
	d := &dnCam{}
	ctx := context.Background()
	f.garble = 1
	if err := d.read(ctx, c); err != nil || d.mode != dnAuto {
		t.Fatalf("read after a garbled answer: %v %q", err, d.mode)
	}
	f.dropped = 1
	if err := d.set(ctx, c, dnBlackWhite); err != nil || f.dayNight != "Black&White" || d.mode != dnBlackWhite {
		t.Fatalf("set after a dropped login: %v camera %q read %q", err, f.dayNight, d.mode)
	}
	// SetIsp went through, but reading it back was garbled: the accepted mode is used and SetIsp is sent only once
	f.mu.Lock()
	f.garbleGet, f.bodies = 1, nil
	f.mu.Unlock()
	if err := d.set(ctx, c, dnColor); err != nil || d.mode != dnColor || f.dayNight != "Color" {
		t.Fatalf("set: %v %q %q", err, d.mode, f.dayNight)
	}
	sets := 0
	for _, b := range f.bodies {
		if strings.Contains(b, `"SetIsp"`) {
			sets++
		}
	}
	if sets != 1 {
		t.Fatalf("SetIsp sent %d times", sets)
	}
	// three garbled answers in a row: an error, not a wrong state
	f.garble = 3
	d3 := &dnCam{}
	if err := d3.read(ctx, c); err == nil || len(d3.modes) != 0 {
		t.Fatalf("3 garbled answers: %v %v", err, d3.modes)
	}
	f.garble = 0
	f.checkNoSecrets(t)
}

func TestDayNightWrongLoginOnce(t *testing.T) {
	// a refused login is never tried again – the camera would lock the account
	f := newFakeReolink()
	f.pass = "other"
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	d := &dnCam{}
	d.read(context.Background(), testCam(strings.TrimPrefix(srv.URL, "https://")))
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.urls) != 1 {
		t.Fatalf("%d requests after a refused login, want 1", len(f.urls))
	}
}

// mqttCapture reads the PUBLISH packets ArgusSen writes to an MQTT connection (a pipe instead of a broker).
type mqttCapture struct {
	mu   sync.Mutex
	msgs map[string]string // topic → last payload
}

func newMQTTCapture(t *testing.T) (*MQTT, *mqttCapture) {
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	cap := &mqttCapture{msgs: map[string]string{}}
	go func() {
		r := bufio.NewReader(b)
		for {
			typ, err := r.ReadByte()
			if err != nil {
				return
			}
			n, mul := 0, 1
			for {
				c, err := r.ReadByte()
				if err != nil {
					return
				}
				n += int(c&127) * mul
				mul *= 128
				if c&128 == 0 {
					break
				}
			}
			p := make([]byte, n)
			if _, err := io.ReadFull(r, p); err != nil {
				return
			}
			if typ&0xf0 == 0x30 && len(p) >= 2 {
				l := int(p[0])<<8 | int(p[1])
				cap.mu.Lock()
				cap.msgs[string(p[2:2+l])] = string(p[2+l:])
				cap.mu.Unlock()
			}
		}
	}()
	return &MQTT{conn: a}, cap
}

func (c *mqttCapture) wait(t *testing.T, topic string, ok func(string) bool) string {
	t.Helper()
	for i := 0; i < 100; i++ {
		c.mu.Lock()
		v, found := c.msgs[topic]
		c.mu.Unlock()
		if found && ok(v) {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no fitting message on %s (got %q)", topic, c.msgs[topic])
	return ""
}

func TestDayNightMQTT(t *testing.T) {
	// MQTT (ArgusSen on a separate server, e.g. with Home Assistant via MQTT): a select per camera with day/night
	// control, its state, and a command from Home Assistant that sets the camera
	s := newTestServer(t)
	f := newFakeReolink()
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c := testCam(strings.TrimPrefix(srv.URL, "https://"))
	c.Name = "Cam 1"
	if err := cams.Save(c); err != nil {
		t.Fatal(err)
	}
	defer dnForget(c.ID)
	mq, got := newMQTTCapture(t)
	h := &haBridge{s: s, prefix: "homeassistant", mq: mq, motion: map[string]string{}, thumbOf: map[string]string{}}
	s.ha = h
	h.discovery()
	cfg := got.wait(t, "homeassistant/device/argussen_cam1/config", func(string) bool { return true })
	if strings.Contains(cfg, `"command_topic":"argussen/cam1/daynight/set"`) {
		t.Fatal("a select before the camera was read")
	}
	s.dnRefresh(context.Background(), c) // the camera is read: the select comes (new discovery) with its state
	cfg = got.wait(t, "homeassistant/device/argussen_cam1/config", func(v string) bool { return strings.Contains(v, "daynight/set") })
	var d struct {
		Components map[string]map[string]any `json:"components"`
	}
	json.Unmarshal([]byte(cfg), &d)
	sel := d.Components["day_night"]
	if sel["platform"] != "select" || fmt.Sprint(sel["options"]) != "[auto color blackwhite]" || sel["state_topic"] != "argussen/cam1/daynight" {
		t.Fatalf("select: %v", sel)
	}
	got.wait(t, "argussen/cam1/daynight", func(v string) bool { return v == "auto" })
	h.message("argussen/cam1/daynight/set", []byte("blackwhite"))
	got.wait(t, "argussen/cam1/daynight", func(v string) bool { return v == "blackwhite" })
	if f.dayNight != "Black&White" {
		t.Fatalf("camera %q", f.dayNight)
	}
	h.message("argussen/cam1/daynight/set", []byte("purple")) // nonsense: nothing changes, the real mode is sent back
	time.Sleep(100 * time.Millisecond)
	if f.dayNight != "Black&White" {
		t.Fatalf("camera %q after an invalid command", f.dayNight)
	}
	f.checkNoSecrets(t)
}

func TestDayNightStateDoesNotWaitForTheCamera(t *testing.T) {
	// a camera that accepts the connection but never answers must not hold up the camera list
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
		}
	}()
	s := newTestServer(t)
	c := testCam(l.Addr().String())
	c.ID = "slow"
	defer dnForget(c.ID)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.dnRefresh(ctx, c)
	time.Sleep(200 * time.Millisecond) // the refresh is now waiting for the camera
	start := time.Now()
	dnState("slow")
	s.camToOut(c)
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("reading the state waited %v for the camera", d)
	}
}

// The IR lights: read with the day/night mode, set by an administrator only (auto/off), shown in the camera list; a
// camera without IR lights has no control (and its day/night control is not affected).
func TestIRLightsAPI(t *testing.T) {
	s := newTestServer(t)
	f := newFakeReolink()
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c := testCam(strings.TrimPrefix(srv.URL, "https://"))
	c.Name, c.Enabled = "Cam 1", false
	if err := cams.Save(c); err != nil {
		t.Fatal(err)
	}
	defer dnForget(c.ID)
	addUser(t, s, "boss", hashPassword("good password"), true, "*")
	addUser(t, s, "anna", hashPassword("good password"), false, "*")
	h := s.routes()
	put := func(user, body string) *httptest.ResponseRecorder {
		tok, _, err := s.auth.Login("10.0.0.1", user, "good password", "test")
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("PUT", "/api/admin/cameras/cam1/ir", strings.NewReader(body))
		r.RemoteAddr = "10.0.0.1:5000"
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	s.dnRefresh(context.Background(), c)
	if o := s.camToOut(cams.Get("cam1")); o.IR != "auto" || !slices.Equal(o.IRModes, []string{"auto", "off"}) {
		t.Fatalf("read: %q %v", o.IR, o.IRModes)
	}
	if w := put("anna", `{"mode":"off"}`); w.Code == 200 || f.ir != "Auto" {
		t.Fatalf("a user who is not an administrator changed the IR lights (%d)", w.Code)
	}
	if w := put("boss", `{"mode":"blink"}`); w.Code != 400 {
		t.Fatalf("invalid setting: %d", w.Code)
	}
	if w := put("boss", `{"mode":"off"}`); w.Code != 200 || f.ir != "Off" {
		t.Fatalf("%d %s camera %q", w.Code, w.Body, f.ir)
	}
	if f.dayNight != "Auto" {
		t.Errorf("the day/night mode changed with the IR lights: %q", f.dayNight)
	}
	if o := s.camToOut(cams.Get("cam1")); o.IR != "off" {
		t.Fatalf("after set: %q", o.IR)
	}
	f.checkNoSecrets(t)

	// a camera without IR lights: no IR control, the day/night mode still works
	f2 := newFakeReolink()
	f2.ir = ""
	srv2 := httptest.NewTLSServer(f2)
	defer srv2.Close()
	c2 := testCam(strings.TrimPrefix(srv2.URL, "https://"))
	c2.ID = "cam2"
	defer dnForget("cam2")
	s.dnRefresh(context.Background(), c2)
	if mode, _ := irState("cam2"); mode != "" {
		t.Errorf("IR control on a camera without IR lights: %q", mode)
	}
	if mode, _ := dnState("cam2"); mode != dnAuto {
		t.Errorf("day/night lost without IR lights: %q", mode)
	}
}

// Some cameras (RLC-820A, E1 Pro) change the mode at once, think for 8 s and then answer "set config failed": what the
// camera says it is set to afterwards counts, not that answer. The same when no answer came at all.
func TestSetCountsWhatTheCameraIsSetTo(t *testing.T) {
	f := newFakeReolink()
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c := testCam(strings.TrimPrefix(srv.URL, "https://"))
	d, ctx := &dnCam{}, context.Background()
	for _, how := range []string{"failed", "cut"} {
		f.dayNight, f.ir, f.afterSet = "Auto", "Auto", how
		if err := d.set(ctx, c, dnBlackWhite); err != nil || d.mode != dnBlackWhite || !d.ok {
			t.Errorf("%s: %v, mode %q", how, err, d.mode)
		}
		if err := d.setIR(ctx, c, "off"); err != nil || d.ir != "off" || !d.ok {
			t.Errorf("%s: %v, IR lights %q", how, err, d.ir)
		}
	}
	// really not changed: an error, and the camera's true settings are shown
	f.dayNight, f.ir, f.afterSet, f.stuck = "Auto", "Auto", "", true
	if err := d.set(ctx, c, dnBlackWhite); err == nil || d.mode != dnAuto {
		t.Errorf("not changed: %v, mode %q", err, d.mode)
	}
	if err := d.setIR(ctx, c, "off"); err == nil || d.ir != "auto" {
		t.Errorf("not changed: %v, IR lights %q", err, d.ir)
	}
	f.checkNoSecrets(t)
}
