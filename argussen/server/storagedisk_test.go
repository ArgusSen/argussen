package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A USB drive added in Home Assistant (Supervisor 2026.10.1+) is mounted under /media like a network drive.
func TestMediaDrivesFindsLocalDisks(t *testing.T) {
	mounts := `/dev/sda8 /media ext4 rw,relatime 0 0
systemd-1 /media/usb_stick autofs rw,relatime,fd=52 0 0
/dev/sdb1 /media/usb_stick exfat rw,relatime 0 0
systemd-1 /media/argus_nas autofs rw,relatime,fd=53 0 0
//nas/argus /media/argus_nas cifs rw,relatime,vers=3.1.1 0 0
systemd-1 /media/not_used_yet autofs rw,relatime,fd=54 0 0
/dev/sdc1 /media/my\040disk ext4 rw,relatime 0 0
/dev/sdd1 /media/sub/deeper ext4 rw 0 0
tmpfs /media/tmp tmpfs rw 0 0
`
	got := parseMediaDrives(strings.NewReader(mounts))
	want := map[string]string{"/media/usb_stick": "disk", "/media/argus_nas": "network", "/media/my disk": "disk"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
}

// The chosen kind survives a restart; files from before (no kind) are network drives.
func TestStorageChoiceKind(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct{ file, want string }{
		{`{"path":"/media/usb/argus","mount":"/media/usb","kind":"disk"}`, "disk"},
		{`{"path":"/media/nas/argus","mount":"/media/nas"}`, ""},
	} {
		os.WriteFile(filepath.Join(dir, "storage.json"), []byte(c.file), 0o644)
		cfg := &Config{Data: dir}
		applyStorageChoice(cfg)
		if cfg.StorageKind != c.want || cfg.StorageMount == "" {
			t.Errorf("%s: kind %q mount %q", c.file, cfg.StorageKind, cfg.StorageMount)
		}
	}
	b, _ := json.Marshal(storageChoice{Path: "/media/usb/argus", Mount: "/media/usb", Kind: "disk"})
	if !strings.Contains(string(b), `"kind":"disk"`) {
		t.Error(string(b))
	}
}

func TestWriteProbe(t *testing.T) {
	dir := t.TempDir()
	if !writeProbe(dir, 5*time.Second) {
		t.Fatal("a writable folder failed")
	}
	writeProbe(dir, 5*time.Second)
	if ents, _ := os.ReadDir(dir); len(ents) != 1 || ents[0].Name() != ".argus-probe" {
		t.Errorf("want one fixed probe file, got %v", ents)
	}
	if writeProbe(filepath.Join(dir, "missing"), 5*time.Second) {
		t.Error("a missing folder passed")
	}
	ro := filepath.Join(dir, "ro")
	os.Mkdir(ro, 0o555)
	if os.Getuid() != 0 && writeProbe(ro, 5*time.Second) {
		t.Error("a read-only folder passed")
	}
}

func TestDriveDownDue(t *testing.T) {
	t0 := time.Unix(1000, 0)
	for _, c := range []struct {
		down, prev string
		since      time.Duration
		want       bool
	}{
		{"usb", "", 0, true},                     // goes down: sent at once
		{"usb", "usb", 119 * time.Second, false}, // still down: not before 2 min
		{"usb", "usb", 120 * time.Second, true},  // still down: repeated after 2 min
		{"", "usb", 0, true},                     // back: the empty value is sent once
		{"", "", 10 * time.Minute, false},        // fine: nothing to send
	} {
		if got := driveDownDue(c.down, c.prev, t0, t0.Add(c.since)); got != c.want {
			t.Errorf("down=%q prev=%q after %v: got %v", c.down, c.prev, c.since, got)
		}
	}
}

func TestWithTimeoutStartsNoSecondCallWhileOneHangs(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	hang := func() bool { calls.Add(1); <-release; return true }
	if withTimeout("test-hang", 20*time.Millisecond, hang) {
		t.Fatal("a hanging call must give false")
	}
	if withTimeout("test-hang", 20*time.Millisecond, hang) || calls.Load() != 1 {
		t.Fatalf("a second call was started while the first hangs (calls %d)", calls.Load())
	}
	defer func(d time.Duration) { retryHung = d }(retryHung)
	retryHung = 0 // much later: one new try, although the old call still hangs (the drive may be mounted again)
	if !withTimeout("test-hang", time.Second, func() bool { return true }) {
		t.Fatal("a drive that is back must be found while the old call still hangs")
	}
	retryHung = 10 * time.Minute
	close(release)
	time.Sleep(50 * time.Millisecond)
	if !withTimeout("test-hang", time.Second, func() bool { return true }) {
		t.Fatal("after the hanging call returned, a new one must run")
	}
}
