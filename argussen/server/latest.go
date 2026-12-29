package main

// The About page's "Check for update": the version of the newest release on GitHub. It is only asked when a user presses the button.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var latestURL = "https://api.github.com/repos/ArgusSen/argussen/releases/latest" // the tests use another

var latestSeen struct {
	sync.Mutex
	v  string
	at time.Time
}

func (s *Server) latest(w http.ResponseWriter, r *http.Request) {
	v, err := latestVersion()
	if err != nil {
		jsonErr(w, http.StatusBadGateway, "no answer from GitHub")
		return
	}
	writeJSON(w, map[string]any{"version": version, "latest": v, "newer": newerVersion(v, version)})
}

// latestVersion asks GitHub at most every 10 minutes (it allows 60 questions an hour from one address).
func latestVersion() (string, error) {
	latestSeen.Lock()
	defer latestSeen.Unlock()
	if latestSeen.v != "" && time.Since(latestSeen.at) < 10*time.Minute {
		return latestSeen.v, nil
	}
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Get(latestURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var a struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&a); err != nil {
		return "", err
	}
	v := strings.TrimPrefix(a.Tag, "v")
	if _, ok := versionNumbers(v); !ok {
		return "", errors.New("not a version")
	}
	latestSeen.v, latestSeen.at = v, time.Now()
	return v, nil
}

// versionNumbers reads "1.3.0" (what follows a "-" does not count).
func versionNumbers(v string) (n [3]int, ok bool) {
	v, _, _ = strings.Cut(v, "-")
	p := strings.Split(v, ".")
	if len(p) != 3 {
		return n, false
	}
	for i := range p {
		x, err := strconv.Atoi(p[i])
		if err != nil || x < 0 {
			return n, false
		}
		n[i] = x
	}
	return n, true
}

func newerVersion(a, b string) bool {
	x, ok1 := versionNumbers(a)
	y, ok2 := versionNumbers(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}
