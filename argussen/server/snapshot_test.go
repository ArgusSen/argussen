package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"sync"
	"testing"
	"time"
)

func testFrame(at time.Time) *Frame {
	f := &Frame{W: 64, H: 48, YUV: make([]byte, 64*48*3/2), At: at}
	for i := range f.YUV {
		f.YUV[i] = byte(i)
	}
	return f
}

// The still image is shared within a second and made again from a newer frame; no image without a recent frame.
func TestSnapshotCache(t *testing.T) {
	r := &CamRunner{}
	if jpg, err := r.Snapshot(); jpg != nil || err != nil {
		t.Fatalf("no frame: got %d bytes, %v", len(jpg), err)
	}
	now := time.Now()
	r.last = testFrame(now.Add(-time.Minute))
	if jpg, _ := r.Snapshot(); jpg != nil {
		t.Fatal("a frame older than 30 s must give no image")
	}
	r.last = testFrame(now)
	a, err := r.Snapshot()
	if err != nil || len(a) == 0 {
		t.Fatal(err)
	}
	r.last = testFrame(now.Add(500 * time.Millisecond))
	if b, _ := r.Snapshot(); &b[0] != &a[0] {
		t.Fatal("a frame 0.5 s newer must use the cached image")
	}
	r.last = testFrame(now.Add(1500 * time.Millisecond))
	if c, _ := r.Snapshot(); &c[0] == &a[0] {
		t.Fatal("a frame 1.5 s newer must give a new image")
	}
	// many at once (go test -race)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r.frameMu.Lock()
			r.last = testFrame(time.Now())
			r.frameMu.Unlock()
			if jpg, err := r.Snapshot(); err != nil || len(jpg) == 0 {
				t.Error("snapshot failed", err)
			}
		}(i)
	}
	wg.Wait()
}

// runSub fills two frame buffers in turn. A still image must never be made from a buffer while it is being filled:
// every frame here is one flat grey, so a half-overwritten frame would show up as two greys in the JPEG.
func TestSnapshotWhileBuffersAreReused(t *testing.T) {
	const w, h = 640, 480 // big enough for filling and encoding to overlap
	r := &CamRunner{}
	bufs := [2][]byte{make([]byte, w*h*3/2), make([]byte, w*h*3/2)}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // the decoder (as in runSub)
		defer wg.Done()
		for n := 0; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			buf := bufs[n%2]
			v := byte(16 + (n*37)%200) // a new grey every frame, also when the same buffer is filled again
			for i := 0; i < w*h; i++ {
				buf[i] = v
			}
			for i := w * h; i < len(buf); i++ {
				buf[i] = 128
			}
			f := &Frame{W: w, H: h, YUV: buf, At: time.Now().Add(time.Duration(n) * 2 * time.Second)} // never from the cache
			r.frameMu.Lock()
			r.last = f
			r.frameMu.Unlock()
		}
	}()
	deadline := time.Now().Add(500 * time.Millisecond)
	for k := 0; k < 4; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				jpg, err := r.Snapshot()
				if err != nil || jpg == nil {
					continue
				}
				img, err := jpeg.Decode(bytes.NewReader(jpg))
				if err != nil {
					t.Error(err)
					return
				}
				yc := img.(*image.YCbCr)
				lo, hi := byte(255), byte(0)
				for _, v := range yc.Y {
					lo, hi = min(lo, v), max(hi, v)
				}
				if hi-lo > 8 {
					t.Errorf("a still image mixed two frames (grey %d–%d)", lo, hi)
					return
				}
			}
		}()
	}
	time.Sleep(510 * time.Millisecond)
	close(stop)
	wg.Wait()
}
