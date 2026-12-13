package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

func TestOutputErrorKeepsTheMethod(t *testing.T) {
	for msg, want := range map[string]bool{
		"[out#0/segment @ 0x55d353d493c0] Could not write header (incorrect codec parameters ?): Input/output error": true,
		"[out#0/segment @ 0x5651] Error writing trailer: No space left on device":                                    true,
		"[out#0/segment @ 0x5651] Could not write header (incorrect codec parameters ?): Invalid argument":           false,
		"Error opening input: Input/output error":                                                                    false,
		"dial tcp 192.0.2.5:9000: connect: no route to host":                                                         false,
		"[in#0 @ 0x55c0] Error opening input: Invalid data found when processing input":                              false,
	} {
		if isOutputError(msg) != want {
			t.Errorf("%q: got %v", msg, !want)
		}
	}
}
