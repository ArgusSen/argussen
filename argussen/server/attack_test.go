package main

// What somebody on the network, another web site or a strange camera may try. Written from the requirements, not from the code.

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"argus/media"
)

func loginAs(t *testing.T, s *Server, name string, admin bool, cams string) string {
	t.Helper()
	addUser(t, s, name, hashPassword("good password"), admin, cams)
	tok, _, err := s.auth.Login("10.0.0.200", name, "good password", "test")
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// Every route in the source is tried without a login, and as a user who may only see camera a. A new route that is not
// known here fails the test, so nobody forgets to think about who may use it.
func TestEveryRouteChecksTheUser(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`HandleFunc\("([A-Z]+) (/[^"]*)"`)
	routes := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "private.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			routes[m[1]+" "+m[2]] = true
		}
	}
	if len(routes) < 50 {
		t.Fatalf("only %d routes found – does the pattern still fit?", len(routes))
	}
	open := map[string]bool{"POST /api/login": true, "GET /api/setup": true, "POST /api/setup": true}
	// what any logged-in user may ask for; the answers must only hold the user's own cameras (checked below)
	anyUser := map[string]bool{"POST /api/logout": true, "GET /api/latest": true, "GET /api/me": true, "POST /api/password": true, "GET /api/cams": true,
		"PUT /api/me/order": true, "GET /api/status": true, "GET /api/events": true, "GET /api/events/count": true,
		"GET /api/language": true, "GET /api/stream": true}

	s := newTestServer(t)
	s.cams["b"].cam.Name = "SECRETCAM"
	s.cams["b"].set(func(st *CamState) { st.Name = "SECRETCAM" })
	r, err := s.auth.db.Exec(`INSERT INTO events(cam,start,end,labels) VALUES('b',?,?,'person')`, time.Now().UnixMilli()-5000, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	eid, _ := r.LastInsertId()
	latestSeen.v, latestSeen.at = "1.3.0", time.Now() // the tests do not ask GitHub
	h := s.routes()
	for rt := range routes {
		method, path, _ := strings.Cut(rt, " ")
		path = strings.NewReplacer("{cam}", "b", "{id}", map[bool]string{true: itoa(eid), false: "b"}[strings.Contains(path, "events")],
			"{stream}", "sub", "{file}", "index.m3u8", "{day}", "20260101", "{name}", "anna").Replace(path)
		do := func(tok string) (int, string) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond) // /api/stream never ends by itself
			defer cancel()
			q := httptest.NewRequest(method, path, strings.NewReader("{}")).WithContext(ctx)
			q.RemoteAddr = "10.0.0.1:5000"
			q.Header.Set("Content-Type", "application/json")
			if tok != "" {
				q.Header.Set("Authorization", "Bearer "+tok)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, q)
			return w.Code, w.Body.String()
		}
		if open[rt] {
			continue
		}
		if c, _ := do(""); c != 401 {
			t.Errorf("%s without login: %d, want 401", rt, c)
		}
		if c, _ := do("x' OR '1'='1"); c != 401 {
			t.Errorf("%s with a made-up token: %d, want 401", rt, c)
		}
		s.auth.db.Exec(`DELETE FROM sessions`)
		s.auth.db.Exec(`DELETE FROM users`)
		c, body := do(loginAs(t, s, "anna", false, "a"))
		if strings.Contains(body, "SECRETCAM") || strings.Contains(body, `"b"`) {
			t.Errorf("%s tells about a camera the user may not see: %s", rt, body)
		}
		if anyUser[rt] {
			if c >= 500 {
				t.Errorf("%s: %d %s", rt, c, body)
			}
		} else if c != 403 && c != 404 {
			t.Errorf("%s for a user without rights: %d %s, want 403/404 (a new route? think about who may use it, then add it here)", rt, c, body)
		}
	}
	if e, err := s.ev.GetEvent(eid); err != nil || e.Keep {
		t.Error("a user without rights changed or deleted another camera's event")
	}
}

