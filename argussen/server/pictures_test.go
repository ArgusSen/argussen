package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"argus/media"

	"golang.org/x/sys/unix"
)

// The process that unpacks the cameras' video can open no files and no connections, and it cannot take the shared
// memory away under the server.
func TestDecoderIsShutIn(t *testing.T) {
	buildDecoder(t)
	pictures.size(media.Packet{Key: true, Data: []byte{0, 0, 0, 1, 0x65, 1, 2, 3}}) // starts it; there is no picture in this
	pictures.mu.Lock()
	defer pictures.mu.Unlock()
	if pictures.cmd == nil {
		t.Fatal("the decoder does not run")
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", pictures.cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); strings.HasPrefix(l, "Max open files") && (f[3] != "0" || f[4] != "0") {
			t.Errorf("it may still open files or connections: %s", l)
		}
	}
	if unix.Ftruncate(int(pictures.file.Fd()), 0) == nil {
		t.Error("the shared memory can be made smaller")
	}
}
