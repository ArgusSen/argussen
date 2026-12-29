package main

/*
#include <stdlib.h>
#include "gpu.h"
*/
import "C"

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

// openGPU opens the model on an Intel graphics chip. dir: see gpu.h.
func openGPU(dir string) (*Detector, error) {
	f, err := os.Open(dir + "/model.yaml")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d := &Detector{}
	if d.classes, err = readClasses(f); err != nil {
		return nil, err
	}
	cd := C.CString(dir)
	defer C.free(unsafe.Pointer(cd))
	var h, w C.int64_t
	var name *C.char
	var g *C.gpu
	if err := cError(C.gpu_open(cd, &h, &w, &name, &g)); err != nil {
		return nil, err
	}
	d.name, d.gpu = C.GoString(name), g
	d.w, d.h = int(w), int(h)
	d.in = make([]float32, 3*d.w*d.h)
	return d, nil
}

func (d *Detector) runGPU(r *C.result) error {
	// a chip that hangs never answers: the program ends and is started again (models.sh), after a few times without it
	t := time.AfterFunc(20*time.Second, func() { log.Fatal("the graphics chip does not answer") })
	defer t.Stop()
	return cError(C.gpu_run(d.gpu, (*C.float)(&d.in[0]), r))
}

// gpuMeter: how much this program uses the graphics chip, as the kernel counts it for each program that has it open (fdinfo).
type gpuMeter struct {
	mu   sync.Mutex
	f    *os.File
	at   time.Time
	used int64
	busy int
}

func (m *gpuMeter) open() {
	files, _ := filepath.Glob("/proc/self/fdinfo/*")
	for _, p := range files {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		if b, _ := io.ReadAll(f); strings.Contains(string(b), "drm-engine-") {
			m.f, m.at = f, time.Now()
			m.used, _ = gpuUse(string(b))
			return
		}
		f.Close()
	}
}

func (m *gpuMeter) read() (busyPct, mb int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.f == nil {
		return -1, 0
	}
	b := make([]byte, 16<<10)
	n, _ := m.f.ReadAt(b, 0)
	used, mem := gpuUse(string(b[:n]))
	if d := time.Since(m.at); d >= 2*time.Second { // else the last answer: too short to say anything
		m.busy = int(min(100, (100*(used-m.used)+d.Nanoseconds()/2)/d.Nanoseconds()))
		m.at, m.used = time.Now(), used
	}
	return m.busy, mem
}

// gpuUse adds up the nanoseconds the chip has worked and the memory (MB) from an fdinfo text.
// shortcut: only the i915 driver counts in ns; the newer xe driver (from Lunar Lake) counts cycles and gives 0 %.
func gpuUse(text string) (ns int64, mb int) {
	kb := 0
	for l := range strings.Lines(text) {
		name, v, _ := strings.Cut(l, ":")
		f := strings.Fields(v)
		if len(f) != 2 {
			continue
		}
		n, _ := strconv.ParseInt(f[0], 10, 64)
		switch {
		case strings.HasPrefix(name, "drm-engine-") && f[1] == "ns":
			ns += n
		case strings.HasPrefix(name, "drm-resident-") && f[1] == "KiB":
			kb += int(n)
		case strings.HasPrefix(name, "drm-resident-") && f[1] == "MiB":
			kb += int(n) << 10
		}
	}
	return ns, (kb + 512) >> 10
}