// Many guesses at the same moment must not slip past the limit of 5 per address: they all start before the first has failed.
func TestLoginLimitHoldsForParallelGuesses(t *testing.T) {
	s := newTestServer(t)
	addUser(t, s, "anna", hashPassword("good password"), false, "a")
	try := func(n int, ip, name func(i int) string) (tried int) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, _, err := s.auth.Login(ip(i), name(i), "wrong", "x"); err != errLocked {
					mu.Lock()
					tried++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		return
	}
	one := func(int) string { return "10.0.0.7" }
	many := func(i int) string { return fmt.Sprintf("10.9.0.%d", i) }
	if n := try(40, one, func(i int) string { return fmt.Sprint("user", i) }); n > 5 {
		t.Errorf("%d guesses from one address were tried, want at most 5", n)
	}
	if n := try(40, many, func(int) string { return "anna" }); n > 10 {
		t.Errorf("%d guesses for one username were tried, want at most 10", n)
	}
	// one IPv6 connection owns 2^64 addresses – they count as one
	six := func(i int) string { return fmt.Sprintf("2001:db8:1:2::%x", i+1) }
	if n := try(40, six, func(i int) string { return fmt.Sprint("name", i) }); n > 5 {
		t.Errorf("%d guesses from one IPv6 network were tried, want at most 5", n)
	}
}

// A locked address that keeps on trying must not fill the disk: every refusal would otherwise be a row kept for 90 days.
func TestRefusedLoginsDoNotFillTheDatabase(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	for i := range 300 {
		q := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"user":"`+strings.Repeat("x", 3000)+`","password":"p","device":"d"}`))
		q.RemoteAddr = "10.0.0.66:5000"
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, q)
		if w.Code != 401 && w.Code != 429 && w.Code != 400 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	var n, size int
	s.auth.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(username)),0) FROM access`).Scan(&n, &size)
	if n > 20 || size > 20_000 {
		t.Errorf("300 refused logins from one address left %d rows, %d bytes of names", n, size)
	}
}

// The first start: any web site open in a browser at home can send requests to the server. It must not be able to make itself
// the administrator (the app's own pages come from the same address as the API).
func TestSetupOnlyFromTheServersOwnPage(t *testing.T) {
	for _, c := range []struct {
		host, origin string
		want         int
	}{
		{"192.168.1.10:8099", "https://evil.example", 403},
		{"192.168.1.10:8099", "null", 403},
		{"192.168.1.10:8099", "http://192.168.1.10:8099.evil.example", 403},
		{"evil.example:8099", "http://evil.example:8099", 403}, // DNS rebinding: evil.example now points to the server
		{"192.168.1.10:8099", "http://192.168.1.10:8099", 200},
		{"nvr.local:8099", "http://nvr.local:8099", 200},
		{"nvr:8099", "http://nvr:8099", 200},
		{"192.168.1.10:8099", "", 200}, // curl
	} {
		s := newTestServer(t)
		q := httptest.NewRequest("POST", "/api/setup", strings.NewReader(`{"user":"me","password":"good password"}`))
		q.Host, q.RemoteAddr = c.host, "192.168.1.55:5000"
		q.Header.Set("Content-Type", "application/json")
		if c.origin != "" {
			q.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, q)
		if w.Code != c.want {
			t.Errorf("host %s, origin %q: %d %s, want %d", c.host, c.origin, w.Code, strings.TrimSpace(w.Body.String()), c.want)
		}
	}
}

// Some proxies (HAProxy) add a header line of their own instead of extending the client's: the last one counts.
func TestForwardedForInTwoLines(t *testing.T) {
	trustedProxies = parseNets([]string{"10.0.0.5"})
	defer func() { trustedProxies = nil }()
	q := httptest.NewRequest("POST", "/api/login", nil)
	q.RemoteAddr = "10.0.0.5:1234"
	q.Header.Add("X-Forwarded-For", "192.168.1.77") // made up by the client
	q.Header.Add("X-Forwarded-For", "203.0.113.9")  // the proxy
	if ip := clientIP(q); ip != "203.0.113.9" {
		t.Errorf("client %s, want what the proxy says", ip)
	}
	if trustedLAN(q) {
		t.Error("a client on the internet passes for one on the local network")
	}
}

