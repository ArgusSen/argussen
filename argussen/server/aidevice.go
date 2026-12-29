package main

// Which AI is used: none, the built-in one (on the processor or an Intel graphics chip) or a server of the user's own. It is chosen in
// Settings → General and takes effect at once.

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const builtinURL = "http://127.0.0.1:32168"

var aiNow atomic.Pointer[string] // the AI server in use; nil = as the configuration says

// AI: the address of the AI server that is used now ("" = no AI).
func (c *Config) AI() string {
	if p := aiNow.Load(); p != nil {
		return *p
	}
	return c.BlueOnyx
}

// aiChoice: what is chosen – in Settings → General, or until then in the configuration.
type aiChoice struct {
	Mode string `json:"mode"` // none, builtin or external
	URL  string `json:"url"`  // for external
	GPU  bool   `json:"gpu"`  // the built-in AI on the graphics chip
}

func (s *Settings) AIChoice() aiChoice {
	c := aiChoice{Mode: s.cfg.AIMode, URL: s.cfg.AIURL}
	if s.cfg.BlueOnyx != "" { // an address in argus.local.json
		c.Mode, c.URL = "external", s.cfg.BlueOnyx
	} else if c.Mode == "" {
		c.Mode = "none"
	}
	json.Unmarshal([]byte(s.GetKV("ai")), &c)
	return c
}

// applyAI puts the choice into effect; the built-in AI is started and stopped by run_builtin_ai (models.sh), which reads ai-run.
func (s *Settings) applyAI() error {
	c := s.AIChoice()
	url, run := "", "off"
	switch {
	case c.Mode == "external":
		url = c.URL
	case c.Mode == "builtin" && c.GPU:
		url, run = builtinURL, "graphics"
	case c.Mode == "builtin":
		url, run = builtinURL, "processor"
	}
	aiNow.Store(&url)
	return os.WriteFile(filepath.Join(s.cfg.Data, "ai-run"), []byte(run+"\n"), 0o600)
}

// setAI stores a new choice. Cameras that only had motion because there was no AI get the AI's objects.
func (s *Settings) setAI(c aiChoice) error {
	before := s.cfg.AI()
	b, _ := json.Marshal(c)
	s.SetKV("ai", string(b))
	if err := s.applyAI(); err != nil {
		return err
	}
	if before != "" || s.cfg.AI() == "" {
		return nil
	}
	for _, cam := range cams.All() {
		if cs := s.Get(cam.ID); slices.Equal(cs.Objects, []string{"motion"}) {
			cs.Objects = s.aiObjects()
			if err := s.Set(cam.ID, cs); err != nil {
				return err
			}
		}
	}
	return nil
}

// GET /api/admin/ai: the choice, can_builtin (it is in this installation), chip (there seems to be an Intel graphics chip) and
// device (what the built-in AI says it runs on).
func (s *Server) aiOptions() map[string]any {
	c := s.ev.settings.AIChoice()
	return map[string]any{"mode": c.Mode, "url": c.URL, "gpu": c.GPU, "can_builtin": fileExists("/opt/argus/ai/argussen-ai"), "chip": intelChip("/"), "device": aiDevice(s.cfg.AI())}
}

func (s *Server) getAIOptions(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.aiOptions()) }

func (s *Server) putAIOptions(w http.ResponseWriter, r *http.Request) {
	in := s.ev.settings.AIChoice() // what is not sent stays
	if !readJSON(w, r, &in) {
		return
	}
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if in.Mode != "none" && in.Mode != "builtin" && in.Mode != "external" {
		jsonErr(w, 400, "invalid request")
		return
	}
	if u, err := url.Parse(in.URL); in.Mode == "external" && (err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil) {
		jsonErr(w, 400, "the address must be like http://192.168.1.10:32168")
		return
	}
	if err := s.ev.settings.setAI(in); err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	s.ev.aiFailed.Store(false)
	log.Printf("AI: %s, graphics chip %s, chosen by %s", in.Mode, onOff(in.GPU), userOf(r).Name)
	aiDeviceMu.Lock()
	aiDeviceAt = time.Time{}
	aiDeviceMu.Unlock()
	writeJSON(w, s.aiOptions())
}

func builtinAI(ai string) bool { return strings.HasPrefix(ai, "http://127.0.0.1:") }

// intelChip: ArgusSen has access to a graphics chip from Intel. root: "/" (another folder in the test).
func intelChip(root string) bool {
	if runtime.GOARCH != "amd64" {
		return false
	}
	vendors, _ := filepath.Glob(filepath.Join(root, "sys/class/drm/renderD*/device/vendor"))
	for _, v := range vendors {
		node := filepath.Base(filepath.Dir(filepath.Dir(v)))
		if b, err := os.ReadFile(v); err == nil && strings.TrimSpace(string(b)) == "0x8086" && fileExists(filepath.Join(root, "dev/dri", node)) {
			return true
		}
	}
	return false
}

// aiDevice: what the built-in AI runs on ({"gpu","name","note"}, argussen-ai's GET /v1/device); nil for another AI server, or
// while it starts. Asked at most every 5 s.
func aiDevice(ai string) json.RawMessage {
	if !builtinAI(ai) {
		return nil
	}
	aiDeviceMu.Lock()
	defer aiDeviceMu.Unlock()
	if time.Since(aiDeviceAt) < 5*time.Second {
		return aiDeviceLast
	}
	aiDeviceAt, aiDeviceLast = time.Now(), nil
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(ai + "/v1/device")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if b, err := io.ReadAll(io.LimitReader(resp.Body, 4096)); err == nil && resp.StatusCode == http.StatusOK && json.Valid(b) {
		aiDeviceLast = b
	}
	return aiDeviceLast
}

var (
	aiDeviceMu   sync.Mutex
	aiDeviceAt   time.Time
	aiDeviceLast json.RawMessage
)