// Somebody whose access is taken away must not go on watching over a connection that is already open.
func TestOpenStreamsEndWithTheAccess(t *testing.T) {
	buildDecoder(t)
	video := testVideo(t, "2")
	for name, change := range map[string]string{
		"user deleted": `DELETE FROM users WHERE name='anna'`,
		"logged out":   `DELETE FROM sessions`,
		"camera taken": `UPDATE users SET cams='b' WHERE name='anna'`,
	} {
		s := newTestServer(t)
		tok := loginAs(t, s, "anna", false, "a")
		l := liveFor("a", "sub")
		l.reset()
		for _, p := range video {
			l.add(p)
		}
		srv := httptest.NewServer(s.routes())
		q, _ := http.NewRequest("GET", srv.URL+"/api/live/a/sub/stream.mp4", nil)
		q.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(q)
		if err != nil || resp.StatusCode != 200 {
			t.Fatal(err, resp)
		}
		if _, err := s.auth.db.Exec(change); err != nil {
			t.Fatal(err)
		}
		forgetIngressUsers()
		end := make(chan bool)
		go func() { bufio.NewReader(resp.Body).ReadString(0); close(end) }()
		stop := time.After(75 * time.Second) // within a minute is fine
		tick := time.NewTicker(500 * time.Millisecond)
	wait:
		for {
			select {
			case <-end:
				break wait
			case <-stop:
				t.Errorf("%s: live video still runs after a minute", name)
				break wait
			case <-tick.C:
				l.add(video[0])
			}
		}
		tick.Stop()
		resp.Body.Close()
		srv.CloseClientConnections()
		srv.Close()
	}
}

// Broken and hostile video: whatever it does to the decoder, another camera's pictures still come out right afterwards.
func TestBrokenVideoInTheDecoder(t *testing.T) {
	buildDecoder(t)
	good := testVideo(t, "2")
	r := rand.New(rand.NewPCG(3, 4))
	bad, err := pictures.open()
	if err != nil {
		t.Fatal(err)
	}
	defer pictures.close(bad)
	ok, _ := pictures.open()
	defer pictures.close(ok)
	died := 0
	for round := range 40 {
		var l []media.Packet
		for _, p := range good {
			if p.Audio {
				continue
			}
			d := bytes.Clone(p.Data)
			for range 1 + r.IntN(20) {
				d[r.IntN(len(d))] = byte(r.Uint32())
			}
			switch r.IntN(8) {
			case 0:
				d = d[:r.IntN(len(d))]
			case 1:
				d = append(d, d...)
			case 2:
				d = []byte{0, 0, 0, 1}
			}
			p.Data, p.HEVC = d, r.IntN(10) == 0
			l = append(l, p)
		}
		if _, _, err := pictures.next(bad, l); err != nil && strings.Contains(err.Error(), "stopped") {
			died++
		}
		pictures.still(l[0], 1920, func(f *Frame, a picAnswer) {})
		if round%10 == 9 {
			f, _, err := pictures.next(ok, good[:1])
			if err != nil || f.W != 320 || f.H != 240 {
				t.Fatalf("round %d: another camera's picture: %v %v", round, f, err)
			}
			if avg := func() (s int) {
				for _, v := range f.YUV[:320*240] {
					s += int(v)
				}
				return s / (320 * 240)
			}(); avg < 60 || avg > 200 {
				t.Errorf("round %d: the picture is wrong (mean brightness %d)", round, avg)
			}
		}
	}
	t.Logf("the decoder stopped %d times", died)
}

// Whatever is given as a stream path, ffmpeg only ever talks to the camera's own address.
func TestStreamAddressStaysOnTheCamera(t *testing.T) {
	for _, p := range []string{"", "/a", "a", "//evil/x", "///evil", "/\\evil", "rtsp://evil/x", "rtsps://evil:99/x?y=//evil", "?rtsp://evil", "/a?b=c://evil", "%2f%2fevil", "/a#@evil", "rtsp:/evil", "rtsp:evil",
		"file:///etc/passwd", "concat:/etc/passwd", "http://evil/x", "rtsp://evil@x/", "/a -i b", "/a\nb"} {
		if !validStreamPath(p) {
			continue
		}
		c := &Camera{Host: "192.0.2.7", Port: 554, Main: p, Kind: "rtsp", user: "u", pass: "p@s/s"}
		u, err := url.Parse(c.urlFor("main", "rtsp"))
		if err != nil || u.Hostname() != "192.0.2.7" || u.Scheme != "rtsp" && u.Scheme != "rtsps" {
			t.Errorf("%q becomes %v (%v)", p, u, err)
		}
	}
}
